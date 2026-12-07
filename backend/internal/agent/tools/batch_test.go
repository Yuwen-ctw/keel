package tools_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/limits"
	"keel/internal/platform/testdb"
)

// expenses 建立 n 筆已入帳支出（每個事件最多 limits.EventLines 筆），發生日 on、分類 cat、商家 merchant。
func (f *fixture) expenses(n int, on string, cat uuid.UUID, merchant string) {
	f.t.Helper()
	for n > 0 {
		k := min(n, limits.EventLines)
		lines := make([]string, k)
		for i := range lines {
			lines[i] = fmt.Sprintf(`{"amount":"%d","merchant":%q,"category_id":"%s","tag_ids":[]}`, 100+i, merchant, cat)
		}
		f.record(f.uid, on, `{"expenses":[`+strings.Join(lines, ",")+`]}`, true)
		n -= k
	}
}

// childCategory 建立 parent 底下的支出子分類。
func (f *fixture) childCategory(parent uuid.UUID, name string) uuid.UUID {
	f.t.Helper()
	c, err := (&categories.Service{Pool: f.pool}).Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindExpense, Name: name, ParentID: &parent})
	testdb.Require(f.t, err == nil, "create child category: %v", err)
	return c.ID
}

// run 以 ADK 包裝層呼叫工具（參數與結果皆為代號），回傳 JSON 樹。
func (f *fixture) run(name string, args map[string]any) (map[string]any, error) {
	f.t.Helper()
	return f.tool(name).Run(fakeCtx{}, args)
}

// findBatch 呼叫 find_batch_candidates 並要求成功。
func (f *fixture) findBatch(args map[string]any) map[string]any {
	f.t.Helper()
	if _, ok := args["target"]; !ok && args["list"] == nil {
		args["target"] = "expense_line"
	}
	res, err := f.run("find_batch_candidates", args)
	testdb.Require(f.t, err == nil, "find_batch_candidates: %v", err)
	return res
}

// rowsOf 回傳結果表格的列（每列為字串）。
func rowsOf(t *testing.T, res map[string]any) [][]string {
	t.Helper()
	raw, _ := res["rows"].([]any)
	out := make([][]string, len(raw))
	for i, r := range raw {
		for _, v := range r.([]any) {
			out[i] = append(out[i], v.(string))
		}
	}
	return out
}

func refsOf(t *testing.T, res map[string]any) []string {
	t.Helper()
	var out []string
	for _, r := range rowsOf(t, res) {
		out = append(out, r[0])
	}
	return out
}

func numOf(v any) string { return fmt.Sprint(v) }

func (f *fixture) listCount() int {
	f.t.Helper()
	var n int
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(f.ctx, `SELECT count(*) FROM chat.ref_lists WHERE conversation_id = $1`, f.conv).Scan(&n)
	})
	testdb.Require(f.t, err == nil, "count lists: %v", err)
	return n
}

func wantInvalidMsg(t *testing.T, err error, msg string) {
	t.Helper()
	ae, ok := err.(*apperr.Error)
	testdb.Require(t, ok && ae.Code == "invalid" && strings.Contains(ae.Message, msg), "want invalid %q, got %v", msg, err)
}

// 0 筆：total=0、不建立清單。
func TestFindBatchZero(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	res := f.findBatch(map[string]any{"category_ids": []any{f.code(food)}})
	testdb.Require(t, numOf(res["total"]) == "0", "total %v", res)
	_, hasList := res["list"]
	testdb.Require(t, !hasList && res["rows"] == nil, "0 筆不應有清單或表格：%v", res)
	testdb.Require(t, f.listCount() == 0, "不應建立清單")
}

// 超過清單上限：invalid 帶出實際筆數，不建立清單。
func TestFindBatchOverLimit(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	f.expenses(limits.ListMembers+1, "2026-03-01", food, "全聯")
	_, err := f.run("find_batch_candidates", map[string]any{"target": "expense_line", "category_ids": []any{f.code(food)}})
	wantInvalidMsg(t, err, limits.Format(limits.ListMembers+1))
	testdb.Require(t, f.listCount() == 0, "不應建立清單")
}

// 分類預設只比對指定的分類本身；include_children 時包含子分類。表格欄位順序固定，分類顯示上層/子分類。
func TestFindBatchExactCategory(t *testing.T) {
	f := setup(t)
	life := f.category(f.uid, categories.KindExpense, "生活")
	eat := f.childCategory(life, "吃")
	tag := f.category(f.uid, categories.KindTag, "外食")
	f.expenses(2, "2026-03-01", life, "家樂福")
	f.record(f.uid, "2026-03-02", fmt.Sprintf(`{"expenses":[{"amount":"89","merchant":"全家","item":"便當","note":"午餐","category_id":"%s","tag_ids":["%s"]}]}`, eat, tag), true)
	f.expenses(2, "2026-03-01", eat, "麥當勞")

	res := f.findBatch(map[string]any{"category_ids": []any{f.code(life)}})
	testdb.Require(t, numOf(res["total"]) == "2", "只含生活本身：%v", res["total"])

	res = f.findBatch(map[string]any{"category_ids": []any{f.code(life)}, "include_children": true})
	testdb.Require(t, numOf(res["total"]) == "5" && numOf(res["pages"]) == "1" && numOf(res["page"]) == "1", "含子分類：%v", res)
	cols, _ := json.Marshal(res["columns"])
	testdb.Require(t, string(cols) == `["ref","occurred_on","merchant","item","note","amount","currency","category","tags"]`, "columns %s", cols)
	rows := rowsOf(t, res)
	first := rows[0] // 發生日由新到舊
	testdb.Require(t, strings.HasPrefix(first[0], "x") && slices.Equal(first[1:], []string{"2026-03-02", "全家", "便當", "午餐", "89", "TWD", "生活/吃", "外食"}), "first row %v", first)
	testdb.Require(t, rows[1][1] == "2026-03-01", "排序 %v", rows)

	// 標籤條件：任一符合。
	res = f.findBatch(map[string]any{"tag_ids": []any{f.code(tag)}})
	testdb.Require(t, numOf(res["total"]) == "1", "tag %v", res["total"])
}

// 起訖日期不受 366 天限制。
func TestFindBatchNoDateCap(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	f.expenses(1, "2023-01-05", food, "舊的")
	f.expenses(1, "2026-01-05", food, "新的")
	res := f.findBatch(map[string]any{"from": "2023-01-01", "to": "2026-12-31"})
	rows := rowsOf(t, res)
	testdb.Require(t, numOf(res["total"]) == "2" && rows[0][2] == "新的" && rows[1][2] == "舊的", "跨 3 年：%v", res)
}

// 清單有未讀的頁時不能提案；讀完後成功。
func TestProposeBatchUnreadPages(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	life := f.category(f.uid, categories.KindExpense, "生活")
	f.expenses(limits.ListPageRows+1, "2026-03-01", food, "全聯")
	res := f.findBatch(map[string]any{"category_ids": []any{f.code(food)}})
	list := res["list"].(string)
	testdb.Require(t, numOf(res["pages"]) == "2" && len(rowsOf(t, res)) == limits.ListPageRows, "page 1 %v %v", res["pages"], len(rowsOf(t, res)))

	propose := map[string]any{"list": list, "selection": "", "mode": "exclude", "changes": map[string]any{"category_id": f.code(life)}}
	_, err := f.run("propose_batch_edit", propose)
	wantInvalidMsg(t, err, "清單還有第 2 頁尚未查看")

	res = f.findBatch(map[string]any{"list": list, "page": 2})
	testdb.Require(t, len(rowsOf(t, res)) == 1 && numOf(res["page"]) == "2" && numOf(res["total"]) == fmt.Sprint(limits.ListPageRows+1), "page 2 %v", res)
	out, err := f.run("propose_batch_edit", propose)
	testdb.Require(t, err == nil, "propose after reading all pages: %v", err)
	batch := out["batch"].(map[string]any)
	testdb.Require(t, numOf(batch["total"]) == fmt.Sprint(limits.ListPageRows+1) && numOf(batch["selected"]) == fmt.Sprint(limits.ListPageRows+1), "batch %v", batch)
}

// batchSetup 建立 10 筆支出並查成清單，回傳清單代號、成員代號與目標分類代號。
func batchSetup(t *testing.T, f *fixture) (list string, refs []string, target string) {
	t.Helper()
	food := f.category(f.uid, categories.KindExpense, "伙食")
	life := f.category(f.uid, categories.KindExpense, "生活")
	f.expenses(10, "2026-03-01", food, "全聯")
	res := f.findBatch(map[string]any{"category_ids": []any{f.code(food)}})
	return res["list"].(string), refsOf(t, res), f.code(life)
}

// eventID 把事件代號換回 UUID。
func (f *fixture) eventID(code string) uuid.UUID {
	f.t.Helper()
	var id uuid.UUID
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) (err error) {
		id, err = f.tb.Refs.Resolve(f.ctx, tx, code, "e")
		return err
	})
	testdb.Require(f.t, err == nil, "resolve %s: %v", code, err)
	return id
}

// storedCandidates 直接讀出草稿存下的候選（明細 UUID 與勾選，依清單順序）。
func (f *fixture) storedCandidates(eventCode string) []finance.BatchCandidate {
	f.t.Helper()
	id := f.eventID(eventCode)
	var out []finance.BatchCandidate
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(f.ctx, `SELECT candidates FROM finance.batch_edits WHERE event_id = $1`, id).Scan(&out)
	})
	testdb.Require(f.t, err == nil, "read candidates: %v", err)
	return out
}

// selectedLines 讀出草稿存下的候選勾選狀態（依清單順序）。
func (f *fixture) selectedLines(eventCode string) []bool {
	f.t.Helper()
	cs := f.storedCandidates(eventCode)
	out := make([]bool, len(cs))
	for i, c := range cs {
		out[i] = c.Selected
	}
	return out
}

// selection 解析：全形逗號、空白、重複與重疊去重；反向範圍、他清單代號與 0 筆回 invalid。
func TestSelectionParsing(t *testing.T) {
	f := setup(t)
	list, refs, target := batchSetup(t, f)
	changes := map[string]any{"category_id": target}
	propose := func(sel, mode string) (map[string]any, error) {
		return f.run("propose_batch_edit", map[string]any{"list": list, "selection": sel, "mode": mode, "changes": changes})
	}

	sel := fmt.Sprintf(" %s-%s, %s，%s-%s ,%s ", refs[0], refs[3], refs[2], refs[5], refs[6], refs[6])
	out, err := propose(sel, "")
	testdb.Require(t, err == nil, "propose: %v", err)
	batch := out["batch"].(map[string]any)
	testdb.Require(t, numOf(batch["total"]) == "10" && numOf(batch["selected"]) == "6", "batch %v", batch)
	ev := out["event"].(map[string]any)
	got := f.selectedLines(ev["id"].(string))
	want := []bool{true, true, true, true, false, true, true, false, false, false}
	testdb.Require(t, slices.Equal(got, want), "selected %v", got)

	bad := refs[3] + "-" + refs[0]
	_, err = propose(bad, "include")
	wantInvalidAt(t, err, "selection", "「"+bad+"」")

	// 同一批明細的另一份清單：代號不同，不屬於原清單。
	otherRef := refsOf(t, f.findBatch(map[string]any{"keyword": "全聯"}))[0]
	_, err = propose(otherRef, "include")
	wantInvalidAt(t, err, "selection", "不屬於清單 "+list)

	out, err = propose("", "exclude")
	testdb.Require(t, err == nil && numOf(out["batch"].(map[string]any)["selected"]) == "10", "exclude all: %v %v", out, err)
	_, err = propose("", "include")
	wantInvalidAt(t, err, "selection", "選取結果為 0 筆")
	_, err = propose(strings.Join(refs, ","), "exclude")
	wantInvalidAt(t, err, "selection", "選取結果為 0 筆")
}

// replace_draft 以新清單替換批次修改：卡片上調整過的勾選被覆蓋，回傳的筆數更新。
func TestReplaceBatchDraft(t *testing.T) {
	f := setup(t)
	list, refs, target := batchSetup(t, f)
	out, err := f.run("propose_batch_edit", map[string]any{"list": list, "selection": refs[0] + "-" + refs[1], "changes": map[string]any{"category_id": target}})
	testdb.Require(t, err == nil, "propose: %v", err)
	code := out["event"].(map[string]any)["id"].(string)

	// 使用者在卡片全選。
	id := f.eventID(code)
	err = db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE finance.batch_edits SET candidates = (
			SELECT jsonb_agg(jsonb_set(c, '{selected}', 'true') ORDER BY o) FROM jsonb_array_elements(candidates) WITH ORDINALITY AS t(c, o))
			WHERE event_id = $1`, id)
		return err
	})
	testdb.Require(t, err == nil, "select all: %v", err)

	// 以新清單（只有 3 筆）替換，只選第 1 筆。
	tag := f.category(f.uid, categories.KindTag, "外食")
	newer := f.category(f.uid, categories.KindExpense, "其他")
	f.expenses(3, "2026-04-01", newer, "7-11")
	res := f.findBatch(map[string]any{"category_ids": []any{f.code(newer)}})
	newRefs := refsOf(t, res)
	out, err = f.run("replace_draft", map[string]any{"id": code, "list": res["list"], "selection": newRefs[0],
		"changes": map[string]any{"add_tag_ids": []any{f.code(tag)}}})
	testdb.Require(t, err == nil, "replace: %v", err)
	batch := out["batch"].(map[string]any)
	testdb.Require(t, numOf(batch["total"]) == "3" && numOf(batch["selected"]) == "1", "batch %v", batch)
	got := f.selectedLines(code)
	testdb.Require(t, slices.Equal(got, []bool{true, false, false}), "selected %v", got)

	// 批次修改草稿只能以批次參數替換。
	_, err = f.run("replace_draft", map[string]any{"id": code, "kind": "general", "finance": map[string]any{"expenses": []any{}}})
	wantInvalidAt(t, err, "list", "批次修改")
}

// tool_context 只記錄參數、清單代號、總筆數與頁數，不記錄表格列。
func TestBatchToolContext(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	f.expenses(3, "2026-03-01", food, "全聯福利中心")
	res := f.findBatch(map[string]any{"category_ids": []any{f.code(food)}})
	ref := refsOf(t, res)[0]
	ctx := f.tb.ToolContext()
	testdb.Require(t, strings.HasPrefix(ctx, "find_batch_candidates {") && strings.Contains(ctx, `"list":"`+res["list"].(string)+`"`) &&
		strings.Contains(ctx, `"total":3`) && strings.Contains(ctx, `"pages":1`), "tool_context %q", ctx)
	for _, bad := range []string{"rows", "columns", "全聯福利中心", ref} {
		testdb.Require(t, !strings.Contains(ctx, bad), "tool_context 不應含 %q：%q", bad, ctx)
	}
}

// 修改提案的說明寫出上限，並引導大量修改改用批次修改。
func TestAmendmentDescMentionsBatch(t *testing.T) {
	desc := toolDescriptions(t)
	a := desc["propose_amendment"]
	for _, w := range []string{"最多 200 項", "find_batch_candidates"} {
		testdb.Require(t, strings.Contains(a, w), "propose_amendment 缺少 %q：%s", w, a)
	}
	// 批次工具說明：changes 段由定義產生，上限數字由常數產生。
	p := desc["propose_batch_edit"]
	for _, w := range []string{"category_id", "add_tag_ids", "remove_tag_ids", "已有的略過，其他標籤不動", limits.Format(limits.BatchLines)} {
		testdb.Require(t, strings.Contains(p, w), "propose_batch_edit 缺少 %q：%s", w, p)
	}
	testdb.Require(t, strings.Contains(desc["replace_draft"], "批次修改草稿：不需先 get_event"), "replace_draft 缺批次替換說明")
	testdb.Require(t, !strings.Contains(desc["replace_draft"], "替換前先用 get_event") && strings.Contains(desc["replace_draft"], "批次修改草稿不在此限"), "replace_draft 開頭不可無條件要求先 get_event")
	testdb.Require(t, strings.Contains(desc["get_event"], "批次修改草稿不列明細"), "get_event 缺批次說明")
	fb := desc["find_batch_candidates"]
	for _, w := range []string{limits.Format(limits.ListMembers), fmt.Sprint(limits.ListPageRows), "不能同時給篩選條件"} {
		testdb.Require(t, strings.Contains(fb, w), "find_batch_candidates 缺少 %q：%s", w, fb)
	}
}

// get_event 讀批次修改草稿不輸出逐列資料，只回與 propose_batch_edit 結果同形的 batch；不能套用的列以代號列出。
func TestGetEventBatchSummary(t *testing.T) {
	f := setup(t)
	list, refs, target := batchSetup(t, f)
	out, err := f.run("propose_batch_edit", map[string]any{"list": list, "selection": refs[0] + "-" + refs[2], "changes": map[string]any{"category_id": target}})
	testdb.Require(t, err == nil, "propose: %v", err)
	code := out["event"].(map[string]any)["id"].(string)

	got, err := f.run("get_event", map[string]any{"id": code})
	testdb.Require(t, err == nil, "get_event: %v", err)
	_, hasPayload := got["event"].(map[string]any)["payload"]
	testdb.Require(t, !hasPayload, "批次修改不應輸出 payload：%v", got)
	testdb.Require(t, jsonOf(t, got["batch"]) == jsonOf(t, out["batch"]), "get_event %s\npropose %s", jsonOf(t, got["batch"]), jsonOf(t, out["batch"]))
	batch := got["batch"].(map[string]any)
	testdb.Require(t, jsonOf(t, batch["changes"]) == `{"category_id":"`+target+`"}` && jsonOf(t, batch["change_labels"]) == `["消費類型→生活"]` &&
		numOf(batch["total"]) == "10" && numOf(batch["selected"]) == "3", "batch %v", batch)

	// 第 1 列作廢後：勾選取消，以代號列出原因；輸出沒有任何 UUID。
	line := f.storedCandidates(code)[0].LineID
	am, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{Kind: "amendment", OccurredOn: "2026-03-05",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(fmt.Sprintf(`{"amendments":[{"target":"expense_line","target_id":"%s","action":"void"}]}`, line))}})
	testdb.Require(t, err == nil, "amendment: %v", err)
	_, err = f.ev.Confirm(f.ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "void: %v", err)
	got, err = f.run("get_event", map[string]any{"id": code})
	testdb.Require(t, err == nil, "get_event: %v", err)
	batch = got["batch"].(map[string]any)
	un := batch["unavailable"].([]any)
	testdb.Require(t, numOf(batch["selected"]) == "2" && len(un) == 1, "batch %v", batch)
	u := un[0].(map[string]any)
	testdb.Require(t, strings.HasPrefix(u["ref"].(string), "x") && u["reason"] == "已作廢", "unavailable %v", u)
	testdb.Require(t, !anyUUID.MatchString(jsonOf(t, got)), "輸出含 UUID：%s", jsonOf(t, got))
}

// 帶 list 讀其他頁時不能同時給篩選條件。
func TestFindBatchListWithFilter(t *testing.T) {
	f := setup(t)
	list, _, _ := batchSetup(t, f)
	_, err := f.run("find_batch_candidates", map[string]any{"list": list, "page": 1, "keyword": "全聯"})
	wantInvalidAt(t, err, "list", "不能同時給篩選條件")
	res := f.findBatch(map[string]any{"list": list, "target": "expense_line"})
	testdb.Require(t, numOf(res["total"]) == "10", "list only %v", res)
}
