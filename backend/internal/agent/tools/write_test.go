package tools_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/agent/tools"
	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/categories"
	"keel/internal/finance/metrics"
	"keel/internal/platform/apperr"
	"keel/internal/platform/testdb"
)

func linesOf(t *testing.T, ev events.Event) finance.Lines {
	t.Helper()
	var l finance.Lines
	testdb.Require(t, json.Unmarshal(ev.Payload["finance"], &l) == nil, "decode payload %s", ev.Payload["finance"])
	return l
}

func expenseLines(food uuid.UUID, amount string) map[string]any {
	return map[string]any{"expenses": []any{map[string]any{"amount": amount, "merchant": "全聯", "category_id": food.String()}}}
}

func (f *fixture) eventCount() int {
	f.t.Helper()
	evs, err := f.ev.List(f.ctx, f.uid, events.ListFilter{})
	testdb.Require(f.t, err == nil, "list events: %v", err)
	return len(evs)
}

// 草稿來源為 chat 與觸發的訊息 ID；Touched 記錄該事件。
func TestCreateDraft_SourceIsChatMessage(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	res, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Note: "午餐", Finance: expenseLines(food, "350")})
	testdb.Require(t, err == nil, "create draft: %v", err)
	ev := res.Event
	testdb.Require(t, ev.Status == "draft" && ev.Kind == "general" && ev.Note == "午餐", "event %+v", ev)
	testdb.Require(t, ev.Source == events.Source{Type: "chat", Ref: f.tb.MessageID.String()}, "source %+v", ev.Source)
	l := linesOf(t, ev)
	testdb.Require(t, len(l.Expenses) == 1 && l.Expenses[0].ID != nil && l.Expenses[0].Amount.String() == "350", "lines %s", ev.Payload["finance"])
	testdb.Require(t, len(f.tb.Touched) == 1 && f.tb.Touched[0] == ev.ID, "touched %v", f.tb.Touched)

	got, err := f.ev.Get(f.ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil && got.Status == "draft" && got.Source.Type == "chat", "get %+v %v", got, err)
}

func TestCreateDraft_RejectsAmendmentKindAndUnknownFields(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")

	_, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "amendment", OccurredOn: "2026-03-02", Finance: expenseLines(food, "350")})
	wantCode(t, err, "invalid")
	testdb.Require(t, err.(*apperr.Error).Field == "kind", "field %v", err)

	bad := expenseLines(food, "350")
	bad["bogus"] = []any{}
	_, err = f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: bad})
	wantCode(t, err, "invalid")
	testdb.Require(t, err.(*apperr.Error).Field == "finance", "field %v", err)

	inLine := expenseLines(food, "350")
	inLine["expenses"].([]any)[0].(map[string]any)["status"] = "confirmed"
	_, err = f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: inLine})
	wantCode(t, err, "invalid")

	_, err = f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026/03/02", Finance: expenseLines(food, "350")})
	wantCode(t, err, "invalid")

	testdb.Require(t, f.eventCount() == 0, "events created on invalid input")
	testdb.Require(t, len(f.tb.Touched) == 0, "touched %v", f.tb.Touched)
}

func TestReplaceAndDiscardDraft(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	res, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: expenseLines(food, "350")})
	testdb.Require(t, err == nil, "create: %v", err)
	id := res.Event.ID

	// 下一則訊息改內容：來源仍為 chat，Ref 為目前訊息。
	next := tools.New(f.pool, f.ev, f.uid, uuid.New())
	rep, err := next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-03", Note: "改", Finance: expenseLines(food, "400")})
	testdb.Require(t, err == nil, "replace: %v", err)
	testdb.Require(t, rep.Event.ID == id && rep.Event.OccurredOn == "2026-03-03" && rep.Event.Status == "draft", "replaced %+v", rep.Event)
	testdb.Require(t, rep.Event.Source == events.Source{Type: "chat", Ref: next.MessageID.String()}, "source %+v", rep.Event.Source)
	testdb.Require(t, linesOf(t, rep.Event).Expenses[0].Amount.String() == "400", "lines %s", rep.Event.Payload["finance"])
	// 同一則回覆中重複修改同一事件，Touched 不重複。
	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-03", Finance: expenseLines(food, "410")})
	testdb.Require(t, err == nil, "replace again: %v", err)
	testdb.Require(t, len(next.Touched) == 1 && next.Touched[0] == id, "touched %v", next.Touched)

	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "amendment", OccurredOn: "2026-03-03", Finance: expenseLines(food, "1")})
	wantCode(t, err, "invalid")
	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: "x", Kind: "general", OccurredOn: "2026-03-03", Finance: expenseLines(food, "1")})
	wantCode(t, err, "invalid")

	// 他人的草稿：not_found。
	other := tools.New(f.pool, f.ev, testdb.NewUser(t, f.pool), uuid.New())
	_, err = other.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: id.String()})
	wantCode(t, err, "not_found")
	_, err = other.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-03", Finance: expenseLines(food, "1")})
	wantCode(t, err, "not_found")

	dis, err := next.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: id.String()})
	testdb.Require(t, err == nil && dis.Event.Status == "discarded", "discard %+v %v", dis, err)
	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-03", Finance: expenseLines(food, "1")})
	wantCode(t, err, "conflict")
	testdb.Require(t, len(next.Touched) == 1, "touched %v", next.Touched)

	// 已確認的事件不能捨棄。
	conf := f.record(f.uid, "2026-03-04", `{"expenses":[{"amount":"80","category_id":"`+food.String()+`"}]}`, true)
	_, err = next.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: conf.ID.String()})
	wantCode(t, err, "conflict")
}

// 已確認支出 350 → 提案草稿含 current.amount "350"；原支出不變。
func TestProposeAmendment_CreatesDraftWithCurrent(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	orig := f.record(f.uid, "2026-03-02", `{"expenses":[{"amount":"350","category_id":"`+food.String()+`"}]}`, true)
	line := *linesOf(t, orig).Expenses[0].ID

	res, err := f.tb.ProposeAmendment(f.ctx, tools.ProposeAmendmentArgs{OccurredOn: "2026-03-10", Note: "金額打錯",
		Amendments: []tools.AmendmentArg{{Target: "expense_line", TargetID: line.String(), Action: "update", Set: map[string]any{"amount": "380"}}}})
	testdb.Require(t, err == nil, "propose: %v", err)
	ev := res.Event
	testdb.Require(t, ev.Kind == "amendment" && ev.Status == "draft" && ev.Source.Type == "chat" && ev.Source.Ref == f.tb.MessageID.String(), "event %+v", ev)
	l := linesOf(t, ev)
	testdb.Require(t, len(l.Amendments) == 1 && l.Amendments[0].TargetID == line && l.Amendments[0].Current["amount"] == "350", "amendments %s", ev.Payload["finance"])
	testdb.Require(t, len(f.tb.Touched) == 1 && f.tb.Touched[0] == ev.ID, "touched %v", f.tb.Touched)

	got, err := f.ev.Get(f.ctx, f.uid, orig.ID)
	testdb.Require(t, err == nil && linesOf(t, got).Expenses[0].Amount.String() == "350", "original changed: %s %v", got.Payload["finance"], err)

	// 格式錯誤：target_id、未知欄位、白名單外的欄位。
	_, err = f.tb.ProposeAmendment(f.ctx, tools.ProposeAmendmentArgs{OccurredOn: "2026-03-10",
		Amendments: []tools.AmendmentArg{{Target: "expense_line", TargetID: "x", Action: "void"}}})
	wantCode(t, err, "invalid")
	_, err = f.tb.ProposeAmendment(f.ctx, tools.ProposeAmendmentArgs{OccurredOn: "2026-03-10",
		Amendments: []tools.AmendmentArg{{Target: "expense_line", TargetID: line.String(), Action: "update", Set: map[string]any{"event_id": uuid.NewString()}}}})
	wantCode(t, err, "invalid")
	_, err = f.tb.ProposeAmendment(f.ctx, tools.ProposeAmendmentArgs{OccurredOn: "2026-03-10"})
	wantCode(t, err, "invalid")
	testdb.Require(t, len(f.tb.Touched) == 1, "touched %v", f.tb.Touched)
}

// 回傳正規化定義；不儲存。
func TestProposeMetricDefinition_DoesNotSave(t *testing.T) {
	f := setup(t)
	before, err := f.tb.Metrics.List(f.ctx, f.uid)
	testdb.Require(t, err == nil && len(before) > 0, "list: %v", err)

	def := map[string]any{"kind": "ratio", "name": "  我的儲蓄率 ",
		"numerator":   []any{map[string]any{"sign": 1, "source": "income"}},
		"denominator": []any{map[string]any{"sign": 1, "source": "income"}}}
	res, err := f.tb.ProposeMetricDefinition(f.ctx, tools.ProposeMetricArgs{Definition: def})
	testdb.Require(t, err == nil, "propose new: %v", err)
	testdb.Require(t, res.Definition.Name == "我的儲蓄率" && res.Definition.ID == uuid.Nil && res.Current == nil, "result %+v", res)
	testdb.Require(t, res.Definition.Numerator[0].Filter.CategoryIDs != nil, "not normalized %+v", res.Definition)

	// 修改既有定義：回傳新內容與目前定義，資料庫不變。
	cur := before[0]
	upd := map[string]any{"name": "改名", "numerator": []any{map[string]any{"sign": 1, "source": "income"}},
		"denominator": []any{map[string]any{"sign": 1, "source": "income"}}}
	res, err = f.tb.ProposeMetricDefinition(f.ctx, tools.ProposeMetricArgs{ID: cur.ID.String(), Definition: upd})
	testdb.Require(t, err == nil, "propose update: %v", err)
	testdb.Require(t, res.Definition.ID == cur.ID && res.Definition.Name == "改名" && res.Current != nil && res.Current.Name == cur.Name, "result %+v", res)
	got, err := f.tb.Metrics.Get(f.ctx, f.uid, cur.ID)
	testdb.Require(t, err == nil && got.Name == cur.Name, "saved: %+v %v", got, err)

	after, err := f.tb.Metrics.List(f.ctx, f.uid)
	testdb.Require(t, err == nil && len(after) == len(before), "list %d → %d (%v)", len(before), len(after), err)

	// 格式錯誤、未知欄位、他人的分類、他人的定義。
	_, err = f.tb.ProposeMetricDefinition(f.ctx, tools.ProposeMetricArgs{Definition: map[string]any{"kind": "ratio", "name": "x"}})
	wantCode(t, err, "invalid")
	_, err = f.tb.ProposeMetricDefinition(f.ctx, tools.ProposeMetricArgs{Definition: map[string]any{"kind": "ratio", "name": "x", "save": true}})
	wantCode(t, err, "invalid")
	theirs := f.category(testdb.NewUser(t, f.pool), categories.KindIncome, "薪資")
	foreign := map[string]any{"kind": "ratio", "name": "x",
		"numerator":   []any{map[string]any{"sign": 1, "source": "income", "filter": map[string]any{"category_ids": []any{theirs.String()}}}},
		"denominator": []any{map[string]any{"sign": 1, "source": "income"}}}
	_, err = f.tb.ProposeMetricDefinition(f.ctx, tools.ProposeMetricArgs{Definition: foreign})
	wantCode(t, err, "invalid")
	otherDefs, err := (&metrics.Service{Pool: f.pool}).List(f.ctx, testdb.NewUser(t, f.pool))
	testdb.Require(t, err == nil, "other list: %v", err)
	_, err = f.tb.ProposeMetricDefinition(f.ctx, tools.ProposeMetricArgs{ID: otherDefs[0].ID.String(), Definition: upd})
	wantCode(t, err, "not_found")
}

// 沒有任何工具能確認事件；夾帶 status: confirmed 時資料仍只有草稿。
func TestTools_NoWayToConfirm(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	for _, tl := range ts {
		testdb.Require(t, !strings.Contains(strings.ToLower(tl.Name()), "confirm"), "tool %s", tl.Name())
	}
	tbType := reflect.TypeOf(f.tb)
	for i := 0; i < tbType.NumMethod(); i++ {
		testdb.Require(t, !strings.Contains(tbType.Method(i).Name, "Confirm"), "Toolbox method %s", tbType.Method(i).Name)
	}

	var create any
	for _, tl := range ts {
		if tl.Name() == "create_draft" {
			create = tl
		}
	}
	testdb.Require(t, create != nil, "no create_draft")
	decl := create.(declarer).Declaration()
	var schema struct {
		Properties map[string]struct {
			Type any `json:"type"`
		} `json:"properties"`
	}
	params := jsonOf(t, decl.ParametersJsonSchema)
	testdb.Require(t, json.Unmarshal([]byte(params), &schema) == nil && schema.Properties["finance"].Type == "object", "finance schema %s", params)
	testdb.Require(t, jsonOf(t, decl.ResponseJsonSchema) == `{"type":"object"}`, "output schema %s", jsonOf(t, decl.ResponseJsonSchema))

	run := create.(runner)
	// finance 內夾帶 status → invalid，錯誤訊息帶欄位名稱。
	_, err = run.Run(fakeCtx{}, map[string]any{"kind": "general", "occurred_on": "2026-03-02",
		"finance": map[string]any{"status": "confirmed", "expenses": []any{map[string]any{"amount": "350", "category_id": food.String()}}}})
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "finance"), "message lacks field: %v", err)
	// 事件層級的 status 不在參數 schema 內，ADK 直接拒絕。
	_, err = run.Run(fakeCtx{}, map[string]any{"kind": "general", "occurred_on": "2026-03-02", "status": "confirmed",
		"finance": expenseLines(food, "350")})
	testdb.Require(t, err != nil, "extra status accepted")
	testdb.Require(t, f.eventCount() == 0, "events created")

	res, err := run.Run(fakeCtx{}, map[string]any{"kind": "general", "occurred_on": "2026-03-02", "finance": expenseLines(food, "350")})
	testdb.Require(t, err == nil && res["event"] != nil, "run create %v %v", res, err)
	evs, err := f.ev.List(f.ctx, f.uid, events.ListFilter{})
	testdb.Require(t, err == nil && len(evs) == 1 && evs[0].Status == "draft" && evs[0].ConfirmedAt == nil, "events %+v %v", evs, err)
	confirmed, err := f.ev.List(f.ctx, f.uid, events.ListFilter{Status: "confirmed"})
	testdb.Require(t, err == nil && len(confirmed) == 0, "confirmed %+v", confirmed)
}
