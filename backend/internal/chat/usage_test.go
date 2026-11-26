package chat_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"keel/internal/chat"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func insertUsage(t *testing.T, s *chat.Service, uid, cid uuid.UUID, userMsg, asstMsg *uuid.UUID, calls ...chat.LLMCall) error {
	t.Helper()
	return db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		return chat.InsertUsage(context.Background(), tx, uid, cid, userMsg, asstMsg, calls)
	})
}

type usageRow struct {
	kind, model                                  string
	userMsg, asstMsg                             *uuid.UUID
	prompt, cached, output, thinking, toolPrompt int32
}

func usageRows(t *testing.T, s *chat.Service, uid uuid.UUID) []usageRow {
	t.Helper()
	var out []usageRow
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(),
			`SELECT kind, model, user_message_id, assistant_message_id, prompt_tokens, cached_tokens, output_tokens, thinking_tokens, tool_prompt_tokens
			 FROM chat.llm_usage ORDER BY created_at, prompt_tokens`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r usageRow
			if err := rows.Scan(&r.kind, &r.model, &r.userMsg, &r.asstMsg, &r.prompt, &r.cached, &r.output, &r.thinking, &r.toolPrompt); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	testdb.Require(t, err == nil, "query usage: %v", err)
	return out
}

func TestLLMUsage_InsertAndSummarize(t *testing.T) {
	s, uid, _ := setup(t)
	c, _ := s.CreateConversation(context.Background(), uid)
	u := appendMsg(t, s, uid, c.ID, "user", "午餐 120")
	a := appendMsg(t, s, uid, c.ID, "assistant", "好的")
	err := insertUsage(t, s, uid, c.ID, &u.ID, &a.ID,
		chat.LLMCall{Kind: "reply", Model: "gemini-3.5-flash", PromptTokens: 100, OutputTokens: 10},
		chat.LLMCall{Kind: "reply", Model: "gemini-3.5-flash", PromptTokens: 150, CachedTokens: 100, OutputTokens: 20, ThinkingTokens: 5, ToolPromptTokens: 3},
	)
	testdb.Require(t, err == nil, "insert: %v", err)
	rows := usageRows(t, s, uid)
	testdb.Require(t, len(rows) == 2, "rows %d", len(rows))
	r := rows[1]
	testdb.Require(t, r.kind == "reply" && r.model == "gemini-3.5-flash" && *r.userMsg == u.ID && *r.asstMsg == a.ID,
		"row %+v", r)
	testdb.Require(t, r.prompt == 150 && r.cached == 100 && r.output == 20 && r.thinking == 5 && r.toolPrompt == 3, "tokens %+v", r)

	// 標題：兩個訊息 ID 皆為空；空的 calls 不寫入。
	testdb.Require(t, insertUsage(t, s, uid, c.ID, nil, nil, chat.LLMCall{Kind: "title", Model: "gemini-3.5-flash", PromptTokens: 1}) == nil, "title insert")
	testdb.Require(t, insertUsage(t, s, uid, c.ID, nil, nil) == nil, "empty insert")
	rows = usageRows(t, s, uid)
	testdb.Require(t, len(rows) == 3 && rows[2].kind == "title" && rows[2].userMsg == nil && rows[2].asstMsg == nil, "rows %+v", rows)
}

func TestLLMUsage_IsolatedPerUser(t *testing.T) {
	s, a, b := setup(t)
	c, _ := s.CreateConversation(context.Background(), a)
	err := insertUsage(t, s, a, c.ID, nil, nil, chat.LLMCall{Kind: "title", Model: "m", PromptTokens: 1})
	testdb.Require(t, err == nil, "insert: %v", err)
	testdb.Require(t, len(usageRows(t, s, b)) == 0, "B sees A's usage")
	// B 寫入 A 的對話：RLS 看不到對話，WITH CHECK 拒絕。
	err = insertUsage(t, s, b, c.ID, nil, nil, chat.LLMCall{Kind: "title", Model: "m", PromptTokens: 1})
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "want 42501, got %v", err)
}

func TestLLMUsage_IsInsertOnly(t *testing.T) {
	s, uid, _ := setup(t)
	c, _ := s.CreateConversation(context.Background(), uid)
	testdb.Require(t, insertUsage(t, s, uid, c.ID, nil, nil, chat.LLMCall{Kind: "title", Model: "m", PromptTokens: 1}) == nil, "insert")
	for _, q := range []string{`UPDATE chat.llm_usage SET prompt_tokens = 0`, `DELETE FROM chat.llm_usage`} {
		err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
			_, err := tx.Exec(context.Background(), q)
			return err
		})
		var pe *pgconn.PgError
		testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "%s: want 42501, got %v", q, err)
	}
}

func TestSummarizeUsage(t *testing.T) {
	testdb.Require(t, chat.SummarizeUsage(nil) == nil, "nil calls")

	calls := []chat.LLMCall{
		{Kind: "reply", Model: "gemini-3.5-flash", PromptTokens: 1000, CachedTokens: 400, OutputTokens: 200, ThinkingTokens: 300},
		{Kind: "reply", Model: "gemini-3.5-flash", PromptTokens: 2000, OutputTokens: 100},
	}
	u := chat.SummarizeUsage(calls)
	testdb.Require(t, u.Calls == 2 && u.Tokens == 3600, "summary %+v", u)
	// 輸入 $1.50、快取輸入 $0.15、輸出（含思考）$9.00，每百萬 token。
	want := ((1000-400)*1.50 + 400*0.15 + (200+300)*9.00 + 2000*1.50 + 100*9.00) / 1e6
	testdb.Require(t, u.CostUSD != nil && math.Abs(*u.CostUSD-want) < 1e-12, "cost %v want %v", u.CostUSD, want)

	// 模型名稱的 models/ 前綴與版本後綴不影響查價。
	c, ok := chat.CostUSD(chat.LLMCall{Model: "models/gemini-3.5-flash-001", PromptTokens: 1_000_000})
	testdb.Require(t, ok && math.Abs(c-1.50) < 1e-12, "prefixed model cost %v %v", c, ok)

	u = chat.SummarizeUsage(append(calls, chat.LLMCall{Kind: "reply", Model: "unknown", PromptTokens: 10}))
	testdb.Require(t, u.Calls == 3 && u.Tokens == 3610 && u.CostUSD == nil, "unknown model %+v", u)
}

func TestListMessages_AttachesUsage(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid)
	u := appendMsg(t, s, uid, c.ID, "user", "午餐 120")
	a := appendMsg(t, s, uid, c.ID, "assistant", "好的")
	bare := appendMsg(t, s, uid, c.ID, "assistant", "沒有用量")
	err := insertUsage(t, s, uid, c.ID, &u.ID, &a.ID,
		chat.LLMCall{Kind: "reply", Model: "gemini-3.5-flash", PromptTokens: 100, OutputTokens: 10},
		chat.LLMCall{Kind: "reply", Model: "gemini-3.5-flash", PromptTokens: 200, OutputTokens: 20},
	)
	testdb.Require(t, err == nil, "insert: %v", err)
	ms, err := s.ListMessages(ctx, uid, c.ID, 0, 50)
	testdb.Require(t, err == nil && len(ms) == 3, "list %v %d", err, len(ms))
	byID := map[uuid.UUID]chat.Message{}
	for _, m := range ms {
		byID[m.ID] = m
	}
	got := byID[a.ID].Usage
	testdb.Require(t, got != nil && got.Calls == 2 && got.Tokens == 330 && got.CostUSD != nil, "assistant usage %+v", got)
	testdb.Require(t, byID[u.ID].Usage == nil && byID[bare.ID].Usage == nil, "unexpected usage")
}

func TestCostUSD_ByDate(t *testing.T) {
	before := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	after := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	cost := func(model string, at time.Time, c chat.LLMCall) float64 {
		t.Helper()
		c.Model, c.At = model, at
		v, ok := chat.CostUSD(c)
		testdb.Require(t, ok, "%s: no price", model)
		return v
	}
	in := chat.LLMCall{PromptTokens: 1_000_000}
	out := chat.LLMCall{OutputTokens: 1_000_000}
	cached := chat.LLMCall{PromptTokens: 1_000_000, CachedTokens: 1_000_000}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	for _, m := range []string{"gemini-3.6-flash", "gemini-3.7-flash", "gemini-3.8-flash"} {
		testdb.Require(t, near(cost(m, before, in), 0.75) && near(cost(m, after, in), 1.50), "%s input", m)
		testdb.Require(t, near(cost(m, before, out), 3.75) && near(cost(m, after, out), 7.50), "%s output", m)
		testdb.Require(t, near(cost(m, before, cached), 0.075) && near(cost(m, after, cached), 0.15), "%s cached", m)
	}
	testdb.Require(t, near(cost("gemini-3.5-flash", before, in), 1.50) && near(cost("gemini-3.5-flash", after, in), 1.50), "3.5 input")
}

func tokensSince(t *testing.T, s *chat.Service, uid uuid.UUID, since time.Time) int64 {
	t.Helper()
	var n int64
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) (err error) {
		n, err = chat.TokensSince(context.Background(), tx, uid, since)
		return err
	})
	testdb.Require(t, err == nil, "tokens since: %v", err)
	return n
}

// TokensSince 加總 since 之後的 prompt + output + thinking + tool_prompt（與 MessageUsage.Tokens 同算法，快取不重複計），只算本人。
func TestTokensSince(t *testing.T) {
	s, a, b := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, a)
	testdb.Require(t, tokensSince(t, s, a, time.Now().Add(-time.Hour)) == 0, "empty")
	err := insertUsage(t, s, a, c.ID, nil, nil,
		chat.LLMCall{Kind: "reply", Model: "m", PromptTokens: 1000, CachedTokens: 400, OutputTokens: 200, ThinkingTokens: 300, ToolPromptTokens: 7},
		chat.LLMCall{Kind: "title", Model: "m", PromptTokens: 2000, OutputTokens: 100},
	)
	testdb.Require(t, err == nil, "insert: %v", err)
	since := time.Now().Add(-time.Hour)
	testdb.Require(t, tokensSince(t, s, a, since) == 3607, "total %d", tokensSince(t, s, a, since))
	testdb.Require(t, tokensSince(t, s, b, since) == 0, "other user sees usage")
	testdb.Require(t, tokensSince(t, s, a, time.Now().Add(time.Hour)) == 0, "future since")

	// 早於 since 的紀錄不計。
	su := testdb.Superuser(t, s.Pool)
	_, err = su.Exec(ctx, `UPDATE chat.llm_usage SET created_at = now() - interval '2 days' WHERE kind = 'title' AND user_id = $1`, a)
	testdb.Require(t, err == nil, "backdate: %v", err)
	testdb.Require(t, tokensSince(t, s, a, since) == 1507, "after backdate %d", tokensSince(t, s, a, since))
}
