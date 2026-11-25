package agent_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/genai"

	"keel/internal/agent"
	"keel/internal/agent/agenttest"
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
	tool := call("create_draft", lunchArgs(food, "2026-11-19"))
	tool.Usage = um(100, 0, 10, 0)
	f.model.Steps = []agenttest.Step{tool, {Text: "已建立草稿", Usage: um(150, 100, 20, 5)}}
	res, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "記午餐", nil, func(agent.Delta) {})
	testdb.Require(t, err == nil, "reply: %v", err)
	u := res.AssistantMessage.Usage
	testdb.Require(t, u != nil && u.Calls == 2 && u.Tokens == 285 && u.CostUSD == nil, "result usage %+v", u) // scripted 沒有價格

	rows := f.usage(f.conv.ID)
	testdb.Require(t, len(rows) == 2, "rows %+v", rows)
	for _, r := range rows {
		testdb.Require(t, r.kind == "reply" && r.model == f.model.Name() &&
			r.userMsg != nil && *r.userMsg == res.UserMessage.ID && r.asstMsg != nil && *r.asstMsg == res.AssistantMessage.ID,
			"row %+v", r)
	}
	testdb.Require(t, rows[1].prompt == 150 && rows[1].cached == 100 && rows[1].output == 20 && rows[1].thinking == 5, "row %+v", rows[1])

	ms := f.messages(f.conv.ID)
	testdb.Require(t, ms[0].ID == res.AssistantMessage.ID && ms[0].Usage != nil && ms[0].Usage.Calls == 2 && ms[0].Usage.Tokens == 285,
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
	tool := call("create_draft", lunchArgs(food, "2026-11-19"))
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

func TestReply_TitleAndSummaryUsage(t *testing.T) {
	f := setup(t, agenttest.Step{Text: "好的"}, agenttest.Step{Text: "午餐記帳", Usage: um(30, 0, 4, 2)})
	_, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "今天午餐 120", nil, func(agent.Delta) {})
	f.svc.WaitIdle()
	testdb.Require(t, err == nil, "reply: %v", err)
	rows := f.usage(f.conv.ID)
	testdb.Require(t, len(rows) == 1 && rows[0].kind == "title" && rows[0].userMsg == nil && rows[0].asstMsg == nil &&
		rows[0].prompt == 30 && rows[0].thinking == 2, "rows %+v", rows)
}
