//go:build live

package agent_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/agent"
	"keel/internal/agent/tools"
	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/categories"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

// 冒煙測試：連到真正的 Gemini。未設定 GOOGLE_CLOUD_PROJECT 時略過。
// 執行：go test -tags=live ./internal/agent/ -run Live -v
func TestLive_RecordsLunchAsDraft(t *testing.T) {
	if os.Getenv("GOOGLE_CLOUD_PROJECT") == "" {
		t.Skip("GOOGLE_CLOUD_PROJECT 未設定，略過真模型測試")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	specs, err := agent.ModelSpecsFromEnv(os.Getenv)
	testdb.Require(t, err == nil, "KEEL_GEMINI_MODELS: %v", err)
	m, err := agent.NewModelsFromEnv(ctx, specs, agent.EnvTest)
	testdb.Require(t, err == nil, "model: %v", err)

	pool := testdb.New(t)
	ev := &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}}
	uid := testdb.NewUser(t, pool)
	_, err = (&categories.Service{Pool: pool}).Create(ctx, uid, categories.CreateInput{Kind: categories.KindExpense, Name: "伙食"})
	testdb.Require(t, err == nil, "category: %v", err)
	svc := &agent.Service{
		Pool: pool, Models: m,
		Chat:        &chat.Service{Pool: pool},
		Attachments: &chat.AttachmentService{Pool: pool, Blob: blob.Local{Dir: t.TempDir()}},
		NewToolbox: func(uid, messageID uuid.UUID) *tools.Toolbox {
			return tools.New(pool, ev, uid, messageID)
		},
		Now: time.Now,
	}
	conv, err := svc.Chat.CreateConversation(ctx, uid, m.Default())
	testdb.Require(t, err == nil, "conversation: %v", err)

	res, err := svc.Reply(ctx, uid, conv.ID, "今天午餐 120 元", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply: %v", err)
	t.Logf("assistant: %s", res.AssistantMessage.Content)
	// 真模型在串流模式下要帶回用量與模型名稱。
	u := res.AssistantMessage.Usage
	testdb.Require(t, u != nil && u.Calls >= 1 && u.Tokens > 0, "usage %+v", u)
	t.Logf("usage: calls=%d tokens=%d model=%s", u.Calls, u.Tokens, u.Model)
	err = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT kind, prompt_tokens, cached_tokens, output_tokens, thinking_tokens FROM chat.llm_usage ORDER BY created_at, id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var kind string
			var p, c, o, th int32
			if err := rows.Scan(&kind, &p, &c, &o, &th); err != nil {
				return err
			}
			t.Logf("  %s prompt=%d cached=%d output=%d thinking=%d", kind, p, c, o, th)
		}
		return rows.Err()
	})
	testdb.Require(t, err == nil, "usage rows: %v", err)

	drafts, err := ev.List(ctx, uid, events.ListFilter{Status: "draft"})
	testdb.Require(t, err == nil && len(drafts) == 1, "drafts %d %v", len(drafts), err)
	confirmed, err := ev.List(ctx, uid, events.ListFilter{Status: "confirmed"})
	testdb.Require(t, err == nil && len(confirmed) == 0, "confirmed %d %v", len(confirmed), err)
}
