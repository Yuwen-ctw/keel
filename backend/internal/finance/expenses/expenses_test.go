package expenses_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/auth/authtest"
	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/categories"
	"keel/internal/finance/expenses"
	"keel/internal/finance/reports"
	"keel/internal/market"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/platform/upcoming"
	"keel/internal/server"
)

type fixture struct {
	t    *testing.T
	ctx  context.Context
	ev   *events.Service
	cat  *categories.Service
	svc  *expenses.Service
	rep  *reports.Service
	uid  uuid.UUID
	life uuid.UUID // 大類：生活
	food uuid.UUID // 子類：伙食
	med  uuid.UUID // 子類：醫療
	trav uuid.UUID // 大類：旅遊（無子類）
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	f := &fixture{
		t: t, ctx: context.Background(),
		ev:  &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}},
		cat: &categories.Service{Pool: pool},
		svc: &expenses.Service{Pool: pool, Now: func() time.Time {
			return time.Date(2026, 12, 1, 12, 0, 0, 0, time.FixedZone("Asia/Taipei", 8*3600))
		}},
		rep: &reports.Service{Pool: pool},
		uid: testdb.NewUser(t, pool),
	}
	f.life = f.category("生活", nil)
	f.food = f.category("伙食", &f.life)
	f.med = f.category("醫療", &f.life)
	f.trav = f.category("旅遊", nil)
	return f
}

func (f *fixture) category(name string, parent *uuid.UUID) uuid.UUID {
	f.t.Helper()
	c, err := f.cat.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindExpense, Name: name, ParentID: parent})
	testdb.Require(f.t, err == nil, "create category %s: %v", name, err)
	return c.ID
}

type spec struct{ item, merchant, note string }

func (f *fixture) draft(uid uuid.UUID, on string, cat uuid.UUID, amount string, s spec) events.Event {
	f.t.Helper()
	lines := fmt.Sprintf(`{"expenses":[{"amount":%q,"category_id":%q,"item":%q,"merchant":%q,"note":%q}]}`,
		amount, cat, s.item, s.merchant, s.note)
	ev, err := f.ev.CreateDraft(f.ctx, uid, events.CreateInput{
		Kind: "general", OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	return ev
}

func (f *fixture) spend(on string, cat uuid.UUID, amount string, s ...spec) events.Event {
	f.t.Helper()
	var sp spec
	if len(s) > 0 {
		sp = s[0]
	}
	ev := f.draft(f.uid, on, cat, amount, sp)
	got, err := f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(f.t, err == nil, "confirm: %v", err)
	return got
}

func (f *fixture) list(q expenses.Query) expenses.Result {
	f.t.Helper()
	res, err := f.svc.List(f.ctx, f.uid, q)
	testdb.Require(f.t, err == nil, "list: %v", err)
	return res
}

func amounts(res expenses.Result) []string {
	out := []string{}
	for _, it := range res.Items {
		out = append(out, it.Amount.String())
	}
	return out
}

func eqStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// wantTotals 斷言筆數與依幣別分列的合計；amounts 依序為 "幣別:金額"（台幣在前）。
func wantTotals(t *testing.T, res expenses.Result, count int, amounts ...string) {
	t.Helper()
	ok := res.Totals.Count == count && len(res.Totals.ByCurrency) == len(amounts)
	for i, want := range amounts {
		if !ok {
			break
		}
		cur, amt, _ := strings.Cut(want, ":")
		got := res.Totals.ByCurrency[i]
		ok = got.Currency == cur && got.Amount.Equal(decimal.RequireFromString(amt))
	}
	testdb.Require(t, ok, "totals want %d/%v, got %+v", count, amounts, res.Totals)
}

func TestList_CurrencyAndTotalsByCurrency(t *testing.T) {
	f := setup(t)
	usd := "USD"
	b, err := f.cat.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindBudget, Name: "美元旅費", Currency: &usd})
	testdb.Require(t, err == nil, "usd budget: %v", err)
	f.spend("2026-03-01", f.food, "300")
	lines := fmt.Sprintf(`{"expenses":[{"amount":"12.5","currency":"USD","category_id":%q,"budget_override_id":%q}]}`, f.trav, b.ID)
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: "general", OccurredOn: "2026-03-02",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(t, err == nil, "usd draft: %v", err)
	_, err = f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	f.spend("2026-03-03", f.med, "200")

	res := f.list(expenses.Query{})
	cur := []string{}
	for _, it := range res.Items {
		cur = append(cur, it.Currency+":"+it.Amount.String())
	}
	testdb.Require(t, eqStrings(cur, []string{"TWD:200", "USD:12.5", "TWD:300"}), "items = %v", cur)
	// 不跨幣別相加：台幣在前
	wantTotals(t, res, 3, "TWD:500", "USD:12.5")
	// 只列出現的幣別
	wantTotals(t, f.list(expenses.Query{CategoryIDs: []uuid.UUID{f.trav}}), 1, "USD:12.5")
}

func TestList_FiltersAndTotals(t *testing.T) {
	f := setup(t)
	f.spend("2026-01-10", f.food, "100")
	f.spend("2026-02-10", f.med, "200")
	f.spend("2026-02-20", f.trav, "400")
	f.spend("2026-03-10", f.food, "800")
	// 作廢與草稿都不得出現
	f.spend("2026-02-15", f.food, "1600")
	err := db.WithUserTx(f.ctx, f.svc.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE finance.expense_lines SET voided_at = now() WHERE amount = 1600`)
		return err
	})
	testdb.Require(t, err == nil, "void: %v", err)
	f.draft(f.uid, "2026-02-16", f.food, "3200", spec{})

	all := f.list(expenses.Query{})
	testdb.Require(t, eqStrings(amounts(all), []string{"800", "400", "200", "100"}), "all = %v", amounts(all))
	wantTotals(t, all, 4, "TWD:1500")
	for _, it := range all.Items {
		testdb.Require(t, it.SourceType != "" && it.EventID != uuid.Nil && it.LineID != uuid.Nil, "item %+v", it)
	}

	// 期間：含頭尾
	feb := f.list(expenses.Query{From: "2026-02-10", To: "2026-02-20"})
	testdb.Require(t, eqStrings(amounts(feb), []string{"400", "200"}), "feb = %v", amounts(feb))
	wantTotals(t, feb, 2, "TWD:600")

	// 大類包含子類
	life := f.list(expenses.Query{CategoryIDs: []uuid.UUID{f.life}})
	testdb.Require(t, eqStrings(amounts(life), []string{"800", "200", "100"}), "life = %v", amounts(life))
	wantTotals(t, life, 3, "TWD:1100")
	testdb.Require(t, life.Items[0].CategoryName == "伙食" && life.Items[0].ParentName == "生活", "item %+v", life.Items[0])

	// 多個分類 + 期間
	multi := f.list(expenses.Query{CategoryIDs: []uuid.UUID{f.med, f.trav}, From: "2026-02-01", To: "2026-02-28"})
	wantTotals(t, multi, 2, "TWD:600")
	trav := f.list(expenses.Query{CategoryIDs: []uuid.UUID{f.trav}})
	testdb.Require(t, trav.Items[0].ParentName == "", "no parent should be empty: %+v", trav.Items[0])

	// totals 不受 limit 影響
	lim := f.list(expenses.Query{CategoryIDs: []uuid.UUID{f.life}, Limit: 1})
	testdb.Require(t, len(lim.Items) == 1 && lim.Next != "", "lim = %+v", lim)
	wantTotals(t, lim, 3, "TWD:1100")
}

func TestList_Pagination(t *testing.T) {
	f := setup(t)
	want := []string{}
	// 同一天多筆，驗證游標靠 line id 打破平手
	for i := 1; i <= 7; i++ {
		on := fmt.Sprintf("2026-03-%02d", 10+i/3)
		f.spend(on, f.food, fmt.Sprint(i))
	}
	full := f.list(expenses.Query{})
	testdb.Require(t, len(full.Items) == 7 && full.Next == "", "full = %+v", full)
	for _, it := range full.Items {
		want = append(want, it.LineID.String())
	}
	for i := 1; i < len(full.Items); i++ {
		testdb.Require(t, full.Items[i-1].Date >= full.Items[i].Date, "not date desc: %+v", full.Items)
	}

	got := []string{}
	var before *expenses.Cursor
	pages := 0
	for {
		res := f.list(expenses.Query{Limit: 2, Before: before})
		pages++
		testdb.Require(t, pages <= 10, "too many pages")
		for _, it := range res.Items {
			got = append(got, it.LineID.String())
		}
		wantTotals(t, res, 7, "TWD:28")
		if res.Next == "" {
			break
		}
		c, err := expenses.ParseCursor(res.Next)
		testdb.Require(t, err == nil, "parse cursor: %v", err)
		before = c
	}
	testdb.Require(t, pages == 4 && eqStrings(got, want), "pages=%d got=%v want=%v", pages, got, want)
}

func TestList_SearchQ(t *testing.T) {
	f := setup(t)
	f.spend("2026-03-01", f.food, "1", spec{item: "Latte 拿鐵"})
	f.spend("2026-03-02", f.food, "2", spec{merchant: "STARBUCKS"})
	f.spend("2026-03-03", f.food, "4", spec{note: "和朋友 latte"})
	f.spend("2026-03-04", f.food, "8", spec{item: "便當", merchant: "50%off_店"})
	got := f.list(expenses.Query{Q: "LaTTe"})
	testdb.Require(t, eqStrings(amounts(got), []string{"4", "1"}), "latte = %v", amounts(got))
	wantTotals(t, got, 2, "TWD:5")
	got = f.list(expenses.Query{Q: "starbucks"})
	testdb.Require(t, eqStrings(amounts(got), []string{"2"}), "starbucks = %v", amounts(got))
	got = f.list(expenses.Query{Q: "朋友"})
	testdb.Require(t, eqStrings(amounts(got), []string{"4"}), "note = %v", amounts(got))
	// % 與 _ 視為一般字元
	got = f.list(expenses.Query{Q: "50%off_"})
	testdb.Require(t, eqStrings(amounts(got), []string{"8"}), "literal = %v", amounts(got))
	got = f.list(expenses.Query{Q: "%"})
	testdb.Require(t, eqStrings(amounts(got), []string{"8"}), "percent = %v", amounts(got))
}

func TestList_MergedCategory(t *testing.T) {
	f := setup(t)
	a := f.category("餐飲", nil)
	b := f.category("舊餐飲", nil)
	f.spend("2026-03-01", a, "100")
	f.spend("2026-03-02", b, "50")
	_, err := f.cat.Merge(f.ctx, f.uid, b, a)
	testdb.Require(t, err == nil, "merge: %v", err)

	res := f.list(expenses.Query{CategoryIDs: []uuid.UUID{a}})
	testdb.Require(t, eqStrings(amounts(res), []string{"50", "100"}), "got %v", amounts(res))
	wantTotals(t, res, 2, "TWD:150")
	for _, it := range res.Items {
		testdb.Require(t, it.CategoryName == "餐飲" && it.CategoryID == a, "item %+v", it)
	}
	// 以被合併的 B 篩選，同樣解析到 A
	resB := f.list(expenses.Query{CategoryIDs: []uuid.UUID{b}})
	wantTotals(t, resB, 2, "TWD:150")
}

func TestList_RLS(t *testing.T) {
	f := setup(t)
	f.spend("2026-03-01", f.food, "100")
	other := testdb.NewUser(t, f.svc.Pool)
	res, err := f.svc.List(f.ctx, other, expenses.Query{})
	testdb.Require(t, err == nil && len(res.Items) == 0 && res.Totals.Count == 0 && len(res.Totals.ByCurrency) == 0, "other sees %+v %v", res, err)
	res, err = f.svc.List(f.ctx, other, expenses.Query{CategoryIDs: []uuid.UUID{f.food}})
	testdb.Require(t, err == nil && len(res.Items) == 0 && res.Totals.Count == 0, "other sees by cat %+v %v", res, err)
}

func TestList_InvalidParams(t *testing.T) {
	f := setup(t)
	bad := []expenses.Query{
		{From: "2026/01/01"},
		{To: "bad"},
		{From: "2026-03-02", To: "2026-03-01"},
		{Limit: 501},
		{Limit: -1},
	}
	for _, q := range bad {
		_, err := f.svc.List(f.ctx, f.uid, q)
		testdb.Require(t, err != nil, "query %+v should be invalid", q)
	}
	for _, s := range []string{"", "nocomma", "2026-13-01," + uuid.NewString(), "2026-03-01,not-uuid"} {
		_, err := expenses.ParseCursor(s)
		testdb.Require(t, err != nil, "cursor %q should be invalid", s)
	}
}

func TestHandler_InvalidParamsAndOK(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	get := func(query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/v1/expenses"+query, nil)
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := get("")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"items":[]`) &&
		strings.Contains(rec.Body.String(), `"totals"`), "ok = %d %s", rec.Code, rec.Body)
	for _, q := range []string{
		"?from=2026-1-1", "?to=xx", "?category_ids=abc", "?category_ids=" + uuid.NewString() + ",zzz",
		"?limit=0", "?limit=501", "?limit=abc", "?before=bad", "?direct=yes",
	} {
		rec := get(q)
		testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "invalid"), "%s = %d %s", q, rec.Code, rec.Body)
	}
	for q, field := range map[string]string{"?upcoming=yes": "upcoming", "?upcoming_to=bad": "upcoming_to"} {
		rec := get(q)
		testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"field":"`+field+`"`), "%s = %d %s", q, rec.Code, rec.Body)
	}
	rec = get("?category_ids=" + uuid.NewString() + "," + uuid.NewString() + "&limit=500")
	testdb.Require(t, rec.Code == http.StatusOK, "valid = %d %s", rec.Code, rec.Body)
}

// direct 只列出分類解析後就是所選分類本身的明細，不含其子類（「(未細分)」用）。
func TestList_Direct(t *testing.T) {
	f := setup(t)
	f.spend("2026-01-10", f.life, "200")
	f.spend("2026-01-11", f.food, "100")
	f.spend("2026-01-12", f.med, "50")
	res := f.list(expenses.Query{CategoryIDs: []uuid.UUID{f.life}, Direct: true})
	testdb.Require(t, eqStrings(amounts(res), []string{"200"}), "direct = %v", amounts(res))
	wantTotals(t, res, 1, "TWD:200")
	res = f.list(expenses.Query{CategoryIDs: []uuid.UUID{f.life}})
	testdb.Require(t, eqStrings(amounts(res), []string{"50", "100", "200"}), "all = %v", amounts(res))
}

func (f *fixture) usdSpend(on string, cat uuid.UUID, amount string) {
	f.t.Helper()
	lines := fmt.Sprintf(`{"expenses":[{"amount":%q,"currency":"USD","category_id":%q}]}`, amount, cat)
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: "general", OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "usd draft: %v", err)
	_, err = f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(f.t, err == nil, "confirm: %v", err)
}

// sort=amount：依台幣換算金額由高到低，同額依日期新到舊；缺匯率的排在最後，游標可跨過這個邊界。
func TestList_SortAmount(t *testing.T) {
	f := setup(t)
	_, err := (&market.Store{Pool: f.svc.Pool}).UpsertRates(f.ctx, []market.Rate{{Pair: "USDTWD", Date: "2026-11-04", Rate: decimal.RequireFromString("30"), Source: "test"}})
	testdb.Require(t, err == nil, "upsert rate: %v", err)
	f.spend("2026-11-06", f.food, "300")   // B
	f.spend("2026-11-05", f.food, "300")   // A
	f.usdSpend("2026-11-04", f.food, "10") // D：換算 300
	f.spend("2026-11-07", f.food, "50")    // C
	f.usdSpend("2026-11-02", f.food, "5")  // F：缺匯率
	f.usdSpend("2026-11-01", f.food, "5")  // E：缺匯率
	order := []string{"2026-11-06", "2026-11-05", "2026-11-04", "2026-11-07", "2026-11-02", "2026-11-01"}

	for _, limit := range []int{2, 3} {
		var got []string
		var pageSizes []int
		var before *expenses.AmountCursor
		for pages := 0; ; pages++ {
			testdb.Require(t, pages < 10, "too many pages")
			res := f.list(expenses.Query{Sort: "amount", Limit: limit, BeforeAmount: before})
			pageSizes = append(pageSizes, len(res.Items))
			for _, it := range res.Items {
				got = append(got, it.Date)
				switch it.Date {
				case "2026-11-01", "2026-11-02":
					testdb.Require(t, it.AmountTWD == nil, "%s amount_twd should be nil: %v", it.Date, it.AmountTWD)
				case "2026-11-04":
					testdb.Require(t, it.AmountTWD != nil && it.AmountTWD.Equal(decimal.NewFromInt(300)), "D amount_twd = %v", it.AmountTWD)
				}
			}
			if res.Next == "" {
				break
			}
			c, err := expenses.ParseAmountCursor(res.Next)
			testdb.Require(t, err == nil, "parse amount cursor %q: %v", res.Next, err)
			before = c
		}
		testdb.Require(t, eqStrings(got, order), "limit %d: got %v want %v", limit, got, order)
		testdb.Require(t, len(pageSizes) == 6/limit, "limit %d: pages %v", limit, pageSizes)
	}
}

func TestHandler_SortAmountParams(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	get := func(query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/v1/expenses"+query, nil)
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, q := range []string{"?sort=price", "?sort=amount&before=2026-11-01," + uuid.NewString(), "?sort=amount&before=x,2026-11-01," + uuid.NewString()} {
		rec := get(q)
		testdb.Require(t, rec.Code == http.StatusBadRequest, "%s = %d %s", q, rec.Code, rec.Body)
	}
	for _, q := range []string{"?sort=amount", "?sort=date", "?sort=amount&before=12.5,2026-11-01," + uuid.NewString(), "?sort=amount&before=-,2026-11-01," + uuid.NewString()} {
		rec := get(q)
		testdb.Require(t, rec.Code == http.StatusOK, "%s = %d %s", q, rec.Code, rec.Body)
	}
}

func TestList_TagsAndBudgetOverride(t *testing.T) {
	f := setup(t)
	mk := func(kind categories.Kind, name string) uuid.UUID {
		c, err := f.cat.Create(f.ctx, f.uid, categories.CreateInput{Kind: kind, Name: name})
		testdb.Require(t, err == nil, "create %s: %v", name, err)
		return c.ID
	}
	t1, t2 := mk(categories.KindTag, "出差"), mk(categories.KindTag, "報帳")
	bud := mk(categories.KindBudget, "餐費")
	lines := fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":%q,"tag_ids":[%q,%q],"budget_override_id":%q},{"amount":"50","category_id":%q}]}`,
		f.food, t1, t2, bud, f.food)
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{Kind: "general", OccurredOn: "2026-11-01",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)}})
	testdb.Require(t, err == nil, "draft: %v", err)
	_, err = f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)

	res := f.list(expenses.Query{})
	testdb.Require(t, len(res.Items) == 2, "items: %d", len(res.Items))
	var tagged, plain expenses.Item
	for _, it := range res.Items {
		if it.Amount.Equal(decimal.NewFromInt(100)) {
			tagged = it
		} else {
			plain = it
		}
	}
	got := map[uuid.UUID]bool{}
	for _, id := range tagged.TagIDs {
		got[id] = true
	}
	testdb.Require(t, len(tagged.TagIDs) == 2 && got[t1] && got[t2], "tag_ids: %v", tagged.TagIDs)
	testdb.Require(t, tagged.BudgetOverrideID != nil && *tagged.BudgetOverrideID == bud, "budget_override_id: %v", tagged.BudgetOverrideID)
	testdb.Require(t, plain.BudgetOverrideID == nil, "plain budget_override_id: %v", plain.BudgetOverrideID)
	b, _ := json.Marshal(plain)
	testdb.Require(t, strings.Contains(string(b), `"tag_ids":[]`), "plain json: %s", b)
}

// 修改提案移除的標籤（作廢列）不出現在列表；標籤依原本順序回傳。
func TestList_TagIDsExcludeRemovedAndKeepOrder(t *testing.T) {
	f := setup(t)
	mk := func(name string) uuid.UUID {
		c, err := f.cat.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindTag, Name: name})
		testdb.Require(t, err == nil, "create %s: %v", name, err)
		return c.ID
	}
	a, b, c := mk("甲"), mk("乙"), mk("丙")
	lines := fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":%q,"tag_ids":[%q,%q,%q]}]}`, f.food, c, a, b)
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{Kind: "general", OccurredOn: "2026-11-01",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)}})
	testdb.Require(t, err == nil, "draft: %v", err)
	_, err = f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	line := f.list(expenses.Query{}).Items[0]
	testdb.Require(t, len(line.TagIDs) == 3 && line.TagIDs[0] == c && line.TagIDs[1] == a && line.TagIDs[2] == b, "order: %v", line.TagIDs)

	am, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{Kind: "amendment", OccurredOn: "2026-11-02",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(fmt.Sprintf(
			`{"amendments":[{"target":"expense_line","target_id":%q,"action":"update","set":{"tag_ids":[%q,%q]}}]}`, line.LineID, b, c))}})
	testdb.Require(t, err == nil, "amendment: %v", err)
	_, err = f.ev.Confirm(f.ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm amendment: %v", err)
	got := f.list(expenses.Query{}).Items[0].TagIDs
	testdb.Require(t, len(got) == 2 && got[0] == b && got[1] == c, "after amendment: %v", got)
}

// voidLine 直接把指定金額的明細標為作廢。
func (f *fixture) voidLine(amount string) {
	f.t.Helper()
	err := db.WithUserTx(f.ctx, f.svc.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE finance.expense_lines SET voided_at = now() WHERE amount = $1::numeric`, amount)
		return err
	})
	testdb.Require(f.t, err == nil, "void: %v", err)
}

// upItems 把預排列轉成 "日期:金額:狀態"；Upcoming 為 nil 時回傳空切片。
func upItems(res expenses.Result) []string {
	out := []string{}
	if res.Upcoming == nil {
		return out
	}
	for _, it := range *res.Upcoming {
		out = append(out, it.Date+":"+it.Amount.String()+":"+it.Status)
	}
	return out
}

// upcomingFixture 建立（今天為 2026-12-01）：已確認今天 100、已確認 12-05 200（醫療，商家「藥局」）、
// 草稿 12-03 300（伙食，品項「藥品」，帶一個標籤）、已捨棄草稿 12-04、已作廢明細 12-06；回傳標籤 ID。
func upcomingFixture(f *fixture) uuid.UUID {
	f.t.Helper()
	tag, err := f.cat.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindTag, Name: "出差"})
	testdb.Require(f.t, err == nil, "tag: %v", err)
	f.spend("2026-12-01", f.food, "100")
	f.spend("2026-12-05", f.med, "200", spec{merchant: "藥局"})
	lines := fmt.Sprintf(`{"expenses":[{"amount":"300","category_id":%q,"item":"藥品","tag_ids":[%q]}]}`, f.food, tag.ID)
	_, err = f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{Kind: "general", OccurredOn: "2026-12-03",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)}})
	testdb.Require(f.t, err == nil, "draft: %v", err)
	d := f.draft(f.uid, "2026-12-04", f.food, "400", spec{})
	testdb.Require(f.t, f.ev.Discard(f.ctx, f.uid, d.ID) == nil, "discard")
	f.spend("2026-12-06", f.food, "500")
	f.voidLine("500")
	return tag.ID
}

func TestList_Upcoming(t *testing.T) {
	f := setup(t)
	tag := upcomingFixture(f)
	res := f.list(expenses.Query{From: "2026-12-01", To: "2026-12-01", Upcoming: upcoming.Params{Mode: upcoming.With}})
	testdb.Require(t, eqStrings(amounts(res), []string{"100"}) && res.Items[0].Status == "confirmed", "items = %+v", res.Items)
	wantTotals(t, res, 1, "TWD:100")
	got := upItems(res)
	testdb.Require(t, eqStrings(got, []string{"2026-12-05:200:confirmed", "2026-12-03:300:draft"}), "upcoming = %v", got)
	d := (*res.Upcoming)[1]
	testdb.Require(t, len(d.TagIDs) == 1 && d.TagIDs[0] == tag && d.CategoryName == "伙食" && d.ParentName == "生活" &&
		d.SourceType != "" && d.AmountTWD != nil && d.AmountTWD.Equal(decimal.NewFromInt(300)), "draft item %+v", d)
}

func TestList_UpcomingFilters(t *testing.T) {
	f := setup(t)
	upcomingFixture(f)
	with := upcoming.Params{Mode: upcoming.With}
	// Q 作用在預排；From、To 不作用
	got := upItems(f.list(expenses.Query{From: "2026-01-01", To: "2026-01-31", Q: "藥", Upcoming: with}))
	testdb.Require(t, eqStrings(got, []string{"2026-12-05:200:confirmed", "2026-12-03:300:draft"}), "q = %v", got)
	// Q 與分類同時作用
	got = upItems(f.list(expenses.Query{Q: "藥", CategoryIDs: []uuid.UUID{f.med}, Upcoming: with}))
	testdb.Require(t, eqStrings(got, []string{"2026-12-05:200:confirmed"}), "q+cat = %v", got)
	got = upItems(f.list(expenses.Query{Upcoming: upcoming.Params{Mode: upcoming.With, To: "2026-12-04"}}))
	testdb.Require(t, eqStrings(got, []string{"2026-12-03:300:draft"}), "to = %v", got)
	got = upItems(f.list(expenses.Query{Upcoming: upcoming.Params{Mode: upcoming.With, From: "2026-12-04"}}))
	testdb.Require(t, eqStrings(got, []string{"2026-12-05:200:confirmed"}), "from = %v", got)
	// 上限早於明天：不查詢，但仍回傳空陣列
	res := f.list(expenses.Query{Upcoming: upcoming.Params{Mode: upcoming.With, To: "2026-12-01"}})
	testdb.Require(t, res.Upcoming != nil && len(*res.Upcoming) == 0, "empty bounds = %v", upItems(res))
}

func TestList_UpcomingOnly(t *testing.T) {
	f := setup(t)
	upcomingFixture(f)
	res := f.list(expenses.Query{Upcoming: upcoming.Params{Mode: upcoming.Only}})
	testdb.Require(t, len(res.Items) == 0 && res.Totals.Count == 0 && len(res.Totals.ByCurrency) == 0 && res.Next == "", "only = %+v", res)
	testdb.Require(t, len(upItems(res)) == 2, "upcoming = %v", upItems(res))
	b, _ := json.Marshal(res)
	testdb.Require(t, strings.Contains(string(b), `"items":[]`) && strings.Contains(string(b), `"by_currency":[]`), "json = %s", b)
}

func TestList_UpcomingSkippedOnLaterPages(t *testing.T) {
	f := setup(t)
	upcomingFixture(f)
	with := upcoming.Params{Mode: upcoming.With}
	for _, q := range []expenses.Query{
		{Before: &expenses.Cursor{Date: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), ID: uuid.New()}, Upcoming: with},
		{Sort: "amount", Upcoming: with},
		{},
	} {
		res := f.list(q)
		testdb.Require(t, res.Upcoming == nil, "%+v: upcoming = %v", q, upItems(res))
		b, _ := json.Marshal(res)
		testdb.Require(t, !strings.Contains(string(b), `"upcoming"`), "json = %s", b)
	}
	// 有開啟但上限早於明天時序列化為 []
	b, _ := json.Marshal(f.list(expenses.Query{Upcoming: upcoming.Params{Mode: upcoming.Only, To: "2026-11-30"}}))
	testdb.Require(t, strings.Contains(string(b), `"upcoming":[]`), "json = %s", b)
}

func TestList_UpcomingCurrency(t *testing.T) {
	f := setup(t)
	f.spend("2026-12-01", f.food, "100")
	f.usdSpend("2026-12-10", f.trav, "12.5")
	res := f.list(expenses.Query{To: "2026-12-01", Upcoming: upcoming.Params{Mode: upcoming.With}})
	wantTotals(t, res, 1, "TWD:100")
	got := []string{}
	for _, it := range *res.Upcoming {
		got = append(got, it.Currency+":"+it.Amount.String())
	}
	testdb.Require(t, eqStrings(got, []string{"USD:12.5"}), "upcoming = %v", got)
}

// Direct 也作用在預排列：選大類時只列直接記在大類上的明細，不含子類。
func TestList_UpcomingDirect(t *testing.T) {
	f := setup(t)
	upcomingFixture(f) // 12-05 醫療 200、12-03 伙食草稿 300，都是「生活」的子類
	f.spend("2026-12-07", f.life, "700")
	with := upcoming.Params{Mode: upcoming.With}
	got := upItems(f.list(expenses.Query{CategoryIDs: []uuid.UUID{f.life}, Direct: true, Upcoming: with}))
	testdb.Require(t, eqStrings(got, []string{"2026-12-07:700:confirmed"}), "direct = %v", got)
	got = upItems(f.list(expenses.Query{CategoryIDs: []uuid.UUID{f.life}, Upcoming: with}))
	testdb.Require(t, eqStrings(got, []string{"2026-12-07:700:confirmed", "2026-12-05:200:confirmed", "2026-12-03:300:draft"}), "with children = %v", got)
}

// Only 完全忽略 From、To：格式錯誤或先後顛倒都不回錯誤。
func TestList_UpcomingOnlyIgnoresFromTo(t *testing.T) {
	f := setup(t)
	upcomingFixture(f)
	for _, q := range []expenses.Query{
		{From: "bad", Upcoming: upcoming.Params{Mode: upcoming.Only}},
		{From: "2026-12-31", To: "2026-01-01", Upcoming: upcoming.Params{Mode: upcoming.Only}},
	} {
		res, err := f.svc.List(f.ctx, f.uid, q)
		testdb.Require(t, err == nil && len(upItems(res)) == 2, "%+v: err=%v upcoming=%v", q, err, upItems(res))
	}
}
