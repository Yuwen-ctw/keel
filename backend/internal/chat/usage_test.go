package chat_test

import (
	"context"
	"errors"
	"reflect"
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
	c, _ := s.CreateConversation(context.Background(), uid, "scripted")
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
	c, _ := s.CreateConversation(context.Background(), a, "scripted")
	err := insertUsage(t, s, a, c.ID, nil, nil, chat.LLMCall{Kind: "title", Model: "m", PromptTokens: 1})
	testdb.Require(t, err == nil, "insert: %v", err)
	testdb.Require(t, len(usageRows(t, s, b)) == 0, "B sees A's usage")
	// B 以 A 的對話 ID 寫入：RLS 看不到對話，對話 ID 寫為 NULL，只記在 B 名下，A 的對話用量不變。
	err = insertUsage(t, s, b, c.ID, nil, nil, chat.LLMCall{Kind: "title", Model: "m", PromptTokens: 1})
	testdb.Require(t, err == nil, "insert: %v", err)
	testdb.Require(t, conversationUsage(t, s, a, c.ID).Tokens == 1, "A 的對話用量不應增加")
	testdb.Require(t, len(usageRows(t, s, a)) == 1, "A 不應看到 B 的用量")
	var conv *uuid.UUID
	err = db.WithUserTx(context.Background(), s.Pool, b, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT conversation_id FROM chat.llm_usage`).Scan(&conv)
	})
	testdb.Require(t, err == nil && conv == nil, "B 的用量列對話 ID 應為 NULL: %v %v", err, conv)
	// 直接寫入 A 的對話 ID 仍被 WITH CHECK 拒絕。
	err = db.WithUserTx(context.Background(), s.Pool, b, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(),
			`INSERT INTO chat.llm_usage (user_id, conversation_id, kind, model) VALUES ($1, $2, 'title', 'm')`, b, c.ID)
		return err
	})
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "want 42501, got %v", err)
}

func TestLLMUsage_IsInsertOnly(t *testing.T) {
	s, uid, _ := setup(t)
	c, _ := s.CreateConversation(context.Background(), uid, "scripted")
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
		{Kind: "reply", Model: "a", PromptTokens: 1000, CachedTokens: 400, OutputTokens: 200, ThinkingTokens: 300},
		{Kind: "reply", Model: "b", PromptTokens: 2000, OutputTokens: 100, ToolPromptTokens: 5},
		{Kind: "cache_create", Model: "b", PromptTokens: 4096},
	}
	u := chat.SummarizeUsage(calls)
	// 計費 token：命中快取的輸入不計，快取建立計入。Model 取最後一筆呼叫的模型。
	testdb.Require(t, u.Calls == 2 && u.Tokens == 600+200+300+2105+4096 && u.Model == "b", "summary %+v", u)
	// 異常資料（命中數大於輸入）不會讓計費 token 變負數。
	testdb.Require(t, chat.BillableTokens(chat.LLMCall{PromptTokens: 10, CachedTokens: 30, OutputTokens: 2}) == 2, "negative clamp")
}

func conversationUsage(t *testing.T, s *chat.Service, uid, cid uuid.UUID) chat.ConversationUsage {
	t.Helper()
	var cu chat.ConversationUsage
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) (err error) {
		cu, err = chat.ConversationUsageOf(context.Background(), tx, cid)
		return err
	})
	testdb.Require(t, err == nil, "conversation usage: %v", err)
	return cu
}

// 對話累計依模型分組（含標題呼叫），tokens 多的在前，不含其他對話。
func TestConversationUsage_GroupsByModel(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid, "scripted")
	other, _ := s.CreateConversation(ctx, uid, "scripted")
	testdb.Require(t, insertUsage(t, s, uid, c.ID, nil, nil,
		chat.LLMCall{Kind: "reply", Model: "a", PromptTokens: 100, CachedTokens: 60, OutputTokens: 10},
		chat.LLMCall{Kind: "reply", Model: "b", PromptTokens: 500, CachedTokens: 100, OutputTokens: 50},
		chat.LLMCall{Kind: "title", Model: "a", PromptTokens: 20, OutputTokens: 5},
		chat.LLMCall{Kind: "cache_create", Model: "a", PromptTokens: 200},
	) == nil, "insert")
	testdb.Require(t, insertUsage(t, s, uid, other.ID, nil, nil,
		chat.LLMCall{Kind: "reply", Model: "a", PromptTokens: 999},
	) == nil, "insert other")
	got := conversationUsage(t, s, uid, c.ID)
	want := []chat.ModelUsage{{Model: "b", Calls: 1, Tokens: 450}, {Model: "a", Calls: 2, Tokens: 275}}
	testdb.Require(t, got.Tokens == 725 && reflect.DeepEqual(got.ByModel, want), "usage %+v", got)
}

func TestConversationUsage_Empty(t *testing.T) {
	s, uid, _ := setup(t)
	c, _ := s.CreateConversation(context.Background(), uid, "scripted")
	got := conversationUsage(t, s, uid, c.ID)
	testdb.Require(t, got.Tokens == 0 && got.ByModel != nil && len(got.ByModel) == 0, "usage %+v", got)
}

func TestListMessages_AttachesUsage(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid, "scripted")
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
	testdb.Require(t, got != nil && got.Calls == 2 && got.Tokens == 330 && got.Model == "gemini-3.5-flash", "assistant usage %+v", got)
	testdb.Require(t, byID[u.ID].Usage == nil && byID[bare.ID].Usage == nil, "unexpected usage")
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

// TokensSince 加總 since 之後的計費 token（與 MessageUsage.Tokens 同算法：命中快取的輸入不計，快取建立計入），只算本人。
func TestTokensSince(t *testing.T) {
	s, a, b := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, a, "scripted")
	testdb.Require(t, tokensSince(t, s, a, time.Now().Add(-time.Hour)) == 0, "empty")
	err := insertUsage(t, s, a, c.ID, nil, nil,
		chat.LLMCall{Kind: "reply", Model: "m", PromptTokens: 1000, CachedTokens: 400, OutputTokens: 200, ThinkingTokens: 300, ToolPromptTokens: 7},
		chat.LLMCall{Kind: "title", Model: "m", PromptTokens: 2000, OutputTokens: 100},
		chat.LLMCall{Kind: "cache_create", Model: "m", PromptTokens: 4096},
	)
	testdb.Require(t, err == nil, "insert: %v", err)
	since := time.Now().Add(-time.Hour)
	testdb.Require(t, tokensSince(t, s, a, since) == 600+200+300+7+2100+4096, "total %d", tokensSince(t, s, a, since))
	testdb.Require(t, tokensSince(t, s, b, since) == 0, "other user sees usage")
	testdb.Require(t, tokensSince(t, s, a, time.Now().Add(time.Hour)) == 0, "future since")

	// 早於 since 的紀錄不計。
	su := testdb.Superuser(t, s.Pool)
	_, err = su.Exec(ctx, `UPDATE chat.llm_usage SET created_at = now() - interval '2 days' WHERE kind = 'title' AND user_id = $1`, a)
	testdb.Require(t, err == nil, "backdate: %v", err)
	testdb.Require(t, tokensSince(t, s, a, since) == 600+200+300+7+4096, "after backdate %d", tokensSince(t, s, a, since))
}

// 對話刪除後才寫入的用量（背景標題、摘要，或與刪除競爭的回覆）仍保留並計入每日上限，三個 ID 寫為 NULL。
func TestInsertUsage_AfterConversationDeleted(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid, "scripted")
	u := appendMsg(t, s, uid, c.ID, "user", "午餐 120")
	a := appendMsg(t, s, uid, c.ID, "assistant", "好的")
	since := time.Now().Add(-time.Hour)
	testdb.Require(t, s.DeleteConversation(ctx, uid, c.ID) == nil, "delete")

	err := insertUsage(t, s, uid, c.ID, nil, nil, chat.LLMCall{Kind: "title", Model: "m", PromptTokens: 20, OutputTokens: 2})
	testdb.Require(t, err == nil, "刪除後寫入標題用量: %v", err)
	err = insertUsage(t, s, uid, c.ID, &u.ID, &a.ID, chat.LLMCall{Kind: "reply", Model: "m", PromptTokens: 100, OutputTokens: 10})
	testdb.Require(t, err == nil, "刪除後寫入回覆用量（訊息已刪）: %v", err)

	testdb.Require(t, tokensSince(t, s, uid, since) == 132, "tokens %d", tokensSince(t, s, uid, since))
	var n int
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM chat.llm_usage
			WHERE conversation_id IS NULL AND user_message_id IS NULL AND assistant_message_id IS NULL`).Scan(&n)
	})
	testdb.Require(t, err == nil && n == 2, "用量列應寫入且 ID 為 NULL: %v %d", err, n)
}

// 對話仍在、只有訊息不存在時，對話 ID 照常寫入，訊息 ID 寫為 NULL。
func TestInsertUsage_MissingMessageKeepsConversation(t *testing.T) {
	s, uid, _ := setup(t)
	ctx := context.Background()
	c, _ := s.CreateConversation(ctx, uid, "scripted")
	gone := uuid.New()
	err := insertUsage(t, s, uid, c.ID, &gone, &gone, chat.LLMCall{Kind: "reply", Model: "m", PromptTokens: 5})
	testdb.Require(t, err == nil, "insert: %v", err)
	testdb.Require(t, conversationUsage(t, s, uid, c.ID).Tokens == 5, "應計入對話用量")
	rows := usageRows(t, s, uid)
	testdb.Require(t, len(rows) == 1 && rows[0].userMsg == nil && rows[0].asstMsg == nil, "rows %+v", rows)
}
