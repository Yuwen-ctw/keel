//go:build live

// 探測測試：用真的 Gemini 模型與本機資料庫裡某位使用者的真實資料跑一次對話，
// 記錄模型呼叫了哪些工具、帶什麼參數、工具回傳什麼，以及最後的回答，用來檢查 AI 的實際行為。
//
// 與 live_eval_test.go 同屬真模型測試，共用 live build tag，一般的 go test ./... 不會編譯；
// 另外需要 PROBE_* 環境變數才會執行，所以只跑冒煙評估時會自動略過。
// 會呼叫付費的模型 API，只在調整 AI 相關功能、經過同意後才手動執行。
//
// 執行（在 backend/ 下，先載入 ../.env 取得 DATABASE_URL 與 GOOGLE_CLOUD_PROJECT）：
//
//	set -a && . ../.env && set +a
//	PROBE_MODEL=gemini-3.5-flash-lite PROBE_UID=<使用者 UUID> PROBE_PROMPT="幫我統計今年零食總花費" \
//	  go test -tags=live ./internal/agent/ -run TestProbe -v -count=1
//
// 注意：
//   - 提問只用查詢類問題，不要在提問裡附上預期答案；結果自行與資料庫比對。
//   - 結束時會刪除這次建立的對話；用量紀錄會保留（計入每日 token 上限）。
//   - 若模型建立了草稿，對話不會被刪除，需到草稿頁捨棄草稿後再自行刪除對話。
package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/adk/v2/model"

	"keel/internal/agent"
	"keel/internal/agent/tools"
	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/platform/db"
	"keel/internal/server"
)

// loggingLLM 包住真模型，記錄每次的工具呼叫與上一輪的工具回傳。
type loggingLLM struct {
	inner model.LLM
	t     *testing.T
}

func (l *loggingLLM) Name() string { return l.inner.Name() }

func (l *loggingLLM) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	if n := len(req.Contents); n > 0 {
		for _, p := range req.Contents[n-1].Parts {
			if p.FunctionResponse != nil {
				b, _ := json.Marshal(p.FunctionResponse.Response)
				s := string(b)
				if len(s) > 600 {
					s = s[:600] + fmt.Sprintf("...(共 %d bytes)", len(b))
				}
				l.t.Logf("  <- %s: %s", p.FunctionResponse.Name, s)
			}
		}
	}
	return func(yield func(*model.LLMResponse, error) bool) {
		for r, err := range l.inner.GenerateContent(ctx, req, stream) {
			if r != nil && r.Content != nil && !r.Partial {
				for _, p := range r.Content.Parts {
					if p.FunctionCall != nil {
						b, _ := json.Marshal(p.FunctionCall.Args)
						l.t.Logf("  -> %s(%s)", p.FunctionCall.Name, b)
					}
				}
			}
			if !yield(r, err) {
				return
			}
		}
	}
}

func TestProbe(t *testing.T) {
	name, prompt, uidStr := os.Getenv("PROBE_MODEL"), os.Getenv("PROBE_PROMPT"), os.Getenv("PROBE_UID")
	if name == "" || prompt == "" || uidStr == "" || os.Getenv("DATABASE_URL") == "" || os.Getenv("GOOGLE_CLOUD_PROJECT") == "" {
		t.Skip("需要 PROBE_MODEL、PROBE_PROMPT、PROBE_UID、DATABASE_URL、GOOGLE_CLOUD_PROJECT，略過探測")
	}
	uid, err := uuid.Parse(uidStr)
	if err != nil {
		t.Fatalf("PROBE_UID: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// PROBE_MODEL 與 KEEL_GEMINI_MODELS 的單項格式相同，可帶思考等級（例如 gemini-3.5-flash-lite:medium）。
	spec, err := agent.ParseModelSpec(name)
	if err != nil {
		t.Fatalf("PROBE_MODEL: %v", err)
	}
	all, err := agent.NewModelsFromEnv(ctx, []agent.ModelSpec{spec}, agent.EnvTest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseCaches(all) })
	llm, _ := all.Get(spec.Name)
	m := agent.NewModels(&loggingLLM{inner: llm, t: t})
	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ev := &events.Service{Pool: pool, Modules: server.EventModules(pool)}
	svc := &agent.Service{
		Pool: pool, Models: m,
		Chat:        &chat.Service{Pool: pool},
		Attachments: &chat.AttachmentService{Pool: pool, Blob: blob.Local{Dir: t.TempDir()}},
		NewToolbox: func(u, messageID uuid.UUID) *tools.Toolbox {
			return tools.New(pool, ev, u, messageID)
		},
		Now: time.Now,
	}
	conv, err := svc.Chat.CreateConversation(ctx, uid, m.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("conversation %s", conv.ID)
	defer func() {
		if err := svc.Chat.DeleteConversation(context.Background(), uid, conv.ID); err != nil {
			t.Logf("未刪除對話 %s（可能有草稿，請到草稿頁處理後自行刪除）：%v", conv.ID, err)
		}
	}()

	res, err := svc.Reply(ctx, uid, conv.ID, prompt, nil, func(agent.Delta) {})
	if err != nil {
		t.Fatal(err)
	}
	if ids := res.AssistantMessage.EventIDs; len(ids) > 0 {
		t.Logf("注意：模型建立或修改了草稿 %v", ids)
	}
	t.Logf("ANSWER:\n%s", strings.TrimSpace(res.AssistantMessage.Content))
}
