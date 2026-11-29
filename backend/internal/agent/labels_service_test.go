package agent_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"keel/internal/agent"
	"keel/internal/agent/agenttest"
	"keel/internal/agent/tools"
	"keel/internal/platform/testdb"
)

// labeledModels 把服務的模型包上 Env 為 prod 的 CachingLLM；快取一律建立失敗，請求照原樣（加上標籤）送到 Scripted。
func (f *fixture) labeledModels() {
	caches := &fakeCaches{err: errors.New("no cache"), now: func() time.Time { return fixedNow }}
	f.svc.Models = agent.NewModels(&agent.CachingLLM{Inner: f.model, Caches: caches, Model: f.model.Name(), Env: agent.EnvProd, Now: func() time.Time { return fixedNow }})
}

// requireLabels 檢查第 i 個模型請求的標籤。
func (f *fixture) requireLabels(i int, kind string) {
	f.t.Helper()
	testdb.Require(f.t, len(f.model.Requests) > i, "requests %d, want > %d", len(f.model.Requests), i)
	l := f.model.Requests[i].Config.Labels
	testdb.Require(f.t, l["env"] == "prod" && l["user"] == f.uid.String() && l["kind"] == kind, "request %d labels %v, want kind %s", i, l, kind)
}

func TestReply_Labels(t *testing.T) {
	f := setup(t, agenttest.Step{Text: "好的"}, agenttest.Step{Text: "午餐記帳"})
	f.labeledModels()
	_, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "今天午餐 120", nil, func(agent.Delta) {})
	f.svc.WaitIdle()
	testdb.Require(t, err == nil, "reply: %v", err)
	f.requireLabels(0, "reply")
	f.requireLabels(1, "title")
}

func TestSummary_Labels(t *testing.T) {
	f := setup(t)
	f.labeledModels()
	f.setTitle(f.conv.ID, "長對話")
	f.seed(29)
	f.model.Steps = []agenttest.Step{{Err: errors.New("model down")}, {Text: "第 32 則"}, {Text: "先前摘要一"}}
	_, err := f.svc.Reply(f.ctx, f.uid, f.conv.ID, "第 30 則", nil, func(agent.Delta) {})
	testdb.Require(t, err != nil, "want model error")
	_, err = f.svc.Reply(f.ctx, f.uid, f.conv.ID, "第 31 則", nil, func(agent.Delta) {})
	f.svc.WaitIdle()
	testdb.Require(t, err == nil && len(f.model.Requests) == 3, "reply: %v requests %d", err, len(f.model.Requests))
	f.requireLabels(2, "summary")
}

func TestImageNote_Labels(t *testing.T) {
	f := setup(t)
	f.labeledModels()
	f.setTitle(f.conv.ID, "截圖")
	att, err := f.svc.Attachments.Upload(f.ctx, f.uid, bytes.NewReader(pngBytes))
	testdb.Require(t, err == nil, "upload: %v", err)
	f.model.Steps = []agenttest.Step{{Text: "好的"}, {Text: "一盤炒青菜"}}
	_, err = f.svc.Reply(f.ctx, f.uid, f.conv.ID, "看這張", []uuid.UUID{att.ID}, func(agent.Delta) {})
	f.svc.WaitIdle()
	testdb.Require(t, err == nil, "reply: %v", err)
	f.requireLabels(0, "reply")
	f.requireLabels(1, "image_note")
}

// 營養查詢由對話回覆中的工具呼叫：覆寫成 food_lookup，不沿用 reply。
func TestLookup_Labels(t *testing.T) {
	f := setup(t, agenttest.Step{Text: "```json\n[{\"found\": false}]\n```"})
	f.labeledModels()
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	ctx := agent.WithCallLabels(context.Background(), f.uid, "reply")
	_, _, err := l.Lookup(ctx, f.uid, f.conv.ID, []tools.LookupItem{itemNoodle})
	testdb.Require(t, err == nil, "lookup: %v", err)
	f.requireLabels(0, "food_lookup")
}
