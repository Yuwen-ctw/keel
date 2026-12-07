package tools_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/agent/refs"
	"keel/internal/agent/tools"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

var anyUUID = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// code 以 f.tb 的代號登錄把 id 換成代號並記為已輸出，等同某個工具輸出過這筆記錄。
func (f *fixture) code(id uuid.UUID) string {
	f.t.Helper()
	var out any
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) (err error) {
		out, err = f.tb.Refs.Encode(f.ctx, tx, id.String())
		return err
	})
	testdb.Require(f.t, err == nil, "encode %s: %v", id, err)
	s, ok := out.(string)
	testdb.Require(f.t, ok && !anyUUID.MatchString(s), "code of %s: %v", id, out)
	return s
}

// shownCode 直接在本對話登錄一個指向 target 的已輸出代號（target 可以不存在）。
func (f *fixture) shownCode(code, kind string, target uuid.UUID) string {
	f.t.Helper()
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `INSERT INTO chat.ref_codes (conversation_id, user_id, code, kind, target, shown) VALUES ($1, $2, $3, $4, $5, true)`,
			f.conv, f.uid, code, kind, target)
		return err
	})
	testdb.Require(f.t, err == nil, "insert ref code: %v", err)
	return code
}

func wantInvalidAt(t *testing.T, err error, field, msg string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "invalid" && ae.Field == field && strings.Contains(ae.Message, msg),
		"want invalid %s %q, got %#v", field, msg, err)
}

// 只有定義標為 ID 的欄位才解析：長得像代號的商家、備註原樣保留。
func TestResolveArgsOnlyIDFields(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	c := f.code(food)
	args := tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Note: "e7", Finance: map[string]any{
		"expenses": []any{map[string]any{"amount": "350", "merchant": "c12", "note": "x40", "category_id": c}},
	}}
	testdb.Require(t, f.tb.ResolveArgs(f.ctx, &args) == nil, "resolve")
	line := args.Finance["expenses"].([]any)[0].(map[string]any)
	testdb.Require(t, line["category_id"] == food.String(), "category_id %v", line["category_id"])
	testdb.Require(t, line["merchant"] == "c12" && line["note"] == "x40" && args.Note == "e7", "非 ID 欄位被改動：%v %q", line, args.Note)
}

// 同份內容代稱（ref:）不是記錄 ID，原樣保留。
func TestResolveArgsKeepsLocalRefs(t *testing.T) {
	f := setup(t)
	args := tools.ProposeSettingsArgs{Ops: []map[string]any{
		{"op": "category_create", "kind": "expense", "name": "飲料", "ref": "new"},
		{"op": "category_create", "kind": "expense", "name": "手搖", "parent_id": "ref:new"},
	}}
	testdb.Require(t, f.tb.ResolveArgs(f.ctx, &args) == nil, "resolve")
	testdb.Require(t, args.Ops[1]["parent_id"] == "ref:new", "parent_id %v", args.Ops[1]["parent_id"])
}

// 錯誤指到欄位路徑：UUID、不存在的代號、種類不符、尚未查看。
func TestResolveArgsErrorsCarryFieldPath(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	c := f.code(food)
	lines := func(id string) map[string]any {
		return map[string]any{"expenses": []any{
			map[string]any{"amount": "1", "category_id": c},
			map[string]any{"amount": "2", "category_id": id},
		}}
	}
	args := tools.DraftArgs{Finance: lines(food.String())}
	wantInvalidAt(t, f.tb.ResolveArgs(f.ctx, &args), "finance.expenses[1].category_id", "請使用代號")
	args = tools.DraftArgs{Finance: lines("c999")}
	wantInvalidAt(t, f.tb.ResolveArgs(f.ctx, &args), "finance.expenses[1].category_id", "代號不存在")
	args = tools.DraftArgs{Finance: lines("a1")}
	wantInvalidAt(t, f.tb.ResolveArgs(f.ctx, &args), "finance.expenses[1].category_id", "代號種類不符")

	hidden := f.category(f.uid, categories.KindExpense, "沒看過")
	var no int
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(f.ctx, `SELECT ref_no FROM finance.categories WHERE id = $1`, hidden).Scan(&no)
	})
	testdb.Require(t, err == nil, "ref_no: %v", err)
	args = tools.DraftArgs{Finance: lines(fmt.Sprintf("c%d", no))}
	wantInvalidAt(t, f.tb.ResolveArgs(f.ctx, &args), "finance.expenses[1].category_id", "這些代號尚未查看")

	// 頂層字串與字串清單欄位。
	wantInvalidAt(t, f.tb.ResolveArgs(f.ctx, &tools.GetEventArgs{ID: uuid.NewString()}), "id", "請使用代號")
	wantInvalidAt(t, f.tb.ResolveArgs(f.ctx, &tools.PivotArgs{CategoryIDs: []string{c, "e1"}}), "category_ids[1]", "代號")
	// 巢狀結構欄位與依目標選定義的 set。
	am := tools.ProposeAmendmentArgs{Amendments: []tools.AmendmentArg{
		{Target: "expense_line", TargetID: f.shownCode("x1", "x", uuid.New()), Action: "update", Set: map[string]any{"category_id": food.String()}},
	}}
	wantInvalidAt(t, f.tb.ResolveArgs(f.ctx, &am), "amendments[0].set.category_id", "請使用代號")
}

// 各種參數形狀都換回 UUID：字串、字串清單、結構清單、依 op 選定義的 ops、飲食紀錄的巢狀明細、新食物的食材。
func TestResolveArgsShapes(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	c := f.code(food)
	ev, fd, line, att := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	e := f.shownCode("e1", "e", ev)
	fc := f.shownCode("f1", "f", fd)
	x := f.shownCode("x1", "x", line)
	p := f.shownCode("p1", "p", att)

	g := tools.GetEventArgs{ID: " " + e + " "}
	testdb.Require(t, f.tb.ResolveArgs(f.ctx, &g) == nil && g.ID == ev.String(), "get_event %v", g.ID)

	pv := tools.PivotArgs{CategoryIDs: []string{c}, TagIDs: []string{c}, BudgetIDs: []string{c}}
	testdb.Require(t, f.tb.ResolveArgs(f.ctx, &pv) == nil && pv.CategoryIDs[0] == food.String() && pv.TagIDs[0] == food.String() && pv.BudgetIDs[0] == food.String(), "pivot %+v", pv)

	ops := tools.ProposeSettingsArgs{Ops: []map[string]any{
		{"op": "category_rename", "id": c, "name": "餐飲"},
		{"op": "food_update", "id": fc, "food": map[string]any{"kind": "recipe", "ingredients": []any{map[string]any{"food_id": fc}, map[string]any{"food_id": "ref:x"}}}},
		{"op": "unknown_op", "id": "whatever"},
	}}
	testdb.Require(t, f.tb.ResolveArgs(f.ctx, &ops) == nil, "ops")
	ing := ops.Ops[1]["food"].(map[string]any)["ingredients"].([]any)
	testdb.Require(t, ops.Ops[0]["id"] == food.String() && ops.Ops[1]["id"] == fd.String() &&
		ing[0].(map[string]any)["food_id"] == fd.String() && ing[1].(map[string]any)["food_id"] == "ref:x" && ops.Ops[2]["id"] == "whatever", "ops %v", ops.Ops)

	meal := tools.MealDraftArgs{
		Entries:  []map[string]any{{"food_id": fc, "components": []any{map[string]any{"id": x, "food_id": fc}}}, {"food_ref": "ref:n"}},
		NewFoods: []map[string]any{{"ref": "n", "food": map[string]any{"kind": "food", "name": "f1"}}},
	}
	testdb.Require(t, f.tb.ResolveArgs(f.ctx, &meal) == nil, "meal")
	comp := meal.Entries[0]["components"].([]any)[0].(map[string]any)
	nf := meal.NewFoods[0]["food"].(map[string]any)
	testdb.Require(t, meal.Entries[0]["food_id"] == fd.String() && comp["id"] == line.String() && comp["food_id"] == fd.String() &&
		meal.Entries[1]["food_ref"] == "ref:n" && nf["name"] == "f1", "meal %v %v", meal.Entries, meal.NewFoods)

	rep := tools.ReplaceDraftArgs{ID: e, Finance: map[string]any{"incomes": []any{map[string]any{"id": x, "category_id": c}}}}
	testdb.Require(t, f.tb.ResolveArgs(f.ctx, &rep) == nil, "replace")
	inc := rep.Finance["incomes"].([]any)[0].(map[string]any)
	testdb.Require(t, rep.ID == ev.String() && inc["id"] == line.String() && inc["category_id"] == food.String(), "replace %+v", rep)
	wantInvalidAt(t, f.tb.ResolveArgs(f.ctx, &tools.ReplaceDraftArgs{Entries: []map[string]any{{"id": e}}}), "entries[0].id", "代號種類不符")

	am := tools.ProposeAmendmentArgs{Amendments: []tools.AmendmentArg{
		{Target: "expense_line", TargetID: x, Set: map[string]any{"category_id": c, "tag_ids": []any{c}, "merchant": "c3"}},
		{Target: "meal_entry", TargetID: x, Set: map[string]any{"components": []any{map[string]any{"food_id": fc}}}},
	}}
	testdb.Require(t, f.tb.ResolveArgs(f.ctx, &am) == nil, "amend")
	s0, s1 := am.Amendments[0].Set, am.Amendments[1].Set
	testdb.Require(t, am.Amendments[0].TargetID == line.String() && s0["category_id"] == food.String() && s0["tag_ids"].([]any)[0] == food.String() && s0["merchant"] == "c3" &&
		s1["components"].([]any)[0].(map[string]any)["food_id"] == fd.String(), "amend %+v", am)

	ni := tools.NoteImagesArgs{Notes: []tools.ImageNote{{AttachmentID: p, Description: "p1"}}}
	vi := tools.ViewImagesArgs{AttachmentIDs: []string{p}}
	testdb.Require(t, f.tb.ResolveArgs(f.ctx, &ni) == nil && ni.Notes[0].AttachmentID == att.String() && ni.Notes[0].Description == "p1", "note_images %+v", ni)
	testdb.Require(t, f.tb.ResolveArgs(f.ctx, &vi) == nil && vi.AttachmentIDs[0] == att.String(), "view_images %+v", vi)
	d := tools.DiscardDraftArgs{ID: e}
	testdb.Require(t, f.tb.ResolveArgs(f.ctx, &d) == nil && d.ID == ev.String(), "discard %+v", d)
}

// 經由 ADK 執行的工具輸出不含 UUID；同一筆記錄沿用同一個代號，輸出的代號可以再當參數用。
func TestToolOutputHasNoUUID(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	rec := f.record(f.uid, "2026-03-02", fmt.Sprintf(`{"expenses":[{"amount":"350","merchant":"全聯","category_id":"%s","tag_ids":[]}]}`, food), true)

	res, err := f.tool("search_records").Run(fakeCtx{}, map[string]any{"from": "2026-03-01", "to": "2026-03-31"})
	testdb.Require(t, err == nil, "search_records: %v", err)
	out := jsonOf(t, res)
	testdb.Require(t, !anyUUID.MatchString(out), "輸出含 UUID：%s", out)
	testdb.Require(t, strings.Contains(out, `"e1"`) && strings.Contains(out, `"x1"`), "輸出應有代號：%s", out)

	got, err := f.tool("get_event").Run(fakeCtx{}, map[string]any{"id": "e1"})
	testdb.Require(t, err == nil, "get_event e1: %v", err)
	ev := jsonOf(t, got)
	testdb.Require(t, !anyUUID.MatchString(ev) && strings.Contains(ev, `"id":"e1"`) && strings.Contains(ev, `"id":"x1"`), "get_event 輸出：%s", ev)
	_ = rec
}

// 查詢紀錄（tool_context）存的是模型送出的代號參數與代號化的結果。
func TestToolContextStoresCodes(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	f.record(f.uid, "2026-03-02", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s","tag_ids":[]}]}`, food), true)
	c := f.code(food)

	_, err := f.tool("search_records").Run(fakeCtx{}, map[string]any{"from": "2026-03-01", "to": "2026-03-31"})
	testdb.Require(t, err == nil, "search_records: %v", err)
	_, err = f.tool("get_event").Run(fakeCtx{}, map[string]any{"id": "e1"})
	testdb.Require(t, err == nil, "get_event: %v", err)
	_, err = f.tool("pivot").Run(fakeCtx{}, map[string]any{"from": "2026-03-01", "to": "2026-03-31", "category_ids": []any{c}})
	testdb.Require(t, err == nil, "pivot: %v", err)

	ctx := f.tb.ToolContext()
	testdb.Require(t, strings.Count(ctx, "\n→ ") == 3, "應記錄 3 筆：%q", ctx)
	testdb.Require(t, !anyUUID.MatchString(ctx), "tool_context 含 UUID：%s", ctx)
	testdb.Require(t, strings.Contains(ctx, `get_event {"id":"e1"}`) && strings.Contains(ctx, `"category_ids":["`+c+`"]`), "參數應是模型送出的代號：%s", ctx)
	var parsed map[string]any
	first := strings.SplitN(strings.SplitN(ctx, "\n→ ", 2)[1], "\n\n", 2)[0]
	testdb.Require(t, json.Unmarshal([]byte(first), &parsed) == nil, "結果應是 JSON：%s", first)
}

// 工具收到 UUID 時回 invalid，錯誤訊息帶欄位；沒有設定代號登錄時 ADKTools 失敗。
func TestADKToolsRejectUUIDAndRequireRefs(t *testing.T) {
	f := setup(t)
	_, err := f.tool("get_event").Run(fakeCtx{}, map[string]any{"id": uuid.NewString()})
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "欄位 id：請使用代號"), "error %v", err)

	f.tb.Refs = nil
	_, err = f.tb.ADKTools()
	testdb.Require(t, err != nil, "沒有代號登錄應失敗")
}

// 寫入工具已成功、只有輸出換成代號時失敗：回固定訊息要模型不要重試，草稿仍在；查詢工具照常回錯誤。
func TestWriteToolEncodeFailureSaysDone(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	f.record(f.uid, "2026-03-02", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s","tag_ids":[]}]}`, food), true)
	f.tb.Refs = refs.New(uuid.New(), f.uid) // 不存在的對話：Encode 鎖不到對話列而失敗

	_, err := f.tool("create_meal_draft").Run(fakeCtx{}, map[string]any{"entries": []any{mealEntry("2026-11-26T12:30:00+08:00", "牛肉麵", "650")}})
	testdb.Require(t, err != nil && strings.Contains(err.Error(), "這個操作已完成") && strings.Contains(err.Error(), "請勿重試"), "write: %v", err)
	testdb.Require(t, len(f.tb.Shown) == 1, "草稿應已建立：%v", f.tb.Shown)

	_, err = f.tool("search_records").Run(fakeCtx{}, map[string]any{"from": "2026-03-01", "to": "2026-03-31"})
	testdb.Require(t, err != nil && !strings.Contains(err.Error(), "請勿重試"), "query: %v", err)
	testdb.Require(t, f.tb.ToolContext() == "", "失敗的查詢不記錄")
}

// 會寫入的工具都列在 writeTools，其餘是查詢或清單工具。
func TestEveryToolClassified(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	for _, tl := range ts {
		n := tl.Name()
		testdb.Require(t, tools.IsWriteTool(n) || tools.IsQueryTool(n) || strings.HasPrefix(n, "list_"), "工具 %s 沒有分類", n)
		testdb.Require(t, !(tools.IsWriteTool(n) && tools.IsQueryTool(n)), "工具 %s 同時是寫入與查詢", n)
	}
}
