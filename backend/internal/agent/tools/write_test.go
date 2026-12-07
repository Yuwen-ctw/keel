package tools_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/genai"

	"keel/internal/agent/tools"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/finance"
	"keel/internal/finance/accounts"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/limits"
	"keel/internal/platform/testdb"
	"keel/internal/settingsdraft"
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

// codeLines 與 expenseLines 相同，但分類填代號：經 ADK 工具（模型）送出的參數用代號。
func (f *fixture) codeLines(food uuid.UUID, amount string) map[string]any {
	return map[string]any{"expenses": []any{map[string]any{"amount": amount, "merchant": "全聯", "category_id": f.code(food)}}}
}

func (f *fixture) eventCount() int {
	f.t.Helper()
	evs, err := f.ev.List(f.ctx, f.uid, events.ListFilter{})
	testdb.Require(f.t, err == nil, "list events: %v", err)
	return len(evs)
}

// 草稿來源為 chat 與觸發的訊息 ID；Shown 與 Affected 記錄該事件。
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
	testdb.Require(t, len(f.tb.Shown) == 1 && f.tb.Shown[0] == ev.ID, "shown %v", f.tb.Shown)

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
	testdb.Require(t, err.(*apperr.Error).Field == "finance.bogus", "field %v", err)

	inLine := expenseLines(food, "350")
	inLine["expenses"].([]any)[0].(map[string]any)["status"] = "confirmed"
	_, err = f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: inLine})
	wantCode(t, err, "invalid")

	_, err = f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026/03/02", Finance: expenseLines(food, "350")})
	wantCode(t, err, "invalid")

	testdb.Require(t, f.eventCount() == 0, "events created on invalid input")
	testdb.Require(t, len(f.tb.Shown) == 0, "shown %v", f.tb.Shown)
}

func TestReplaceAndDiscardDraft(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	res, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: expenseLines(food, "350")})
	testdb.Require(t, err == nil, "create: %v", err)
	id := res.Event.ID

	// 同對話的下一則訊息改內容：來源仍為 chat，Ref 為目前訊息。
	next := f.toolbox(f.uid, f.conv)
	rep, err := next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-03", Note: "改", Finance: expenseLines(food, "400")})
	testdb.Require(t, err == nil, "replace: %v", err)
	testdb.Require(t, rep.Event.ID == id && rep.Event.OccurredOn == "2026-03-03" && rep.Event.Status == "draft", "replaced %+v", rep.Event)
	testdb.Require(t, rep.Event.Source == events.Source{Type: "chat", Ref: next.MessageID.String()}, "source %+v", rep.Event.Source)
	testdb.Require(t, linesOf(t, rep.Event).Expenses[0].Amount.String() == "400", "lines %s", rep.Event.Payload["finance"])
	// 同一則回覆中重複修改同一事件，Shown 與 Affected 不重複。
	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-03", Finance: expenseLines(food, "410")})
	testdb.Require(t, err == nil, "replace again: %v", err)
	testdb.Require(t, len(next.Shown) == 1 && next.Shown[0] == id, "shown %v", next.Shown)

	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "amendment", OccurredOn: "2026-03-03", Finance: expenseLines(food, "1")})
	wantCode(t, err, "invalid")
	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: "x", Kind: "general", OccurredOn: "2026-03-03", Finance: expenseLines(food, "1")})
	wantCode(t, err, "invalid")

	// 他人的草稿：not_found。
	stranger := testdb.NewUser(t, f.pool)
	other := f.toolbox(stranger, f.newConversation(stranger))
	_, err = other.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: id.String()})
	wantCode(t, err, "not_found")
	_, err = other.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-03", Finance: expenseLines(food, "1")})
	wantCode(t, err, "not_found")

	dis, err := next.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: id.String()})
	testdb.Require(t, err == nil && dis.Event.Status == "discarded", "discard %+v %v", dis, err)
	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-03", Finance: expenseLines(food, "1")})
	wantCode(t, err, "conflict")
	testdb.Require(t, len(next.Shown) == 0 && len(next.Affected) == 1 && next.Affected[0] == id, "shown %v affected %v", next.Shown, next.Affected)

	// 本對話 AI 建立、但已確認的事件不能捨棄。
	made, err := next.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-04", Finance: expenseLines(food, "80")})
	testdb.Require(t, err == nil, "create: %v", err)
	_, err = f.ev.Confirm(f.ctx, f.uid, made.Event.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	_, err = next.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: made.Event.ID.String()})
	wantCode(t, err, "conflict")
}

// 草稿意圖綁定：只能捨棄或替換本對話中 AI 建立的草稿。
// 手動建立、週期性排程產生、其他對話建立的草稿一律 invalid，且內容與狀態不變。
func TestDraftMutation_OnlyDraftsFromThisConversation(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")

	manual := f.record(f.uid, "2026-03-01", `{"expenses":[{"amount":"80","category_id":"`+food.String()+`"}]}`, false)
	var recurring events.Event
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) (err error) {
		recurring, err = f.ev.CreateDraftTx(f.ctx, tx, f.uid, events.CreateInput{Kind: "salary", OccurredOn: "2026-03-01",
			Source:  events.Source{Type: "recurring", Ref: uuid.NewString() + ":2026-03-01"},
			Payload: map[string]json.RawMessage{"finance": json.RawMessage(`{"expenses":[{"amount":"100","category_id":"` + food.String() + `"}]}`)}})
		return err
	})
	testdb.Require(t, err == nil, "create recurring: %v", err)
	elsewhere, err := f.toolbox(f.uid, f.newConversation(f.uid)).CreateDraft(f.ctx,
		tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-01", Finance: expenseLines(food, "90")})
	testdb.Require(t, err == nil, "create elsewhere: %v", err)
	// 來源為 chat、但 ref 不是任何訊息 ID 的草稿（例如以 API 指定來源）。
	forged, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{Kind: "general", OccurredOn: "2026-03-01",
		Source:  events.Source{Type: "chat", Ref: uuid.NewString()},
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(`{"expenses":[{"amount":"70","category_id":"` + food.String() + `"}]}`)}})
	testdb.Require(t, err == nil, "create forged: %v", err)

	for name, ev := range map[string]events.Event{"manual": manual, "recurring": recurring, "other_conversation": elsewhere.Event, "forged_ref": forged} {
		_, err := f.tb.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: ev.ID.String()})
		wantCode(t, err, "invalid")
		testdb.Require(t, strings.Contains(err.Error(), "介面"), "%s: message should tell user to use the UI: %v", name, err)
		_, err = f.tb.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: ev.ID.String(), Kind: "general", OccurredOn: "2026-03-05", Finance: expenseLines(food, "9999")})
		wantCode(t, err, "invalid")
		got, err := f.ev.Get(f.ctx, f.uid, ev.ID)
		testdb.Require(t, err == nil && got.Status == "draft" && got.OccurredOn == "2026-03-01" && got.Source == ev.Source,
			"%s changed: %+v %v", name, got, err)
	}
	testdb.Require(t, len(f.tb.Shown) == 0, "shown %v", f.tb.Shown)

	// 未設定對話（ConversationID 為零值）時一律拒絕。
	mine, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: expenseLines(food, "50")})
	testdb.Require(t, err == nil, "create: %v", err)
	noConv := tools.New(f.pool, f.ev, f.uid, f.tb.MessageID)
	_, err = noConv.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: mine.Event.ID.String()})
	wantCode(t, err, "invalid")
}

// 本對話建立的草稿被替換後（來源改為新的訊息）仍可在同對話繼續替換與捨棄，其他對話則不行。
func TestDraftMutation_ReplacedDraftStaysInConversation(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	res, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: expenseLines(food, "350")})
	testdb.Require(t, err == nil, "create: %v", err)
	id := res.Event.ID

	second := f.toolbox(f.uid, f.conv)
	rep, err := second.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-02", Finance: expenseLines(food, "360")})
	testdb.Require(t, err == nil && rep.Event.Source == events.Source{Type: "chat", Ref: second.MessageID.String()}, "replace: %+v %v", rep.Event.Source, err)

	third := f.toolbox(f.uid, f.conv)
	_, err = third.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-02", Finance: expenseLines(food, "370")})
	testdb.Require(t, err == nil, "replace again: %v", err)

	outsider := f.toolbox(f.uid, f.newConversation(f.uid))
	_, err = outsider.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: id.String()})
	wantCode(t, err, "invalid")

	dis, err := f.toolbox(f.uid, f.conv).DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: id.String()})
	testdb.Require(t, err == nil && dis.Event.Status == "discarded", "discard: %+v %v", dis.Event, err)
}

// 對話刪除後，它留下的草稿不再屬於任何對話：其他對話不能替換或捨棄，草稿本身不變。
func TestReplaceDraft_DeletedConversation(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	convA := f.newConversation(f.uid)
	res, err := f.toolbox(f.uid, convA).CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: expenseLines(food, "350")})
	testdb.Require(t, err == nil, "create: %v", err)
	id := res.Event.ID

	testdb.Require(t, (&chat.Service{Pool: f.pool}).DeleteConversation(f.ctx, f.uid, convA) == nil, "delete conversation")

	other := f.toolbox(f.uid, f.newConversation(f.uid))
	_, err = other.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-02", Finance: expenseLines(food, "9999")})
	wantCode(t, err, "invalid")
	_, err = other.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: id.String()})
	wantCode(t, err, "invalid")
	got, err := f.ev.Get(f.ctx, f.uid, id)
	testdb.Require(t, err == nil && got.Status == "draft" && linesOf(t, got).Expenses[0].Amount.String() == "350", "draft changed: %+v %v", got, err)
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
	testdb.Require(t, len(f.tb.Shown) == 1 && f.tb.Shown[0] == ev.ID, "shown %v", f.tb.Shown)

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
	testdb.Require(t, len(f.tb.Shown) == 1, "shown %v", f.tb.Shown)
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
		"finance": map[string]any{"status": "confirmed", "expenses": []any{map[string]any{"amount": "350", "category_id": f.code(food)}}}})
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "finance"), "message lacks field: %v", err)
	// 事件層級的 status 不在參數 schema 內，ADK 直接拒絕。
	_, err = run.Run(fakeCtx{}, map[string]any{"kind": "general", "occurred_on": "2026-03-02", "status": "confirmed",
		"finance": f.codeLines(food, "350")})
	testdb.Require(t, err != nil, "extra status accepted")
	testdb.Require(t, f.eventCount() == 0, "events created")

	res, err := run.Run(fakeCtx{}, map[string]any{"kind": "general", "occurred_on": "2026-03-02", "finance": f.codeLines(food, "350")})
	testdb.Require(t, err == nil && res["event"] != nil, "run create %v %v", res, err)
	evs, err := f.ev.List(f.ctx, f.uid, events.ListFilter{})
	testdb.Require(t, err == nil && len(evs) == 1 && evs[0].Status == "draft" && evs[0].ConfirmedAt == nil, "events %+v %v", evs, err)
	confirmed, err := f.ev.List(f.ctx, f.uid, events.ListFilter{Status: "confirmed"})
	testdb.Require(t, err == nil && len(confirmed) == 0, "confirmed %+v", confirmed)
}

func (f *fixture) tool(name string) runner {
	f.t.Helper()
	ts, err := f.tb.ADKTools()
	testdb.Require(f.t, err == nil, "ADKTools: %v", err)
	for _, tl := range ts {
		if tl.Name() == name {
			return tl.(runner)
		}
	}
	f.t.Fatalf("no tool %s", name)
	return nil
}

// 金額以 JSON 數字傳入：經 ADK 已是 float64，只接受可精確表示的整數，其他拒絕；字串原樣保留。
func TestDraftAmounts_RejectInexactNumbers(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	create := f.tool("create_draft")
	line := func(amount any) map[string]any {
		return map[string]any{"expenses": []any{map[string]any{"amount": amount, "category_id": f.code(food)}}}
	}

	_, err := create.Run(fakeCtx{}, map[string]any{"kind": "general", "occurred_on": "2026-03-02", "finance": line(350.5)})
	wantCode(t, err, "invalid")
	testdb.Require(t, err.(*apperr.Error).Field == "finance.expenses[0].amount" && strings.Contains(err.Error(), "finance.expenses[0].amount"), "error %v", err)
	_, err = create.Run(fakeCtx{}, map[string]any{"kind": "general", "occurred_on": "2026-03-02", "finance": line(99999999999999.99)})
	wantCode(t, err, "invalid")
	testdb.Require(t, f.eventCount() == 0, "events created")

	res, err := create.Run(fakeCtx{}, map[string]any{"kind": "general", "occurred_on": "2026-03-02", "finance": line(350)})
	testdb.Require(t, err == nil, "integer amount: %v", err)
	ev, err := f.ev.Get(f.ctx, f.uid, f.tb.Shown[0])
	testdb.Require(t, err == nil && linesOf(t, ev).Expenses[0].Amount.String() == "350", "stored %s %v (%v)", ev.Payload["finance"], err, res)

	_, err = create.Run(fakeCtx{}, map[string]any{"kind": "general", "occurred_on": "2026-03-02", "finance": line("99999999999999.99")})
	testdb.Require(t, err == nil, "string amount: %v", err)
	ev, err = f.ev.Get(f.ctx, f.uid, f.tb.Shown[1])
	testdb.Require(t, err == nil && linesOf(t, ev).Expenses[0].Amount.String() == "99999999999999.99", "stored %s %v", ev.Payload["finance"], err)

	// 修改提案的 set 同樣檢查。
	orig := f.record(f.uid, "2026-03-02", `{"expenses":[{"amount":"350","category_id":"`+food.String()+`"}]}`, true)
	target := f.code(*linesOf(t, orig).Expenses[0].ID)
	propose := f.tool("propose_amendment")
	_, err = propose.Run(fakeCtx{}, map[string]any{"occurred_on": "2026-03-10",
		"amendments": []any{map[string]any{"target": "expense_line", "target_id": target, "action": "update", "set": map[string]any{"amount": 380.5}}}})
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "amendments[0].set.amount"), "error %v", err)
	_, err = propose.Run(fakeCtx{}, map[string]any{"occurred_on": "2026-03-10",
		"amendments": []any{map[string]any{"target": "expense_line", "target_id": target, "action": "update", "set": map[string]any{"amount": 380}}}})
	testdb.Require(t, err == nil, "integer set: %v", err)
	am, err := f.ev.Get(f.ctx, f.uid, f.tb.Shown[len(f.tb.Shown)-1])
	testdb.Require(t, err == nil && strings.Contains(string(linesOf(t, am).Amendments[0].Set["amount"]), "380"), "set %s %v", am.Payload["finance"], err)
}

// 本對話建立的修改提案草稿不能替換（請捨棄後重新提案）。
func TestReplaceDraft_RejectsAmendment(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	orig := f.record(f.uid, "2026-03-02", `{"expenses":[{"amount":"350","category_id":"`+food.String()+`"}]}`, true)
	am, err := f.tb.ProposeAmendment(f.ctx, tools.ProposeAmendmentArgs{OccurredOn: "2026-03-10",
		Amendments: []tools.AmendmentArg{{Target: "expense_line", TargetID: linesOf(t, orig).Expenses[0].ID.String(), Action: "void"}}})
	testdb.Require(t, err == nil, "propose: %v", err)
	_, err = f.tb.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: am.Event.ID.String(), Kind: "general", OccurredOn: "2026-03-10", Finance: expenseLines(food, "1")})
	wantCode(t, err, "invalid")
	got, err := f.ev.Get(f.ctx, f.uid, am.Event.ID)
	testdb.Require(t, err == nil && got.Kind == "amendment", "amendment replaced: %+v %v", got, err)
}

// 建立草稿時回傳前後一天內、金額相同的紀錄（含草稿），排除新草稿本身。
func TestCreateDraft_ReportsPossibleDuplicates(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	create := func(day, amount string) tools.DraftResult {
		t.Helper()
		res, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: day, Note: "午餐", Finance: expenseLines(food, amount)})
		testdb.Require(t, err == nil, "create %s %s: %v", day, amount, err)
		return res
	}
	a := create("2026-11-19", "120")
	testdb.Require(t, len(a.PossibleDuplicates) == 0, "first draft dups %+v", a.PossibleDuplicates)

	b := create("2026-11-20", "120")
	testdb.Require(t, len(b.PossibleDuplicates) == 1 && b.PossibleDuplicates[0].EventID == a.Event.ID, "next-day dups %+v", b.PossibleDuplicates)

	c := create("2026-11-25", "120")
	testdb.Require(t, len(c.PossibleDuplicates) == 0, "far date dups %+v", c.PossibleDuplicates)

	d := create("2026-11-19", "200")
	testdb.Require(t, len(d.PossibleDuplicates) == 0, "different amount dups %+v", d.PossibleDuplicates)
}

// 退款（負數）不和原本的購買比中；支出與收入不互相比中。
func TestCreateDraft_DuplicatesMatchTypeAndSign(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	salary := f.category(f.uid, categories.KindIncome, "薪資")
	acct, aerr := (&accounts.Service{Pool: f.pool}).Create(f.ctx, f.uid, accounts.Account{Name: "銀行", Type: accounts.TypeCash, Currency: "TWD"})
	testdb.Require(t, aerr == nil, "account: %v", aerr)
	_, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-11-19", Note: "買東西", Finance: expenseLines(food, "120")})
	testdb.Require(t, err == nil, "purchase: %v", err)

	refund, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-11-20", Note: "退貨", Finance: expenseLines(food, "-120")})
	testdb.Require(t, err == nil && len(refund.PossibleDuplicates) == 0, "refund dups %+v %v", refund.PossibleDuplicates, err)

	income, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-11-19", Note: "收入",
		Finance: map[string]any{"incomes": []any{map[string]any{"amount": "120", "category_id": salary.String(), "account_id": acct.ID.String()}}}})
	testdb.Require(t, err == nil && len(income.PossibleDuplicates) == 0, "income dups %+v %v", income.PossibleDuplicates, err)
}

// 投資交易以代號建立草稿；新代號自動建立標的，讀回標記為新標的。
func TestCreateDraft_TradeBySymbol(t *testing.T) {
	f := setup(t)
	mode := accounts.BasketAccount
	acct, err := (&accounts.Service{Pool: f.pool}).Create(f.ctx, f.uid,
		accounts.Account{Name: "Firstrade", Type: accounts.TypeBrokerage, Currency: "USD", BasketMode: &mode})
	testdb.Require(t, err == nil, "create account: %v", err)
	res, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: map[string]any{
		"trades": []any{map[string]any{"account_id": acct.ID.String(), "symbol": "VT", "asset_class": "equity", "quantity": "10", "price": "120.5"}},
	}})
	testdb.Require(t, err == nil, "create draft: %v", err)
	l := linesOf(t, res.Event)
	testdb.Require(t, len(l.Trades) == 1 && l.Trades[0].Symbol == "VT" && l.Trades[0].NewInstrument, "lines %s", res.Event.Payload["finance"])
}

func catOps(names ...string) []map[string]any {
	out := make([]map[string]any, 0, len(names))
	for _, n := range names {
		out = append(out, map[string]any{"op": "category_create", "kind": "expense", "name": n})
	}
	return out
}

func settingsOpsOf(t *testing.T, ev events.Event) []map[string]any {
	t.Helper()
	var c struct {
		Ops []map[string]any `json:"ops"`
	}
	testdb.Require(t, json.Unmarshal(ev.Payload[settingsdraft.ModuleName], &c) == nil, "decode settings %s", ev.Payload[settingsdraft.ModuleName])
	return c.Ops
}

func TestProposeSettingsChange_CreatesDraft(t *testing.T) {
	f := setup(t)
	ops := catOps("交通", "娛樂")
	res, err := f.tb.ProposeSettingsChange(f.ctx, tools.ProposeSettingsArgs{OccurredOn: "2026-03-02", Note: "新增分類", Ops: ops})
	testdb.Require(t, err == nil, "propose: %v", err)
	ev := res.Event
	testdb.Require(t, ev.Kind == settingsdraft.Kind && ev.Status == "draft" && ev.Source.Ref == f.tb.MessageID.String(), "event %+v", ev)
	testdb.Require(t, reflect.DeepEqual(settingsOpsOf(t, ev), ops), "ops %s", ev.Payload[settingsdraft.ModuleName])
	testdb.Require(t, len(f.tb.Shown) == 1 && f.tb.Shown[0] == ev.ID, "shown %v", f.tb.Shown)

	// occurred_on 省略：用今天（台北）。
	res, err = f.tb.ProposeSettingsChange(f.ctx, tools.ProposeSettingsArgs{Ops: catOps("餐飲")})
	testdb.Require(t, err == nil && res.Event.OccurredOn != "", "default date: %+v %v", res.Event, err)

}

func TestProposeSettingsChange_ErrorHasOpIndex(t *testing.T) {
	f := setup(t)
	ops := catOps("交通", "")
	_, err := f.tb.ProposeSettingsChange(f.ctx, tools.ProposeSettingsArgs{OccurredOn: "2026-03-02", Ops: ops})
	wantCode(t, err, "invalid")
	testdb.Require(t, err.(*apperr.Error).Field == "ops[1].name", "field %v", err)
	testdb.Require(t, f.eventCount() == 0 && len(f.tb.Shown) == 0, "created on invalid")
}

func TestReplaceDraft_SettingsWithOps(t *testing.T) {
	f := setup(t)
	res, err := f.tb.ProposeSettingsChange(f.ctx, tools.ProposeSettingsArgs{OccurredOn: "2026-03-02", Ops: catOps("交通")})
	testdb.Require(t, err == nil, "propose: %v", err)
	next := f.toolbox(f.uid, f.conv)
	ops := catOps("交通", "娛樂")
	rep, err := next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: res.Event.ID.String(), OccurredOn: "2026-03-03", Ops: ops})
	testdb.Require(t, err == nil, "replace: %v", err)
	testdb.Require(t, rep.Event.Kind == settingsdraft.Kind && rep.Event.OccurredOn == "2026-03-03" && reflect.DeepEqual(settingsOpsOf(t, rep.Event), ops), "replaced %+v", rep.Event)
	testdb.Require(t, len(next.Shown) == 1, "shown %v", next.Shown)
}

func TestReplaceDraft_SettingsKindAndDate(t *testing.T) {
	f := setup(t)
	res, err := f.tb.ProposeSettingsChange(f.ctx, tools.ProposeSettingsArgs{OccurredOn: "2026-03-02", Ops: catOps("交通")})
	testdb.Require(t, err == nil, "propose: %v", err)
	next := f.toolbox(f.uid, f.conv)

	// kind 帶 settings_change 可以；省略 occurred_on 沿用原草稿日期。
	rep, err := next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: res.Event.ID.String(), Kind: "settings_change", Ops: catOps("娛樂")})
	testdb.Require(t, err == nil, "replace with kind: %v", err)
	testdb.Require(t, rep.Event.OccurredOn == "2026-03-02", "date kept: %+v", rep.Event)

	// 設定草稿沒給 ops 被拒。
	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: res.Event.ID.String(), OccurredOn: "2026-03-02"})
	wantCode(t, err, "invalid")
}

func TestReplaceDraft_KindSwitchRejected(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	gen, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: expenseLines(food, "350")})
	testdb.Require(t, err == nil, "create: %v", err)
	set, err := f.tb.ProposeSettingsChange(f.ctx, tools.ProposeSettingsArgs{OccurredOn: "2026-03-02", Ops: catOps("交通")})
	testdb.Require(t, err == nil, "propose: %v", err)

	_, err = f.tb.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: gen.Event.ID.String(), Kind: "general", OccurredOn: "2026-03-02", Ops: catOps("x")})
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "種類不能互換，請捨棄後重建"), "msg %v", err)
	_, err = f.tb.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: set.Event.ID.String(), OccurredOn: "2026-03-02", Finance: expenseLines(food, "1")})
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "種類不能互換，請捨棄後重建"), "msg %v", err)
}

func TestDiscardDraft_Settings(t *testing.T) {
	f := setup(t)
	res, err := f.tb.ProposeSettingsChange(f.ctx, tools.ProposeSettingsArgs{OccurredOn: "2026-03-02", Ops: catOps("交通")})
	testdb.Require(t, err == nil, "propose: %v", err)
	other := f.toolbox(f.uid, f.newConversation(f.uid))
	_, err = other.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: res.Event.ID.String()})
	wantCode(t, err, "invalid")
	dis, err := f.toolbox(f.uid, f.conv).DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: res.Event.ID.String()})
	testdb.Require(t, err == nil && dis.Event.Status == "discarded", "discard %+v %v", dis.Event, err)
}

func TestCreateDraft_USDExpense(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	fin := map[string]any{"expenses": []any{map[string]any{"amount": "50", "currency": "USD", "category_id": food.String()}}}
	res, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-11-02", Finance: fin})
	testdb.Require(t, err == nil, "create draft: %v", err)
	l := linesOf(t, res.Event)
	testdb.Require(t, len(l.Expenses) == 1 && l.Expenses[0].Currency == "USD", "lines %s", res.Event.Payload["finance"])
	got, err := f.ev.Get(f.ctx, f.uid, res.Event.ID)
	testdb.Require(t, err == nil && linesOf(t, got).Expenses[0].Currency == "USD", "reread %v", err)
}

func mealArgs() tools.MealDraftArgs {
	return tools.MealDraftArgs{Entries: []map[string]any{mealEntry("2026-11-26T12:30:00+08:00", "牛肉麵", "650")}}
}

// 捨棄上一則訊息建立的草稿：只算影響，不顯示。
func TestToolbox_DiscardOnlyAffects(t *testing.T) {
	f := setup(t)
	res, err := f.tb.CreateMealDraft(f.ctx, mealArgs())
	testdb.Require(t, err == nil, "create: %v", err)
	id := res.Event.ID

	next := f.toolbox(f.uid, f.conv)
	_, err = next.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: id.String()})
	testdb.Require(t, err == nil, "discard: %v", err)
	testdb.Require(t, len(next.Shown) == 0, "shown %v", next.Shown)
	testdb.Require(t, len(next.Affected) == 1 && next.Affected[0] == id, "affected %v", next.Affected)
}

// 同一則回覆捨棄舊草稿再建立新草稿：只顯示新的，影響兩者（依首次出現順序）。
func TestToolbox_DiscardThenCreateShowsOnlyNew(t *testing.T) {
	f := setup(t)
	old, err := f.tb.CreateMealDraft(f.ctx, mealArgs())
	testdb.Require(t, err == nil, "create old: %v", err)

	next := f.toolbox(f.uid, f.conv)
	_, err = next.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: old.Event.ID.String()})
	testdb.Require(t, err == nil, "discard: %v", err)
	created, err := next.CreateMealDraft(f.ctx, mealArgs())
	testdb.Require(t, err == nil, "create new: %v", err)
	testdb.Require(t, reflect.DeepEqual(next.Shown, []uuid.UUID{created.Event.ID}), "shown %v", next.Shown)
	testdb.Require(t, reflect.DeepEqual(next.Affected, []uuid.UUID{old.Event.ID, created.Event.ID}), "affected %v", next.Affected)
}

// 同一則回覆修改後又捨棄：不顯示，但算影響。
func TestToolbox_ReplaceThenDiscardNotShown(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	res, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: expenseLines(food, "350")})
	testdb.Require(t, err == nil, "create: %v", err)
	id := res.Event.ID

	next := f.toolbox(f.uid, f.conv)
	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-03-03", Finance: expenseLines(food, "400")})
	testdb.Require(t, err == nil, "replace: %v", err)
	_, err = next.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: id.String()})
	testdb.Require(t, err == nil, "discard: %v", err)
	testdb.Require(t, !slices.Contains(next.Shown, id), "shown %v", next.Shown)
	testdb.Require(t, slices.Contains(next.Affected, id), "affected %v", next.Affected)
}

// 餐點照片不是交易紀錄，create_draft 的說明要明確禁止沒有金額時建立支出草稿。
func TestTools_DraftGuidanceMealPhoto(t *testing.T) {
	if !strings.Contains(tools.DraftCreateGuidance(), "餐點照片不是交易紀錄") {
		t.Fatalf("draftCreateGuidance lacks meal-photo rule")
	}
}

// finance.balances 接受 delta（扣款快照）：草稿建立成功，payload 保留 delta。
func TestFinancePayload_AcceptsDelta(t *testing.T) {
	f := setup(t)
	acct, err := (&accounts.Service{Pool: f.pool}).Create(f.ctx, f.uid,
		accounts.Account{Name: "中信活存", Type: accounts.TypeCash, Currency: "TWD"})
	testdb.Require(t, err == nil, "create account: %v", err)
	res, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: map[string]any{
		"balances": []any{map[string]any{"account_id": acct.ID.String(), "delta": "-2500"}},
	}})
	testdb.Require(t, err == nil, "create draft: %v", err)
	l := linesOf(t, res.Event)
	testdb.Require(t, len(l.Balances) == 1 && l.Balances[0].Delta != nil && l.Balances[0].Delta.String() == "-2500", "lines %s", res.Event.Payload["finance"])
}

// 餘額快照的說明要同時出現在 create_draft 與 replace_draft；propose_amendment 說明扣款快照的修改方式。
func TestTools_BalanceGuidanceInDescriptions(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	desc := map[string]string{}
	for _, tl := range ts {
		desc[tl.Name()] = tl.Description()
	}
	for _, n := range []string{"create_draft", "replace_draft"} {
		testdb.Require(t, strings.Contains(desc[n], tools.BalanceGuidance()), "%s lacks balanceGuidance", n)
	}
	testdb.Require(t, strings.Contains(desc["propose_amendment"], "balance_snapshot（含扣款快照）只能改 amount 或作廢"), "propose_amendment: %s", desc["propose_amendment"])
	for _, want := range []string{"amount 是扣款後的結果餘額", "get_event 讀出該快照的 prev_amount", "prev_amount 加上更正後的增減額", "原本 → 改為"} {
		testdb.Require(t, strings.Contains(desc["propose_amendment"], want), "propose_amendment lacks %q", want)
	}
}

// 說明文字中的上限數字都來自 limits 常數：propose_amendment、propose_settings_change、search_records。
func TestTools_LimitsInDescriptions(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	desc := map[string]string{}
	schema := map[string]string{}
	for _, tl := range ts {
		desc[tl.Name()] = tl.Description()
		if d, ok := tl.(interface {
			Declaration() *genai.FunctionDeclaration
		}); ok {
			b, _ := json.Marshal(d.Declaration())
			schema[tl.Name()] = string(b)
		}
	}
	want := fmt.Sprintf("單一提案最多 %d 項，超過請分成多份提案", limits.EventLines)
	testdb.Require(t, strings.Contains(desc["propose_amendment"], want), "propose_amendment lacks %q", want)
	want = fmt.Sprintf("最多 %d 項，超過請分成多次提案", limits.SettingsOps)
	testdb.Require(t, strings.Contains(desc["propose_settings_change"], want), "propose_settings_change lacks %q", want)
	want = fmt.Sprintf("上限 %d，超過請縮小日期區間或關鍵字條件", limits.SearchRecords)
	testdb.Require(t, strings.Contains(schema["search_records"], want), "search_records schema lacks %q: %s", want, schema["search_records"])
}

func foodOpsOf(t *testing.T, f *fixture, food map[string]any) ([]map[string]any, error) {
	t.Helper()
	res, err := f.tb.ProposeSettingsChange(f.ctx, tools.ProposeSettingsArgs{OccurredOn: "2026-03-02",
		Ops: []map[string]any{{"op": "food_create", "food": food}}})
	if err != nil {
		return nil, err
	}
	return settingsOpsOf(t, res.Event), nil
}

func baseFood(extra map[string]any) map[string]any {
	m := map[string]any{"kind": "food", "name": "豆漿", "base_amount": "100", "base_unit": "ml", "source": "label",
		"nutrients": map[string]any{"energy": "40"}}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func TestProposeSettingsFoodAINormalize(t *testing.T) {
	f := setup(t)
	f.tb.Now = func() time.Time { return time.Date(2026, 12, 6, 3, 4, 5, 0, time.UTC) }

	ops, err := foodOpsOf(t, f, baseFood(map[string]any{"save": true, "ref": "x"}))
	testdb.Require(t, err == nil, "save/ref: %v", err)
	food := ops[0]["food"].(map[string]any)
	_, hasSave := food["save"]
	_, hasRef := food["ref"]
	testdb.Require(t, !hasSave && !hasRef, "save/ref 應被移除：%v", food)

	ops, err = foodOpsOf(t, f, baseFood(map[string]any{"looked_up_at": ""}))
	testdb.Require(t, err == nil, "label + 空日期: %v", err)
	_, has := ops[0]["food"].(map[string]any)["looked_up_at"]
	testdb.Require(t, !has, "label 不應有查詢日期")

	ops, err = foodOpsOf(t, f, baseFood(map[string]any{"source": "web", "looked_up_at": "2026-12-06"}))
	testdb.Require(t, err == nil, "web 日期: %v", err)
	testdb.Require(t, ops[0]["food"].(map[string]any)["looked_up_at"] == "2026-12-06T00:00:00+08:00", "web 日期 %v", ops[0]["food"])

	ops, err = foodOpsOf(t, f, baseFood(map[string]any{"source": "web"}))
	testdb.Require(t, err == nil, "web 無日期: %v", err)
	testdb.Require(t, ops[0]["food"].(map[string]any)["looked_up_at"] == "2026-12-06T03:04:05Z", "web 無日期 %v", ops[0]["food"])

	_, err = foodOpsOf(t, f, baseFood(map[string]any{"serving_size": 1}))
	wantCode(t, err, "invalid")
	testdb.Require(t, err.(*apperr.Error).Field == "ops[0].food.serving_size", "field %v", err)
}

func TestMealAndSettingsFoodNormalizeSame(t *testing.T) {
	f := setup(t)
	f.tb.Now = func() time.Time { return time.Date(2026, 12, 6, 3, 4, 5, 0, time.UTC) }
	mk := func() map[string]any {
		return baseFood(map[string]any{"source": "web", "looked_up_at": "2026-12-06", "save": true, "ref": "x"})
	}
	ops, err := foodOpsOf(t, f, mk())
	testdb.Require(t, err == nil, "settings: %v", err)
	res, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{
		Entries:  []map[string]any{{"eaten_at": "2026-12-06T08:00:00+08:00", "name": "豆漿", "food_ref": "soy", "quantity": "100", "unit": "ml"}},
		NewFoods: []map[string]any{{"ref": "soy", "save": false, "food": mk()}}})
	testdb.Require(t, err == nil, "meal: %v", err)
	// 兩邊的儲存形式不同（飲食草稿存解碼後的結構、設定變更存原始 JSON），解碼成 FoodInput 後逐欄比對整份。
	var raw struct {
		NewFoods []struct {
			Food diet.FoodInput `json:"food"`
		} `json:"new_foods"`
	}
	testdb.Require(t, json.Unmarshal(res.Event.Payload[diet.ModuleName], &raw) == nil, "decode")
	settingsJSON, err := json.Marshal(ops[0]["food"])
	testdb.Require(t, err == nil, "marshal: %v", err)
	want, err := diet.DecodeFoodInput(settingsJSON, "")
	testdb.Require(t, err == nil, "decode settings food: %v", err)
	got := raw.NewFoods[0].Food
	testdb.Require(t, got.LookedUpAt != nil && want.LookedUpAt != nil, "looked_up_at %v %v", got.LookedUpAt, want.LookedUpAt)
	testdb.Require(t, reflect.DeepEqual(got.LookedUpAt.UTC(), want.LookedUpAt.UTC()), "looked_up_at %v %v", got.LookedUpAt, want.LookedUpAt)
	got.LookedUpAt, want.LookedUpAt = nil, nil
	// 空陣列與 nil 在儲存形式上有差別，比對序列化後的內容（nil 與空陣列都視為空）。
	gm, wm := foodMap(t, got), foodMap(t, want)
	testdb.Require(t, reflect.DeepEqual(gm, wm), "meal %v settings %v", gm, wm)
}

// foodMap 把 FoodInput 轉成 map，並去掉空陣列與 null 的欄位。
func foodMap(t *testing.T, in diet.FoodInput) map[string]any {
	t.Helper()
	raw, err := json.Marshal(in)
	testdb.Require(t, err == nil, "marshal: %v", err)
	var m map[string]any
	testdb.Require(t, json.Unmarshal(raw, &m) == nil, "unmarshal")
	for k, v := range m {
		if a, ok := v.([]any); ok && len(a) == 0 || v == nil {
			delete(m, k)
		}
	}
	return m
}
