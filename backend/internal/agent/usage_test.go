package agent_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/genai"

	"keel/internal/agent"
	"keel/internal/agent/agenttest"
	"keel/internal/agent/tools"
	"keel/internal/chat"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

type usageRow struct {
	kind, model      string
	userMsg, asstMsg *uuid.UUID
	prompt, cached   int32
	output, thinking int32
}

func (f *fixture) usage(convID uuid.UUID) []usageRow {
	f.t.Helper()
	var out []usageRow
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(f.ctx,
			`SELECT kind, model, user_message_id, assistant_message_id, prompt_tokens, cached_tokens, output_tokens, thinking_tokens
			 FROM chat.llm_usage WHERE conversation_id = $1 ORDER BY created_at, prompt_tokens`, convID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r usageRow
			if err := rows.Scan(&r.kind, &r.model, &r.userMsg, &r.asstMsg, &r.prompt, &r.cached, &r.output, &r.thinking); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	testdb.Require(f.t, err == nil, "query usage: %v", err)
	return out
}

func um(prompt, cached, output, thoughts int32) *genai.GenerateContentResponseUsageMetadata {
	return &genai.GenerateContentResponseUsageMetadata{
		PromptTokenCount: prompt, CachedContentTokenCount: cached, CandidatesTokenCount: output, ThoughtsTokenCount: thoughts,
	}
}

func TestReply_RecordsUsagePerCall(t *testing.T) {
	f := setup(t)
	food := f.category("伙食")
	f.setTitle(f.conv.ID, "午餐") // 不產生標題，只看回覆的呼叫
	tool := call("create_draft", lunchArgs(f.code(f.conv.ID, food), "2026-11-19"))
	tool.Usage = um(100, 0, 10, 0)
	f.model.Steps = []agenttest.Step{tool, {Text: "已建立草稿", Usage: um(150, 100, 20, 5)}}
	res, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "記午餐", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply: %v", err)
	u := res.AssistantMessage.Usage
	testdb.Require(t, u != nil && u.Calls == 2 && u.Tokens == 185, "result usage %+v", u)

	rows := f.usage(f.conv.ID)
	testdb.Require(t, len(rows) == 2, "rows %+v", rows)
	for _, r := range rows {
		testdb.Require(t, r.kind == "reply" && r.model == f.model.Name() &&
			r.userMsg != nil && *r.userMsg == res.UserMessage.ID && r.asstMsg != nil && *r.asstMsg == res.AssistantMessage.ID,
			"row %+v", r)
	}
	testdb.Require(t, rows[1].prompt == 150 && rows[1].cached == 100 && rows[1].output == 20 && rows[1].thinking == 5, "row %+v", rows[1])

	ms := f.messages(f.conv.ID)
	testdb.Require(t, ms[0].ID == res.AssistantMessage.ID && ms[0].Usage != nil && ms[0].Usage.Calls == 2 && ms[0].Usage.Tokens == 185,
		"listed usage %+v", ms[0].Usage)
}

func TestReply_UsageCountsEachCallOnce(t *testing.T) {
	f := setup(t)
	f.setTitle(f.conv.ID, "已有標題")
	f.model.Steps = []agenttest.Step{{Text: "好的，已記下", Usage: um(100, 0, 10, 0), PartialUsage: true}}
	_, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "你好", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply: %v", err)
	rows := f.usage(f.conv.ID)
	testdb.Require(t, len(rows) == 1 && rows[0].prompt == 100, "rows %+v", rows)
}

func TestReply_UsageRecordedOnFailure(t *testing.T) {
	f := setup(t)
	food := f.category("伙食")

	// (a) 建立草稿後模型錯誤：用量連到「回覆中斷」訊息。
	f.setTitle(f.conv.ID, "a")
	tool := call("create_draft", lunchArgs(f.code(f.conv.ID, food), "2026-11-19"))
	tool.Usage = um(100, 0, 10, 0)
	f.model.Steps = []agenttest.Step{tool, {Err: errors.New("model down")}}
	res, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "記午餐", nil, func(agent.Delta) {})
	testdb.Require(t, err != nil && res.AssistantMessage.ID != uuid.Nil, "want interrupted reply: %v", err)
	rows := f.usage(f.conv.ID)
	testdb.Require(t, len(rows) == 1 && rows[0].asstMsg != nil && *rows[0].asstMsg == res.AssistantMessage.ID &&
		*rows[0].userMsg == res.UserMessage.ID, "(a) rows %+v", rows)

	// (b) 第一次呼叫就失敗、沒有用量：不寫入。
	conv := f.newConv(f.uid)
	f.setTitle(conv.ID, "b")
	f.model.Steps = []agenttest.Step{{Err: errors.New("model down")}}
	_, err = f.svc.Reply(f.ctx, f.uid, conv.ID, "你好", nil, func(agent.Delta) {})
	testdb.Require(t, err != nil, "(b) want error")
	testdb.Require(t, len(f.usage(conv.ID)) == 0, "(b) rows %+v", f.usage(conv.ID))

	// (c) 已有一次帶用量的呼叫（查詢工具，沒有草稿），之後失敗：寫入且沒有 AI 回覆 ID。
	conv = f.newConv(f.uid)
	f.setTitle(conv.ID, "c")
	q := call("list_categories", map[string]any{})
	q.Usage = um(80, 0, 5, 0)
	f.model.Steps = []agenttest.Step{q, {Err: errors.New("model down")}}
	res, err = f.svc.Reply(f.ctx, f.uid, conv.ID, "有哪些分類", nil, func(agent.Delta) {})
	testdb.Require(t, err != nil && res.AssistantMessage.ID == uuid.Nil, "(c) want plain error: %v %+v", err, res.AssistantMessage)
	rows = f.usage(conv.ID)
	testdb.Require(t, len(rows) == 1 && rows[0].asstMsg == nil && *rows[0].userMsg == res.UserMessage.ID && rows[0].prompt == 80, "(c) rows %+v", rows)
}

// cachingModels 把服務的模型包上 CachingLLM，建立快取時回報 tokens 個 token。
func (f *fixture) cachingModels(tokens int32) {
	caches := &fakeCaches{tokens: tokens, now: func() time.Time { return fixedNow }}
	f.svc.Models = agent.NewModels(&agent.CachingLLM{Inner: f.model, Caches: caches, Model: f.model.Name(), Now: func() time.Time { return fixedNow }})
}

// 回覆時建立快取：cache_create 與回覆的呼叫一起寫入，連到同一則使用者訊息與 AI 回覆，計入這則回覆的用量。
func TestReply_RecordsCacheCreateUsage(t *testing.T) {
	f := setup(t)
	f.setTitle(f.conv.ID, "a")
	f.cachingModels(4096)
	f.model.Steps = []agenttest.Step{{Text: "好的", Usage: um(5000, 4096, 10, 0)}}
	res, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "你好", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply: %v", err)
	u := res.AssistantMessage.Usage
	testdb.Require(t, u != nil && u.Calls == 1 && u.Tokens == 4096+(5000-4096)+10, "usage %+v", u) // 建立快取不算一次模型呼叫
	rows := f.usage(f.conv.ID)
	testdb.Require(t, len(rows) == 2, "rows %+v", rows)
	kinds := map[string]usageRow{}
	for _, r := range rows {
		testdb.Require(t, r.userMsg != nil && *r.userMsg == res.UserMessage.ID && r.asstMsg != nil && *r.asstMsg == res.AssistantMessage.ID, "row %+v", r)
		kinds[r.kind] = r
	}
	cc, ok := kinds["cache_create"]
	testdb.Require(t, ok && cc.prompt == 4096 && cc.cached == 0 && cc.model == f.model.Name(), "cache_create %+v", rows)

	// 同一快取在 TTL 內重用：下一輪不再記 cache_create。
	f.model.Steps = append(f.model.Steps, agenttest.Step{Text: "好的", Usage: um(5000, 4096, 10, 0)})
	_, err = f.svc.Reply(f.ctx, f.uid, f.conv.ID, "再一次", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply 2: %v", err)
	n := 0
	for _, r := range f.usage(f.conv.ID) {
		if r.kind == "cache_create" {
			n++
		}
	}
	testdb.Require(t, n == 1, "cache_create rows %d", n)
}

// 回覆失敗而沒有保存 AI 回覆：已建立快取的用量照常寫入並計入每日上限。
func TestReply_CacheCreateUsageKeptOnFailure(t *testing.T) {
	f := setup(t)
	f.setTitle(f.conv.ID, "a")
	f.cachingModels(4096)
	f.model.Steps = []agenttest.Step{{Err: errors.New("model down")}}
	res, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "你好", nil, func(agent.Delta) {})
	testdb.Require(t, err != nil && res.AssistantMessage.ID == uuid.Nil, "want error: %v", err)
	rows := f.usage(f.conv.ID)
	testdb.Require(t, len(rows) == 1 && rows[0].kind == "cache_create" && rows[0].asstMsg == nil &&
		rows[0].userMsg != nil && *rows[0].userMsg == res.UserMessage.ID, "rows %+v", rows)
	var used int64
	err = db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) (err error) {
		used, err = chat.TokensSince(f.ctx, tx, f.uid, fixedNow.Add(-time.Hour))
		return err
	})
	testdb.Require(t, err == nil && used == 4096, "used %d %v", used, err)
}

// 工具呼叫成功後下一次模型呼叫失敗：cache_create 與已完成的回覆呼叫都寫入，並計入每日上限。
func TestReply_CacheCreateUsageKeptOnMidReplyFailure(t *testing.T) {
	f := setup(t)
	f.setTitle(f.conv.ID, "a")
	f.cachingModels(4096)
	q := call("list_categories", map[string]any{})
	q.Usage = um(5000, 4096, 5, 0)
	f.model.Steps = []agenttest.Step{q, {Err: errors.New("model down")}}
	res, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "有哪些分類", nil, func(agent.Delta) {})
	testdb.Require(t, err != nil && res.AssistantMessage.ID == uuid.Nil, "want error: %v", err)
	rows := f.usage(f.conv.ID)
	kinds := map[string]int{}
	for _, r := range rows {
		testdb.Require(t, r.asstMsg == nil && r.userMsg != nil && *r.userMsg == res.UserMessage.ID, "row %+v", r)
		kinds[r.kind]++
	}
	testdb.Require(t, len(rows) == 2 && kinds["cache_create"] == 1 && kinds["reply"] == 1, "rows %+v", rows)
	var used int64
	err = db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) (err error) {
		used, err = chat.TokensSince(f.ctx, tx, f.uid, fixedNow.Add(-time.Hour))
		return err
	})
	testdb.Require(t, err == nil && used == 4096+(5000-4096)+5, "used %d %v", used, err)
}

func TestReply_TitleAndSummaryUsage(t *testing.T) {
	f := setup(t, agenttest.Step{Text: "好的"}, agenttest.Step{Text: "午餐記帳", Usage: um(30, 0, 4, 2)})
	_, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "今天午餐 120", nil, func(agent.Delta) {})
	f.svc.WaitIdle()
	testdb.Require(t, err == nil, "reply: %v", err)
	rows := f.usage(f.conv.ID)
	testdb.Require(t, len(rows) == 1 && rows[0].kind == "title" && rows[0].userMsg == nil && rows[0].asstMsg == nil &&
		rows[0].prompt == 30 && rows[0].thinking == 2, "rows %+v", rows)
}

func limit(n int64) *int64 { return &n }

// seedUsage 以 f.uid 在對話 convID 寫入一筆 tokens 個 token 的用量（今天）。
func (f *fixture) seedUsage(uid, convID uuid.UUID, tokens int32) {
	f.t.Helper()
	err := db.WithUserTx(f.ctx, f.pool, uid, func(tx pgx.Tx) error {
		return chat.InsertUsage(f.ctx, tx, uid, convID, nil, nil, []chat.LLMCall{{Kind: "title", Model: "m", PromptTokens: tokens - 1, OutputTokens: 1}})
	})
	testdb.Require(f.t, err == nil, "seed usage: %v", err)
}

// 當天用量達上限：呼叫模型前就回 rate_limited，不保存使用者訊息、不呼叫模型；未達上限照常回覆。
func TestReply_DailyTokenLimit(t *testing.T) {
	f := setup(t, agenttest.Step{Text: "好的"})
	f.setTitle(f.conv.ID, "記帳")
	f.svc.DailyTokenLimit = limit(100)
	other := f.newConv(f.uid)
	f.seedUsage(f.uid, other.ID, 99) // 其他對話的用量也算

	_, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "午餐 120", nil, nil)
	testdb.Require(t, err == nil, "under limit: %v", err)

	f.seedUsage(f.uid, other.ID, 1)
	n := len(f.model.Requests)
	_, err = f.svc.Reply(f.ctx, f.uid, f.conv.ID, "晚餐 200", nil, nil)
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "rate_limited" && ae.Message == "今日 AI 用量已達上限，明天 00:00 重置", "err %v", err)
	testdb.Require(t, len(f.model.Requests) == n, "model called over limit")
	ms := f.messages(f.conv.ID)
	testdb.Require(t, len(ms) == 2 && ms[0].Role == "assistant", "user message saved over limit: %d", len(ms))
	// fixedNow 為台北 09:00，到隔日 00:00 還有 15 小時。
	testdb.Require(t, agent.RetryAfter(err) == 15*time.Hour, "retry after %v", agent.RetryAfter(err))

	// 其他使用者不受影響。
	stranger := testdb.NewUser(t, f.pool)
	sc := f.newConv(stranger)
	title := "記帳" // 有標題才不會在背景多呼叫一次模型
	_, err = f.svc.Chat.UpdateConversation(f.ctx, stranger, sc.ID, &title, nil)
	testdb.Require(t, err == nil, "set title: %v", err)
	f.model.Steps = append(f.model.Steps, agenttest.Step{Text: "好的"})
	_, err = f.svc.Reply(f.ctx, stranger, sc.ID, "午餐", nil, nil)
	testdb.Require(t, err == nil, "other user: %v", err)

	// 0 表示不限制。
	f.svc.DailyTokenLimit = limit(0)
	f.model.Steps = append(f.model.Steps, agenttest.Step{Text: "好的"})
	_, err = f.svc.Reply(f.ctx, f.uid, f.conv.ID, "晚餐 200", nil, nil)
	testdb.Require(t, err == nil, "unlimited: %v", err)
}

func TestDailyTokenLimitFromEnv(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "KEEL_AI_DAILY_TOKENS" {
				return v
			}
			return ""
		}
	}
	for v, want := range map[string]int64{"": 1_000_000, "0": 0, "250000": 250_000, " 42 ": 42} {
		got, err := agent.DailyTokenLimitFromEnv(env(v))
		testdb.Require(t, err == nil && got == want, "%q: got %d %v, want %d", v, got, err, want)
	}
	for _, v := range []string{"-1", "abc", "1e6", "1_000"} {
		_, err := agent.DailyTokenLimitFromEnv(env(v))
		testdb.Require(t, err != nil, "%q: want error", v)
	}
}

func TestRetryAfter_NextTaipeiMidnight(t *testing.T) {
	cases := map[time.Time]time.Duration{
		time.Date(2026, 11, 19, 15, 59, 59, 0, time.UTC): time.Second,    // 台北 23:59:59
		time.Date(2026, 11, 19, 16, 0, 0, 0, time.UTC):   24 * time.Hour, // 台北 00:00
		time.Date(2026, 11, 19, 1, 0, 0, 0, time.UTC):    15 * time.Hour, // 台北 09:00
	}
	for now, want := range cases {
		if got := agent.UntilTaipeiMidnight(now); got != want {
			t.Errorf("UntilTaipeiMidnight(%v) = %v, want %v", now, got, want)
		}
	}
}

// withLookup 讓工具箱的營養查詢走同一個腳本模型（依序取用 Steps）。
func (f *fixture) withLookup() {
	inner := f.svc.NewToolbox
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	f.svc.NewToolbox = func(uid, messageID uuid.UUID) *tools.Toolbox {
		tb := inner(uid, messageID)
		tb.Lookup = l
		return tb
	}
}

const lookupJSON = `[{"found": true, "kind": "packaged", "name": "肉燥麵", "brand": "統一", "base_amount": "100", "base_unit": "g", "nutrients": {"energy": "470"}, "source": "official"}]`

// 營養查詢的用量與回覆一起寫入，連到本輪的使用者訊息與 AI 回覆，並計入回覆的用量摘要。
func TestReply_LookupUsageLinkedToReply(t *testing.T) {
	f := setup(t)
	f.withLookup()
	f.setTitle(f.conv.ID, "已有標題")
	c := call("lookup_food_nutrition", map[string]any{"items": []any{map[string]any{"query": "統一肉燥麵", "kind": "packaged"}}})
	c.Usage = um(100, 0, 10, 0)
	f.model.Steps = []agenttest.Step{c, {Text: lookupJSON, Usage: um(50, 0, 30, 5)}, {Text: "查到了", Usage: um(150, 0, 20, 0)}}
	res, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "統一肉燥麵的熱量", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply: %v", err)
	u := res.AssistantMessage.Usage
	testdb.Require(t, u != nil && u.Calls == 3 && u.Tokens == 110+85+170, "result usage %+v", u)
	var lookups int
	for _, r := range f.usage(f.conv.ID) {
		testdb.Require(t, r.userMsg != nil && *r.userMsg == res.UserMessage.ID && r.asstMsg != nil && *r.asstMsg == res.AssistantMessage.ID, "row %+v", r)
		if r.kind == "food_lookup" {
			lookups++
			testdb.Require(t, r.prompt == 50 && r.output == 30, "lookup row %+v", r)
		}
	}
	testdb.Require(t, lookups == 1, "lookup rows %d", lookups)
}

// 營養查詢之後模型失敗：查詢的用量仍寫入並連到使用者訊息。
func TestReply_LookupUsageKeptOnFailure(t *testing.T) {
	f := setup(t)
	f.withLookup()
	f.setTitle(f.conv.ID, "已有標題")
	c := call("lookup_food_nutrition", map[string]any{"items": []any{map[string]any{"query": "統一肉燥麵", "kind": "packaged"}}})
	f.model.Steps = []agenttest.Step{c, {Text: lookupJSON, Usage: um(50, 0, 30, 5)}, {Err: errors.New("model down")}}
	res, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "統一肉燥麵的熱量", nil, func(agent.Delta) {})
	testdb.Require(t, err != nil, "want error")
	rows := f.usage(f.conv.ID)
	testdb.Require(t, len(rows) == 1 && rows[0].kind == "food_lookup" && rows[0].userMsg != nil && *rows[0].userMsg == res.UserMessage.ID, "rows %+v", rows)
}

// 今日用量：本人自台北今天 00:00 起的計費 token 與每日上限；昨天與他人的用量不計。
func TestTodayUsage(t *testing.T) {
	f := setup(t)
	f.svc.DailyTokenLimit = limit(1000)
	f.seedUsage(f.uid, f.conv.ID, 300)
	stranger := testdb.NewUser(t, f.pool)
	f.seedUsage(stranger, f.newConv(stranger).ID, 500)
	// 台北昨天 23:59 的用量。fixedNow 為台北 2026-11-19 09:00。
	yesterday := f.newConv(f.uid)
	f.seedUsage(f.uid, yesterday.ID, 200)
	su := testdb.Superuser(t, f.pool)
	_, err := su.Exec(f.ctx, `UPDATE chat.llm_usage SET created_at = $1 WHERE conversation_id = $2`,
		time.Date(2026, 11, 18, 15, 59, 0, 0, time.UTC), yesterday.ID)
	testdb.Require(t, err == nil, "backdate: %v", err)

	got, err := f.svc.TodayUsage(f.ctx, f.uid)
	testdb.Require(t, err == nil && got == (agent.TodayUsage{Used: 300, Limit: 1000}), "usage %+v %v", got, err)

	f.svc.DailyTokenLimit = limit(0)
	got, err = f.svc.TodayUsage(f.ctx, f.uid)
	testdb.Require(t, err == nil && got == (agent.TodayUsage{Used: 300, Limit: 0}), "unlimited %+v %v", got, err)

	// 上限設定錯誤：回 internal。
	t.Setenv("KEEL_AI_DAILY_TOKENS", "abc")
	bad := &agent.Service{Pool: f.pool, Now: func() time.Time { return fixedNow }}
	_, err = bad.TodayUsage(f.ctx, f.uid)
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "internal" && ae.Message == "AI 用量上限設定錯誤", "err %v", err)
}
