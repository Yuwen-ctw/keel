package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"

	"keel/internal/agent"
	"keel/internal/agent/tools"
	"keel/internal/auth"
	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/platform/db"
	"keel/internal/server"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if os.Getenv("APP_ENV") != "dev" {
		log.Fatal("APP_ENV 不是 dev：尚未提供正式的身分驗證，拒絕使用 DevVerifier")
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	if url := os.Getenv("MIGRATE_DATABASE_URL"); url != "" {
		if err := db.Migrate(ctx, url); err != nil {
			log.Fatalf("migrate: %v", err)
		}
	} else {
		log.Printf("MIGRATE_DATABASE_URL 未設定，略過 migration")
	}
	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer pool.Close()

	blobDir := os.Getenv("BLOB_DIR")
	if blobDir == "" {
		blobDir = "./var/blobs"
	}
	store := blob.Local{Dir: blobDir}

	// 模型未設定時 API 仍照常啟動，只有對話端點回錯誤。
	llm, err := agent.NewModelFromEnv(ctx)
	if errors.Is(err, agent.ErrModelNotConfigured) {
		log.Printf("GOOGLE_CLOUD_PROJECT 未設定：AI 對話端點停用，其他 API 照常")
		llm = nil
	} else if err != nil {
		log.Fatalf("建立模型失敗: %v", err)
	}
	ev := &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}}
	ag := &agent.Service{
		Pool:        pool,
		Model:       llm,
		Chat:        &chat.Service{Pool: pool},
		Attachments: &chat.AttachmentService{Pool: pool, Blob: store},
		NewToolbox: func(uid, messageID uuid.UUID) *tools.Toolbox {
			return tools.New(pool, ev, uid, messageID)
		},
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           server.New(pool, auth.DevVerifier{}, server.WithBlob(store), server.WithAgent(ag)),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		log.Printf("listening on :%s", port)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		log.Fatal(err)
	case <-ctx.Done():
	}
	log.Printf("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	ag.Wait() // 等背景的標題與摘要結束，再關閉資料庫連線池
}
