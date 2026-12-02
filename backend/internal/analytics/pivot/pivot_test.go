package pivot_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/pivot"
	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

type fixture struct {
	t     *testing.T
	ev    *events.Service
	cat   *categories.Service
	rep   *pivot.Service
	uid   uuid.UUID
	life  uuid.UUID // 大類：生活
	food  uuid.UUID // 子類：伙食
	med   uuid.UUID // 子類：醫療
	prp   uuid.UUID // 標籤：PRP療程
	ctx   context.Context
	bdgt  uuid.UUID // 預算：生活費
	rules *budgetrules.Service
	pool  *pgxpool.Pool
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	f := &fixture{
		t:     t,
		pool:  pool,
		ev:    &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}},
		cat:   &categories.Service{Pool: pool},
		rep:   &pivot.Service{Pool: pool},
		rules: &budgetrules.Service{Pool: pool},
		uid:   testdb.NewUser(t, pool),
		ctx:   context.Background(),
	}
	f.life = f.category(categories.KindExpense, "生活", nil)
	f.food = f.category(categories.KindExpense, "伙食", &f.life)
	f.med = f.category(categories.KindExpense, "醫療", &f.life)
	f.prp = f.category(categories.KindTag, "PRP療程", nil)
	f.bdgt = f.category(categories.KindBudget, "生活費", nil)
	return f
}

func (f *fixture) category(kind categories.Kind, name string, parent *uuid.UUID) uuid.UUID {
	f.t.Helper()
	c, err := f.cat.Create(context.Background(), f.uid, categories.CreateInput{Kind: kind, Name: name, ParentID: parent})
	testdb.Require(f.t, err == nil, "create category %s: %v", name, err)
	return c.ID
}

func (f *fixture) draft(on string, cat uuid.UUID, amount string, tags ...uuid.UUID) events.Event {
	f.t.Helper()
	tagJSON, _ := json.Marshal(tags)
	if tags == nil {
		tagJSON = []byte("[]")
	}
	lines := fmt.Sprintf(`{"expenses":[{"amount":"%s","category_id":"%s","tag_ids":%s}]}`, amount, cat, tagJSON)
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: "general", OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	return ev
}

func (f *fixture) spend(on string, cat uuid.UUID, amount string, tags ...uuid.UUID) events.Event {
	f.t.Helper()
	ev := f.draft(on, cat, amount, tags...)
	got, err := f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(f.t, err == nil, "confirm: %v", err)
	return got
}

// seed 建立「2025：伙食 100、200；2026：伙食 50、醫療 80」。
func (f *fixture) seed() {
	f.spend("2025-03-10", f.food, "100")
	f.spend("2025-07-10", f.food, "200")
	f.spend("2026-02-10", f.food, "50")
	f.spend("2026-05-10", f.med, "80")
}

func (f *fixture) pivot(q pivot.PivotQuery) pivot.PivotResult {
	f.t.Helper()
	if q.From == "" {
		q.From, q.To = "2025-01-01", "2026-12-31"
	}
	res, err := f.rep.Pivot(f.ctx, f.uid, q)
	testdb.Require(f.t, err == nil, "pivot: %v", err)
	return res
}

func yearCat() pivot.PivotQuery {
	return pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimYear}, Cols: []pivot.Dim{pivot.DimCategory}}
}

func cellOf(res pivot.PivotResult, row, col string) (decimal.Decimal, bool) {
	for _, c := range res.Cells {
		if c.Row[0] == row && c.Col[0] == col {
			return c.Value, true
		}
	}
	return decimal.Zero, false
}

func wantCell(t *testing.T, res pivot.PivotResult, row, col, want string) {
	t.Helper()
	v, ok := cellOf(res, row, col)
	testdb.Require(t, ok && v.Equal(decimal.RequireFromString(want)), "cell (%s,%s) want %s, got %s (found=%v) cells=%+v", row, col, want, v, ok, res.Cells)
}

func wantTotal(t *testing.T, res pivot.PivotResult, want string) {
	t.Helper()
	testdb.Require(t, res.Total.Equal(decimal.RequireFromString(want)), "total want %s, got %s", want, res.Total)
}

func TestPivot_YearByCategory(t *testing.T) {
	f := setup(t)
	f.seed()
	res := f.pivot(yearCat())
	wantCell(t, res, "2025", "生活", "300")
	wantCell(t, res, "2026", "生活", "130")
	wantTotal(t, res, "430")
	testdb.Require(t, res.RowTotals["2025"].Equal(decimal.NewFromInt(300)) && res.ColTotals["生活"].Equal(decimal.NewFromInt(430)),
		"totals row=%v col=%v", res.RowTotals, res.ColTotals)
	testdb.Require(t, res.Basis.LineCount == 4 && res.Basis.From == "2025-01-01" && res.Basis.To == "2026-12-31", "basis %+v", res.Basis)
}

func TestPivot_RefundNetsOut(t *testing.T) {
	f := setup(t)
	f.seed()
	f.spend("2026-06-10", f.med, "-80")
	res := f.pivot(yearCat())
	wantCell(t, res, "2026", "生活", "50")
	wantTotal(t, res, "350")
}

func TestPivot_ExcludesDrafts(t *testing.T) {
	f := setup(t)
	f.seed()
	f.draft("2026-06-10", f.med, "999")
	discarded := f.draft("2026-06-11", f.med, "777")
	testdb.Require(t, f.ev.Discard(f.ctx, f.uid, discarded.ID) == nil, "discard")
	res := f.pivot(yearCat())
	wantTotal(t, res, "430")
	testdb.Require(t, res.Excluded.DraftCount == 1 && res.Excluded.DraftAmount.String() == "999",
		"excluded %+v", res.Excluded)
	// 期間外的草稿不計入 Excluded。
	f.draft("2030-01-01", f.med, "5")
	res = f.pivot(yearCat())
	testdb.Require(t, res.Excluded.DraftCount == 1, "excluded %+v", res.Excluded)
}

func TestPivot_ExcludesVoided(t *testing.T) {
	f := setup(t)
	f.seed()
	ev := f.spend("2026-06-10", f.med, "500")
	err := db.WithUserTx(f.ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE finance.expense_lines SET voided_at = now() WHERE event_id = $1`, ev.ID)
		return err
	})
	testdb.Require(t, err == nil, "void: %v", err)
	res := f.pivot(yearCat())
	wantTotal(t, res, "430")
	testdb.Require(t, res.Excluded.DraftCount == 0, "excluded %+v", res.Excluded)
}

func TestPivot_FollowsMergeAndUnmerge(t *testing.T) {
	f := setup(t)
	out := f.category(categories.KindExpense, "外食", &f.life)
	f.spend("2026-01-10", f.food, "100")
	f.spend("2026-01-11", out, "40")
	q := pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimSubcategory}}

	_, err := f.cat.Merge(f.ctx, f.uid, out, f.food)
	testdb.Require(t, err == nil, "merge: %v", err)
	res := f.pivot(q)
	testdb.Require(t, len(res.Cells) == 1, "cells %+v", res.Cells)
	testdb.Require(t, res.Cells[0].Row[0] == "伙食" && res.Cells[0].Value.Equal(decimal.NewFromInt(140)), "cells %+v", res.Cells)

	_, err = f.cat.Unmerge(f.ctx, f.uid, out)
	testdb.Require(t, err == nil, "unmerge: %v", err)
	res = f.pivot(q)
	testdb.Require(t, len(res.Cells) == 2, "cells %+v", res.Cells)
}

func TestPivot_SubcategoryUnspecified(t *testing.T) {
	f := setup(t)
	f.spend("2026-01-10", f.life, "70")
	f.spend("2026-01-11", f.food, "30")
	res := f.pivot(pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimSubcategory}})
	vals := map[string]string{}
	for _, c := range res.Cells {
		vals[c.Row[0]] = c.Value.String()
	}
	testdb.Require(t, vals["(未細分)"] == "70" && vals["伙食"] == "30" && len(vals) == 2, "got %v", vals)
}

func TestPivot_BudgetDimension(t *testing.T) {
	f := setup(t)
	_, err := f.rules.Create(f.ctx, f.uid, f.food, f.bdgt, "2026-01-01")
	testdb.Require(t, err == nil, "rule: %v", err)
	f.spend("2026-02-10", f.food, "60")
	f.spend("2026-02-11", f.med, "25")
	q := pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimBudget}}
	res := f.pivot(q)
	vals := map[string]string{}
	for _, c := range res.Cells {
		vals[c.Row[0]] = c.Value.String()
	}
	testdb.Require(t, vals["生活費"] == "60" && vals["(未對應預算)"] == "25" && len(vals) == 2, "got %v", vals)

	q.BudgetIDs = []uuid.UUID{f.bdgt}
	res = f.pivot(q)
	wantTotal(t, res, "60")
}

func TestPivot_CategoryFilterIncludesChildren(t *testing.T) {
	f := setup(t)
	other := f.category(categories.KindExpense, "交通", nil)
	f.spend("2026-01-10", f.food, "10")
	f.spend("2026-01-11", other, "99")
	res := f.pivot(pivot.PivotQuery{CategoryIDs: []uuid.UUID{f.life}})
	wantTotal(t, res, "10")
	res = f.pivot(pivot.PivotQuery{CategoryIDs: []uuid.UUID{f.food}, Measure: "count"})
	wantTotal(t, res, "1")
}

func TestPivot_TagFilter(t *testing.T) {
	f := setup(t)
	f.spend("2026-01-10", f.med, "300", f.prp)
	f.spend("2026-01-11", f.med, "80")
	res := f.pivot(pivot.PivotQuery{TagIDs: []uuid.UUID{f.prp}})
	wantTotal(t, res, "300")
	testdb.Require(t, res.Basis.LineCount == 1, "basis %+v", res.Basis)
}

func TestPivot_RejectsTooManyDims(t *testing.T) {
	f := setup(t)
	_, err := f.rep.Pivot(f.ctx, f.uid, pivot.PivotQuery{
		From: "2026-01-01", To: "2026-12-31",
		Rows: []pivot.Dim{pivot.DimYear, pivot.DimMonth},
		Cols: []pivot.Dim{pivot.DimCategory, pivot.DimSubcategory},
	})
	ae, ok := err.(*apperr.Error)
	testdb.Require(t, ok && ae.Code == "invalid", "got %v", err)

	for name, q := range map[string]pivot.PivotQuery{
		"dup":      {From: "2026-01-01", To: "2026-12-31", Rows: []pivot.Dim{pivot.DimYear}, Cols: []pivot.Dim{pivot.DimYear}},
		"unknown":  {From: "2026-01-01", To: "2026-12-31", Rows: []pivot.Dim{"foo"}},
		"badDate":  {From: "2026-13-01", To: "2026-12-31"},
		"reversed": {From: "2026-12-31", To: "2026-01-01"},
		"measure":  {From: "2026-01-01", To: "2026-12-31", Measure: "avg"},
	} {
		_, err := f.rep.Pivot(f.ctx, f.uid, q)
		ae, ok := err.(*apperr.Error)
		testdb.Require(t, ok && ae.Code == "invalid", "%s: got %v", name, err)
	}
}

// 上層分類「生活」合併到「日常」後，子類「伙食」的支出在 category 維度顯示為「日常」，
// 以「生活」或「日常」篩選都包含它。
func TestPivot_ChildOfMergedParent(t *testing.T) {
	f := setup(t)
	daily := f.category(categories.KindExpense, "日常", nil)
	f.spend("2026-01-10", f.food, "100")
	_, err := f.cat.Merge(f.ctx, f.uid, f.life, daily)
	testdb.Require(t, err == nil, "merge: %v", err)

	res := f.pivot(pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimCategory, pivot.DimSubcategory}})
	testdb.Require(t, len(res.Cells) == 1 && res.Cells[0].Row[0] == "日常" && res.Cells[0].Row[1] == "伙食" &&
		res.Cells[0].Value.Equal(decimal.NewFromInt(100)), "cells %+v", res.Cells)
	for _, id := range []uuid.UUID{f.life, daily} {
		res = f.pivot(pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimYear}, CategoryIDs: []uuid.UUID{id}})
		wantTotal(t, res, "100")
	}
}

// inTx 在使用者的 RLS 交易內執行 fn。
func (f *fixture) inTx(fn func(tx pgx.Tx) error) {
	f.t.Helper()
	testdb.Require(f.t, db.WithUserTx(f.ctx, f.pool, f.uid, fn) == nil, "tx failed")
}

func (f *fixture) spendItem(on string, cat uuid.UUID, amount, merchant, item, note string, confirm bool) {
	f.t.Helper()
	lines, _ := json.Marshal(map[string]any{"expenses": []map[string]any{{
		"amount": amount, "category_id": cat, "merchant": merchant, "item": item, "note": note, "tag_ids": []string{},
	}}})
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: "general", OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": lines},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	if confirm {
		_, err = f.ev.Confirm(f.ctx, f.uid, ev.ID)
		testdb.Require(f.t, err == nil, "confirm: %v", err)
	}
}

// 關鍵字比對店家、品項、備註（部分符合、不分大小寫，萬用字元視為一般字元），草稿的 Excluded 也套用同一條件。
func TestPivot_KeywordFiltersMerchantItemNote(t *testing.T) {
	f := setup(t)
	f.spendItem("2026-03-01", f.food, "41", "", "點心", "", true)
	f.spendItem("2026-03-15", f.food, "60", "點心坊", "", "", true)
	f.spendItem("2026-04-02", f.med, "30", "", "", "買點心", true)
	f.spendItem("2026-04-03", f.food, "120", "", "午餐", "", true)
	f.spendItem("2026-04-04", f.food, "25", "", "點心", "", false)
	f.spendItem("2026-04-05", f.food, "99", "", "100%果汁", "", true)

	res, err := f.rep.Pivot(f.ctx, f.uid, pivot.PivotQuery{From: "2026-01-01", To: "2026-12-31",
		Rows: []pivot.Dim{pivot.DimMonth}, Keyword: " 點心 "})
	testdb.Require(t, err == nil, "pivot: %v", err)
	testdb.Require(t, res.Total.String() == "131" && res.Basis.LineCount == 3, "total %+v", res)
	testdb.Require(t, res.RowTotals["2026-03"].String() == "101" && res.RowTotals["2026-04"].String() == "30", "rows %+v", res.RowTotals)
	testdb.Require(t, res.Excluded.DraftCount == 1 && res.Excluded.DraftAmount.String() == "25", "excluded %+v", res.Excluded)

	res, err = f.rep.Pivot(f.ctx, f.uid, pivot.PivotQuery{From: "2026-01-01", To: "2026-12-31", Keyword: "%", Measure: "count"})
	testdb.Require(t, err == nil && res.Total.String() == "1", "wildcard %+v %v", res, err)

	_, err = f.rep.Pivot(f.ctx, f.uid, pivot.PivotQuery{From: "2026-01-01", To: "2026-12-31", Keyword: strings.Repeat("字", 51)})
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Field == "keyword", "long keyword %v", err)
}

func TestPivot_DayDimension(t *testing.T) {
	f := setup(t)
	f.spend("2026-11-03", f.food, "100")
	f.spend("2026-11-03", f.med, "50")
	f.spend("2026-11-05", f.food, "30")
	res := f.pivot(pivot.PivotQuery{From: "2026-11-01", To: "2026-11-30", Cols: []pivot.Dim{pivot.DimDay}, CategoryIDs: []uuid.UUID{f.food}})
	testdb.Require(t, len(res.Cells) == 2, "cells %+v", res.Cells)
	for i, want := range []struct{ day, v string }{{"2026-11-03", "100"}, {"2026-11-05", "30"}} {
		c := res.Cells[i]
		testdb.Require(t, len(c.Row) == 0 && len(c.Col) == 1 && c.Col[0] == want.day && c.Value.Equal(decimal.RequireFromString(want.v)),
			"cell %d = %+v", i, c)
	}
	wantTotal(t, res, "130")

	_, err := f.rep.Pivot(f.ctx, f.uid, pivot.PivotQuery{From: "2026-11-01", To: "2026-11-30", Cols: []pivot.Dim{pivot.DimDay, pivot.DimDay}})
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "invalid" && ae.Message == "維度「day」不得重複", "dup day: %v", err)
}

func catRows() pivot.PivotQuery {
	return pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimCategory}, Cols: []pivot.Dim{pivot.DimYear}}
}

// 列維度為單一 category 時附上分類 ID 與是否有子分類。
func TestPivot_RowMetaCategory(t *testing.T) {
	f := setup(t)
	f.seed()
	solo := f.category(categories.KindExpense, "接案成本", nil)
	f.spend("2026-06-01", solo, "30")
	res := f.pivot(catRows())
	wantMeta(t, res, "生活", true, f.life)
	wantMeta(t, res, "接案成本", false, solo)
}

// 列維度為單一 subcategory 時附上子分類 ID；未指定列為上層大類的 ID。
func TestPivot_RowMetaSubcategory(t *testing.T) {
	f := setup(t)
	f.seed()
	f.spend("2026-06-01", f.life, "10")
	res := f.pivot(pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimSubcategory}, Cols: []pivot.Dim{pivot.DimYear}, CategoryIDs: []uuid.UUID{f.life}})
	wantMeta(t, res, "伙食", false, f.food)
	wantMeta(t, res, "醫療", false, f.med)
	wantMeta(t, res, pivot.UnspecifiedSub, false, f.life)
	for k, m := range res.RowMeta {
		testdb.Require(t, !m.HasChildren, "%s has_children", k)
	}
}

func TestPivot_RowMetaOmittedForOtherShapes(t *testing.T) {
	f := setup(t)
	f.seed()
	testdb.Require(t, f.pivot(yearCat()).RowMeta == nil, "year rows")
	two := pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimCategory, pivot.DimSubcategory}, Cols: []pivot.Dim{pivot.DimYear}}
	testdb.Require(t, f.pivot(two).RowMeta == nil, "two row dims")
}

// 合併過的大類：列名與 ID 都是合併目標。
func TestPivot_RowMetaFollowsMerge(t *testing.T) {
	f := setup(t)
	x := f.category(categories.KindExpense, "雜支", nil)
	f.spend("2026-01-10", x, "40")
	f.spend("2026-01-11", f.food, "60")
	_, err := f.cat.Merge(f.ctx, f.uid, x, f.life)
	testdb.Require(t, err == nil, "merge: %v", err)
	res := f.pivot(catRows())
	testdb.Require(t, len(res.RowMeta) == 1, "meta %+v", res.RowMeta)
	wantMeta(t, res, "生活", true, f.life)
}

// 子分類掛在已合併的上層下：合併目標視為有子分類。
func TestPivot_RowMetaChildOfMergedParent(t *testing.T) {
	f := setup(t)
	daily := f.category(categories.KindExpense, "日常", nil)
	f.spend("2026-01-10", f.food, "100")
	_, err := f.cat.Merge(f.ctx, f.uid, f.life, daily)
	testdb.Require(t, err == nil, "merge: %v", err)
	res := f.pivot(catRows())
	wantMeta(t, res, "日常", true, daily)
}

// 子分類全部合併到其他分類後，視為沒有子分類。
func TestPivot_RowMetaAllChildrenMerged(t *testing.T) {
	f := setup(t)
	other := f.category(categories.KindExpense, "其他", nil)
	f.spend("2026-01-10", f.life, "100")
	for _, c := range []uuid.UUID{f.food, f.med} {
		_, err := f.cat.Merge(f.ctx, f.uid, c, other)
		testdb.Require(t, err == nil, "merge: %v", err)
	}
	res := f.pivot(catRows())
	wantMeta(t, res, "生活", false, f.life)
}

// wantMeta 檢查一列的 row_meta：IDs 依字串排序後比對。
func wantMeta(t *testing.T, res pivot.PivotResult, row string, hasChildren bool, ids ...uuid.UUID) {
	t.Helper()
	m, ok := res.RowMeta[row]
	want := make([]string, len(ids))
	for i, id := range ids {
		want[i] = id.String()
	}
	sort.Strings(want)
	got := make([]string, len(m.IDs))
	for i, id := range m.IDs {
		got[i] = id.String()
	}
	testdb.Require(t, ok && m.HasChildren == hasChildren && strings.Join(got, ",") == strings.Join(want, ","),
		"row %s want ids %v has_children %v, got %+v (found=%v)", row, want, hasChildren, m, ok)
}

// 兩個大類各有同名子分類，合併後展開：同名子分類併成一列，row_meta 帶出兩個 ID，跨欄一致。
func TestPivot_RowMetaSameNameSubsAfterMerge(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindExpense, "甲", nil)
	b := f.category(categories.KindExpense, "乙", nil)
	aOther := f.category(categories.KindExpense, "其他", &a)
	bOther := f.category(categories.KindExpense, "其他", &b)
	f.spend("2025-03-01", aOther, "10")
	f.spend("2026-03-01", bOther, "20")
	_, err := f.cat.Merge(f.ctx, f.uid, a, b)
	testdb.Require(t, err == nil, "merge: %v", err)
	res := f.pivot(pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimSubcategory}, Cols: []pivot.Dim{pivot.DimYear}, CategoryIDs: []uuid.UUID{b}})
	testdb.Require(t, len(res.RowMeta) == 1, "meta %+v", res.RowMeta)
	wantMeta(t, res, "其他", false, aOther, bOther)
}

// rowOrder 依 cells 中第一次出現的順序列出列值（以 "/" 串接多個維度）。
func rowOrder(res pivot.PivotResult) string {
	seen := map[string]bool{}
	out := []string{}
	for _, c := range res.Cells {
		k := strings.Join(c.Row, "/")
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return strings.Join(out, ",")
}

func TestPivot_OrdersCategoriesBySortOrder(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindExpense, "乙", nil)
	a := f.category(categories.KindExpense, "甲", nil)
	f.spend("2026-01-10", a, "10")
	f.spend("2026-01-11", b, "20")
	f.spend("2026-01-12", f.food, "30")
	got := rowOrder(f.pivot(catRows()))
	testdb.Require(t, got == "生活,乙,甲", "order %s", got)
	testdb.Require(t, f.cat.Reorder(f.ctx, f.uid, categories.KindExpense, nil, []uuid.UUID{a, f.life, b}) == nil, "reorder")
	got = rowOrder(f.pivot(catRows()))
	testdb.Require(t, got == "甲,生活,乙", "order %s", got)
}

func TestPivot_SubcategoryUnspecifiedLast(t *testing.T) {
	f := setup(t)
	f.spend("2026-01-10", f.life, "5")
	f.spend("2026-01-11", f.med, "10")
	f.spend("2026-01-12", f.food, "20")
	q := pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimSubcategory}, Cols: []pivot.Dim{pivot.DimYear}, CategoryIDs: []uuid.UUID{f.life}}
	got := rowOrder(f.pivot(q))
	testdb.Require(t, got == "伙食,醫療,"+pivot.UnspecifiedSub, "order %s", got)
	testdb.Require(t, f.cat.Reorder(f.ctx, f.uid, categories.KindExpense, &f.life, []uuid.UUID{f.med, f.food}) == nil, "reorder")
	got = rowOrder(f.pivot(q))
	testdb.Require(t, got == "醫療,伙食,"+pivot.UnspecifiedSub, "order %s", got)
}

func TestPivot_BudgetUnspecifiedLast(t *testing.T) {
	f := setup(t)
	other := f.category(categories.KindExpense, "交通", nil)
	z := f.category(categories.KindBudget, "乙預算", nil)
	_, err := f.rules.Create(f.ctx, f.uid, f.food, z, "2026-01-01")
	testdb.Require(t, err == nil, "rule: %v", err)
	_, err = f.rules.Create(f.ctx, f.uid, f.med, f.bdgt, "2026-01-01")
	testdb.Require(t, err == nil, "rule: %v", err)
	f.spend("2026-01-10", other, "5")
	f.spend("2026-01-11", f.food, "10")
	f.spend("2026-01-12", f.med, "20")
	q := pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimBudget}, Cols: []pivot.Dim{pivot.DimYear}}
	got := rowOrder(f.pivot(q))
	testdb.Require(t, strings.HasPrefix(got, "生活費,乙預算,") && !strings.Contains(got[len("生活費,乙預算,"):], ","), "order %s", got)
}

func TestPivot_MultiDimOrder(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindExpense, "乙", nil)
	b1 := f.category(categories.KindExpense, "乙一", &b)
	f.spend("2026-01-10", b1, "10")
	f.spend("2026-01-11", f.med, "10")
	f.spend("2026-01-12", f.food, "10")
	testdb.Require(t, f.cat.Reorder(f.ctx, f.uid, categories.KindExpense, &f.life, []uuid.UUID{f.med, f.food}) == nil, "reorder subs")
	q := pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimCategory, pivot.DimSubcategory}, Cols: []pivot.Dim{pivot.DimYear}}
	got := rowOrder(f.pivot(q))
	testdb.Require(t, got == "生活/醫療,生活/伙食,乙/乙一", "order %s", got)
}

// 子預算排在它的上層之後，不與其他頂層預算依 sort_order 交錯。
func TestPivot_BudgetTreeOrder(t *testing.T) {
	f := setup(t)
	other := f.category(categories.KindExpense, "交通", nil)
	z := f.category(categories.KindBudget, "乙預算", nil)
	z1 := f.category(categories.KindBudget, "乙一", &z)
	for _, r := range [][2]uuid.UUID{{f.food, z1}, {f.med, f.bdgt}, {other, z}} {
		_, err := f.rules.Create(f.ctx, f.uid, r[0], r[1], "2026-01-01")
		testdb.Require(t, err == nil, "rule: %v", err)
	}
	f.spend("2026-01-10", other, "5")
	f.spend("2026-01-11", f.food, "10")
	f.spend("2026-01-12", f.med, "20")
	got := rowOrder(f.pivot(pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimBudget}, Cols: []pivot.Dim{pivot.DimYear}}))
	testdb.Require(t, got == "生活費,乙預算,乙一", "order %s", got)
}

// 不帶 category_ids 查子分類：依上層順序分組，再依子分類順序；未細分在最後。
func TestPivot_SubcategoryCrossParentOrder(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindExpense, "乙", nil)
	b1 := f.category(categories.KindExpense, "乙一", &b)
	b2 := f.category(categories.KindExpense, "乙二", &b)
	for i, id := range []uuid.UUID{f.life, f.food, f.med, b1, b2} {
		f.spend(fmt.Sprintf("2026-01-%02d", 10+i), id, "10")
	}
	got := rowOrder(f.pivot(pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimSubcategory}, Cols: []pivot.Dim{pivot.DimYear}}))
	testdb.Require(t, got == "伙食,醫療,乙一,乙二,"+pivot.UnspecifiedSub, "order %s", got)
}

// 兩個上層的 sort_order 相同（並行新增）時，依上層建立時間決定先後，子分類不會跨上層交錯。
func TestPivot_SubcategoryParentTieKeepsGroups(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindExpense, "乙", nil)
	b1 := f.category(categories.KindExpense, "乙一", &b)
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE finance.categories SET sort_order = 1 WHERE id = ANY($1)`, []uuid.UUID{f.life, b})
		return err
	})
	testdb.Require(t, err == nil, "tie: %v", err)
	for i, id := range []uuid.UUID{f.food, f.med, b1} {
		f.spend(fmt.Sprintf("2026-01-%02d", 10+i), id, "10")
	}
	got := rowOrder(f.pivot(pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimSubcategory}, Cols: []pivot.Dim{pivot.DimYear}}))
	testdb.Require(t, got == "伙食,醫療,乙一", "order %s", got)
}
