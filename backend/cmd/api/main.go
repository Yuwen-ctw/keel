package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"fmt"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"keel/internal/agent"
	"keel/internal/agent/tools"
	"keel/internal/auth"
	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/platform/db"
	"keel/internal/server"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := auth.ConfigFromEnv(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	fbClient, err := auth.NewFirebaseClient(ctx, cfg.ProjectID)
	if err != nil {
		log.Fatalf("建立 Firebase 驗證失敗: %v", err)
	}
	verifier := auth.NewFirebaseVerifier(fbClient, cfg.Allowed, time.Now)
	if cfg.EmulatorHost != "" {
		log.Printf("身分驗證：Firebase 專案 %s（模擬器 %s）", cfg.ProjectID, cfg.EmulatorHost)
	} else {
		log.Printf("身分驗證：Firebase 專案 %s", cfg.ProjectID)
	}
	staticDir := os.Getenv("KEEL_STATIC_DIR")
	if staticDir != "" {
		if err := server.CheckStaticDir(staticDir); err != nil {
			log.Fatal(err)
		}
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	// migration 由 cmd/migrate 在部署時執行；API 只以受 RLS 約束的應用程式角色連線。
	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer pool.Close()
	if err := db.CheckAppRole(ctx, pool); err != nil {
		log.Fatal(err)
	}

	store, blobDesc, closeBlob, err := blob.Open(ctx, os.Getenv)
	if err != nil {
		log.Fatalf("附件儲存: %v", err)
	}
	log.Printf("附件儲存：%s", blobDesc)
	// 啟動時就取得或驗證儲存區歸屬：上傳檔案的環境最先成為擁有者，設定錯指向別人儲存區的 API 拒絕啟動，
	// 避免上傳到別的資料庫的儲存區、日後被對方的每日清理當成孤兒刪除。
	if err := chat.ClaimStorage(ctx, pool, store); err != nil {
		log.Fatalf("附件儲存: %v", err)
	}

	// 模型清單與 GOOGLE_CLOUD_PROJECT 無關，永遠非空；模型未設定時 API 仍照常啟動，只有送出訊息的端點回錯誤。
	// 清單格式錯誤（例如思考等級拼錯）時拒絕啟動。
	specs, err := agent.ModelSpecsFromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("%v", err)
	}
	modelNames := agent.SpecNames(specs)
	listed := make([]string, len(specs))
	for i, s := range specs {
		level := strings.ToLower(string(s.Thinking))
		if level == "" {
			level = "default"
		}
		listed[i] = fmt.Sprintf("%s(%s)", s.Name, level)
	}
	log.Printf("模型清單：%s（預設 %s）", strings.Join(listed, ", "), modelNames[0])
	env, err := agent.EnvFromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("%v", err)
	}
	log.Printf("環境標籤：%s", env)
	models, err := agent.NewModelsFromEnv(ctx, specs, env)
	if errors.Is(err, agent.ErrModelNotConfigured) {
		log.Printf("GOOGLE_CLOUD_PROJECT 未設定：AI 對話端點停用，其他 API 照常")
		models = nil
	} else if err != nil {
		log.Fatalf("建立模型失敗: %v", err)
	}
	dailyTokens, err := agent.DailyTokenLimitFromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("%v", err)
	}
	ev := &events.Service{Pool: pool, Modules: server.EventModules(pool)}
	ag := &agent.Service{
		Pool:            pool,
		Models:          models,
		DailyTokenLimit: &dailyTokens,
		Chat:            &chat.Service{Pool: pool},
		Attachments:     &chat.AttachmentService{Pool: pool, Blob: store},
	}
	// 營養查詢另外呼叫一次預設模型（開啟 Google 搜尋），用量與每日上限走同一個 agent.Service。
	lookup := &agent.SearchLookup{Models: models, Svc: ag}
	ag.NewToolbox = func(uid, messageID uuid.UUID) *tools.Toolbox {
		tb := tools.New(pool, ev, uid, messageID)
		tb.Lookup = lookup
		return tb
	}

	// 所有請求的 context 都來自 root；關機開始後經過寬限期即取消，讓長時間的 SSE 回覆結束。
	// http.Server.Shutdown 本身不會取消進行中請求的 context。
	root, cancelRoot := context.WithCancel(context.Background())
	defer cancelRoot()
	var extraConnectSrc []string
	if cfg.EmulatorHost != "" {
		extraConnectSrc = append(extraConnectSrc, "http://"+cfg.EmulatorHost)
	}
	srv := &http.Server{
		Addr:              listenAddr(port, cfg.EmulatorHost, os.Getenv("KEEL_LISTEN_HOST")),
		Handler:           server.Site(server.New(pool, verifier, server.WithBlob(store), server.WithAgent(ag), server.WithModelNames(modelNames), server.WithAuthConfig(cfg)), staticDir, extraConnectSrc...),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return root },
	}
	errc := make(chan error, 1)
	go func() {
		log.Printf("listening on %s", srv.Addr)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		log.Fatal(err)
	case <-ctx.Done():
	}
	stop() // 恢復預設的訊號處理：再按一次 Ctrl+C 會立即結束
	log.Printf("shutting down")

	// Cloud Run 在 SIGTERM 後只給 10 秒：整個關機流程限制在 8 秒內。
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	grace := time.AfterFunc(requestGrace, cancelRoot)
	if err := srv.Shutdown(sctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	grace.Stop()
	cancelRoot()
	// 停止接受新的背景工作並等進行中的標題與摘要；期限到時取消它們，之後才關閉資料庫連線池。
	ag.Shutdown(sctx)
	if err := closeBlob(); err != nil {
		log.Printf("關閉附件儲存: %v", err)
	}
}

// listenAddr 回傳 API 監聽位址。Firebase Auth 模擬器模式只用於本機開發，
// 模擬器簽發的權杖任何人都能偽造，因此預設只綁 127.0.0.1，不讓區網連入；正式環境聽所有介面。
// listenHost（KEEL_LISTEN_HOST）非空時以它為準，例如在容器內須聽 0.0.0.0，埠對應才有效。
func listenAddr(port, emulatorHost, listenHost string) string {
	if listenHost != "" {
		return net.JoinHostPort(listenHost, port)
	}
	if emulatorHost != "" {
		return "127.0.0.1:" + port
	}
	return ":" + port
}

const (
	shutdownTimeout = 8 * time.Second
	requestGrace    = 5 * time.Second // 關機開始後，進行中的請求可繼續的時間
)
