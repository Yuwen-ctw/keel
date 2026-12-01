package incomes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/auth/authtest"
	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/accounts"
	"keel/internal/finance/categories"
	"keel/internal/finance/incomes"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/platform/upcoming"
	"keel/internal/server"
)

type fixture struct {
	t      *testing.T
	ctx    context.Context
	ev     *events.Service
	cat    *categories.Service
	svc    *incomes.Service
	uid    uuid.UUID
	salary uuid.UUID
	bonus  uuid.UUID
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	f := &fixture{
		t: t, ctx: context.Background(),
		ev:  &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}},
		cat: &categories.Service{Pool: pool},
		svc: &incomes.Service{Pool: pool, Now: func() time.Time {
			return time.Date(2026, 12, 1, 12, 0, 0, 0, time.FixedZone("Asia/Taipei", 8*3600))
		}},
		uid: testdb.NewUser(t, pool),
	}
	f.salary = f.category("薪資")
	f.bonus = f.category("獎金")
	return f
}

func (f *fixture) category(name string) uuid.UUID {
	f.t.Helper()
	c, err := f.cat.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindIncome, Name: name})
	testdb.Require(f.t, err == nil, "create category %s: %v", name, err)
	return c.ID
}

func (f *fixture) account(name string, typ accounts.Type) uuid.UUID {
	f.t.Helper()
	var mode *string
	if typ == accounts.TypeBrokerage {
		m := accounts.BasketHoldings
		mode = &m
	}
	a, err := (&accounts.Service{Pool: f.svc.Pool}).Create(f.ctx, f.uid, accounts.Account{Name: name, Type: typ, Currency: "TWD", BasketMode: mode})
	testdb.Require(f.t, err == nil, "create account: %v", err)
	return a.ID
}

// earn 建立一筆收入事件；confirm 為 false 時留在草稿。extra 是 income line 的其他欄位（JSON 片段）。
func (f *fixture) earn(on string, cat uuid.UUID, amount, extra string, confirm bool) events.Event {
	f.t.Helper()
	line := fmt.Sprintf(`{"amount":%q,"category_id":%q%s}`, amount, cat, extra)
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: "general", OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(`{"incomes":[` + line + `]}`)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	if confirm {
		ev, err = f.ev.Confirm(f.ctx, f.uid, ev.ID)
		testdb.Require(f.t, err == nil, "confirm: %v", err)
	}
	return ev
}

func (f *fixture) list(q incomes.Query) incomes.Result {
	f.t.Helper()
	res, err := f.svc.List(f.ctx, f.uid, q)
	testdb.Require(f.t, err == nil, "list: %v", err)
	return res
}

func amounts(res incomes.Result) []string {
	out := []string{}
	for _, it := range res.Items {
		out = append(out, it.Amount.String())
	}
	return out
}

func TestList_PostedOnlyNewestFirstWithTotals(t *testing.T) {
	f := setup(t)
	f.earn("2026-10-05", f.salary, "70000", "", true)
	f.earn("2026-11-05", f.salary, "72000", `,"note":"十一月"`, true)
	f.earn("2026-11-06", f.bonus, "999", "", false) // 草稿不列入
	voided := f.earn("2026-11-07", f.bonus, "5", "", true)
	testdb.Require(t, db.WithUserTx(f.ctx, f.svc.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE finance.income_lines SET voided_at = now() WHERE event_id = $1`, voided.ID)
		return err
	}) == nil, "void")
	res := f.list(incomes.Query{})
	testdb.Require(t, slices.Equal(amounts(res), []string{"72000", "70000"}), "amounts %v", amounts(res))
	testdb.Require(t, res.Totals.Count == 2 && len(res.Totals.ByCurrency) == 1 && res.Totals.ByCurrency[0].Currency == "TWD" &&
		res.Totals.ByCurrency[0].Amount.String() == "142000", "totals %+v", res.Totals)
	it := res.Items[0]
	testdb.Require(t, it.Date == "2026-11-05" && it.CategoryName == "薪資" && it.Note == "十一月" && it.SourceType != "", "item %+v", it)
}

func TestList_FiltersPeriodCategoryAndKeyword(t *testing.T) {
	f := setup(t)
	f.earn("2026-09-05", f.salary, "1", "", true)
	f.earn("2026-10-05", f.salary, "2", `,"note":"加班費"`, true)
	f.earn("2026-10-20", f.bonus, "3", "", true)
	res := f.list(incomes.Query{From: "2026-10-01", To: "2026-10-31"})
	testdb.Require(t, slices.Equal(amounts(res), []string{"3", "2"}), "period %v", amounts(res))
	res = f.list(incomes.Query{CategoryIDs: []uuid.UUID{f.bonus}})
	testdb.Require(t, slices.Equal(amounts(res), []string{"3"}), "category %v", amounts(res))
	res = f.list(incomes.Query{Q: "加班"})
	testdb.Require(t, slices.Equal(amounts(res), []string{"2"}) && res.Totals.Count == 1, "keyword %v", amounts(res))
}

func TestList_ShowsAccounts(t *testing.T) {
	f := setup(t)
	bank := f.account("國泰銀行", accounts.TypeCash)
	broker := f.account("台股證券", accounts.TypeBrokerage)
	div := f.category("股利")
	f.earn("2026-10-05", f.salary, "100", fmt.Sprintf(`,"account_id":%q`, bank), true)
	f.earn("2026-10-06", div, "50", fmt.Sprintf(`,"basket_account_id":%q`, broker), true)
	f.earn("2026-10-07", f.bonus, "10", "", true)
	res := f.list(incomes.Query{})
	byAmt := map[string]incomes.Item{}
	for _, it := range res.Items {
		byAmt[it.Amount.String()] = it
	}
	testdb.Require(t, byAmt["100"].AccountName == "國泰銀行" && byAmt["100"].BasketAccountName == "", "salary %+v", byAmt["100"])
	testdb.Require(t, byAmt["50"].BasketAccountName == "台股證券" && byAmt["50"].AccountName == "", "dividend %+v", byAmt["50"])
	testdb.Require(t, byAmt["10"].AccountName == "" && byAmt["10"].BasketAccountName == "", "bonus %+v", byAmt["10"])
}

func TestList_CurrencyAndTotalsByCurrency(t *testing.T) {
	f := setup(t)
	usd, err := (&accounts.Service{Pool: f.svc.Pool}).Create(f.ctx, f.uid, accounts.Account{Name: "美元帳戶", Type: accounts.TypeCash, Currency: "USD"})
	testdb.Require(t, err == nil, "usd account: %v", err)
	f.earn("2026-10-05", f.salary, "70000", "", true)
	f.earn("2026-10-06", f.bonus, "100.5", fmt.Sprintf(`,"account_id":%q`, usd.ID), true) // 幣別沿用帳戶
	f.earn("2026-10-07", f.bonus, "20", fmt.Sprintf(`,"account_id":%q`, usd.ID), true)
	res := f.list(incomes.Query{})
	cur := []string{}
	for _, it := range res.Items {
		cur = append(cur, it.Currency+":"+it.Amount.String())
	}
	testdb.Require(t, slices.Equal(cur, []string{"USD:20", "USD:100.5", "TWD:70000"}), "items %v", cur)
	bc := res.Totals.ByCurrency
	testdb.Require(t, res.Totals.Count == 3 && len(bc) == 2 && bc[0].Currency == "TWD" && bc[0].Amount.String() == "70000" &&
		bc[1].Currency == "USD" && bc[1].Amount.String() == "120.5", "totals %+v", res.Totals)
	only := f.list(incomes.Query{CategoryIDs: []uuid.UUID{f.bonus}})
	testdb.Require(t, len(only.Totals.ByCurrency) == 1 && only.Totals.ByCurrency[0].Currency == "USD", "only usd %+v", only.Totals)
}

func TestList_FollowsMergedCategory(t *testing.T) {
	f := setup(t)
	f.earn("2026-10-05", f.bonus, "3", "", true)
	_, err := f.cat.Merge(f.ctx, f.uid, f.bonus, f.salary)
	testdb.Require(t, err == nil, "merge: %v", err)
	res := f.list(incomes.Query{CategoryIDs: []uuid.UUID{f.salary}})
	testdb.Require(t, len(res.Items) == 1 && res.Items[0].CategoryName == "薪資", "items %+v", res.Items)
}

func TestList_Pagination(t *testing.T) {
	f := setup(t)
	for i := 1; i <= 3; i++ {
		f.earn("2026-10-05", f.salary, fmt.Sprint(i), "", true) // 同一天，游標靠 line id 打破平手
	}
	first := f.list(incomes.Query{Limit: 2})
	testdb.Require(t, len(first.Items) == 2 && first.Next != "" && first.Totals.Count == 3, "first %+v", first)
	c, err := incomes.ParseCursor(first.Next)
	testdb.Require(t, err == nil, "cursor: %v", err)
	second := f.list(incomes.Query{Limit: 2, Before: c})
	testdb.Require(t, len(second.Items) == 1 && second.Next == "", "second %+v", second)
	seen := map[string]bool{}
	for _, it := range append(first.Items, second.Items...) {
		seen[it.LineID.String()] = true
	}
	testdb.Require(t, len(seen) == 3, "pages overlap: %v", seen)
}

func TestList_InvalidInput(t *testing.T) {
	f := setup(t)
	for _, tc := range []struct {
		q     incomes.Query
		field string
	}{
		{incomes.Query{From: "2026-02-30"}, "from"},
		{incomes.Query{To: "x"}, "to"},
		{incomes.Query{From: "2026-11-02", To: "2026-11-01"}, "from"},
		{incomes.Query{Limit: 501}, "limit"},
	} {
		_, err := f.svc.List(f.ctx, f.uid, tc.q)
		ae, ok := err.(*apperr.Error)
		testdb.Require(t, ok && ae.Code == "invalid" && ae.Field == tc.field, "%+v: %v", tc.q, err)
	}
}

func TestHandler(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := get("/v1/incomes?from=2026-01-01&to=2026-12-31&limit=10")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"items":[]`) && strings.Contains(rec.Body.String(), `"totals"`), "ok = %d %s", rec.Code, rec.Body)
	for _, p := range []string{"/v1/incomes?category_ids=nope", "/v1/incomes?limit=0", "/v1/incomes?before=bad"} {
		rec := get(p)
		testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"invalid"`), "%s = %d %s", p, rec.Code, rec.Body)
	}
	for p, field := range map[string]string{"/v1/incomes?upcoming=yes": "upcoming", "/v1/incomes?upcoming_to=bad": "upcoming_to"} {
		rec := get(p)
		testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"field":"`+field+`"`), "%s = %d %s", p, rec.Code, rec.Body)
	}
}

func TestList_AccountIDs(t *testing.T) {
	f := setup(t)
	bank := f.account("國泰銀行", accounts.TypeCash)
	broker := f.account("台股證券", accounts.TypeBrokerage)
	div := f.category("股利")
	f.earn("2026-10-05", f.salary, "100", fmt.Sprintf(`,"account_id":%q`, bank), true)
	f.earn("2026-10-06", div, "50", fmt.Sprintf(`,"basket_account_id":%q`, broker), true)
	res := f.list(incomes.Query{})
	byAmt := map[string]incomes.Item{}
	for _, it := range res.Items {
		byAmt[it.Amount.String()] = it
	}
	s, d := byAmt["100"], byAmt["50"]
	testdb.Require(t, s.AccountID != nil && *s.AccountID == bank && s.BasketAccountID == nil, "salary %+v", s)
	testdb.Require(t, d.BasketAccountID != nil && *d.BasketAccountID == broker && d.AccountID == nil, "dividend %+v", d)
}

// upItems 把預排列轉成 "日期:金額:狀態"；Upcoming 為 nil 時回傳空切片。
func upItems(res incomes.Result) []string {
	out := []string{}
	if res.Upcoming == nil {
		return out
	}
	for _, it := range *res.Upcoming {
		out = append(out, it.Date+":"+it.Amount.String()+":"+it.Status)
	}
	return out
}

// upcomingFixture 建立（今天為 2026-12-01）：已確認今天 100、已確認 12-05 200、草稿 12-03 300（帶入帳帳戶）、
// 已捨棄草稿 12-04、已作廢明細 12-06；回傳帳戶 ID。
func upcomingFixture(f *fixture) uuid.UUID {
	f.t.Helper()
	bank := f.account("國泰銀行", accounts.TypeCash)
	f.earn("2026-12-01", f.salary, "100", "", true)
	f.earn("2026-12-05", f.bonus, "200", "", true)
	f.earn("2026-12-03", f.salary, "300", fmt.Sprintf(`,"account_id":%q`, bank), false)
	d := f.earn("2026-12-04", f.salary, "400", "", false)
	testdb.Require(f.t, f.ev.Discard(f.ctx, f.uid, d.ID) == nil, "discard")
	voided := f.earn("2026-12-06", f.salary, "500", "", true)
	testdb.Require(f.t, db.WithUserTx(f.ctx, f.svc.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE finance.income_lines SET voided_at = now() WHERE event_id = $1`, voided.ID)
		return err
	}) == nil, "void")
	return bank
}

func TestList_Upcoming(t *testing.T) {
	f := setup(t)
	bank := upcomingFixture(f)
	res := f.list(incomes.Query{From: "2026-12-01", To: "2026-12-01", Upcoming: upcoming.Params{Mode: upcoming.With}})
	testdb.Require(t, slices.Equal(amounts(res), []string{"100"}) && res.Items[0].Status == "confirmed", "items = %+v", res.Items)
	testdb.Require(t, res.Totals.Count == 1 && len(res.Totals.ByCurrency) == 1 && res.Totals.ByCurrency[0].Amount.String() == "100", "totals %+v", res.Totals)
	got := upItems(res)
	testdb.Require(t, slices.Equal(got, []string{"2026-12-05:200:confirmed", "2026-12-03:300:draft"}), "upcoming = %v", got)
	d := (*res.Upcoming)[1]
	testdb.Require(t, d.CategoryName == "薪資" && d.AccountName == "國泰銀行" && d.AccountID != nil && *d.AccountID == bank && d.SourceType != "", "draft item %+v", d)
	// 分類與上限照常作用；上限早於明天時回傳空陣列
	got = upItems(f.list(incomes.Query{CategoryIDs: []uuid.UUID{f.salary}, Upcoming: upcoming.Params{Mode: upcoming.With, To: "2026-12-04"}}))
	testdb.Require(t, slices.Equal(got, []string{"2026-12-03:300:draft"}), "filtered = %v", got)
	empty := f.list(incomes.Query{Upcoming: upcoming.Params{Mode: upcoming.With, To: "2026-12-01"}})
	testdb.Require(t, empty.Upcoming != nil && len(*empty.Upcoming) == 0, "empty bounds = %v", upItems(empty))
}

func TestList_UpcomingOnly(t *testing.T) {
	f := setup(t)
	upcomingFixture(f)
	res := f.list(incomes.Query{Upcoming: upcoming.Params{Mode: upcoming.Only}})
	testdb.Require(t, len(res.Items) == 0 && res.Totals.Count == 0 && len(res.Totals.ByCurrency) == 0 && res.Next == "", "only = %+v", res)
	testdb.Require(t, len(upItems(res)) == 2, "upcoming = %v", upItems(res))
	b, _ := json.Marshal(res)
	testdb.Require(t, strings.Contains(string(b), `"items":[]`) && strings.Contains(string(b), `"by_currency":[]`), "json = %s", b)
}

func TestList_UpcomingSkippedOnLaterPages(t *testing.T) {
	f := setup(t)
	upcomingFixture(f)
	for _, q := range []incomes.Query{
		{Before: &incomes.Cursor{Date: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), ID: uuid.New()}, Upcoming: upcoming.Params{Mode: upcoming.With}},
		{},
	} {
		res := f.list(q)
		testdb.Require(t, res.Upcoming == nil, "%+v: upcoming = %v", q, upItems(res))
		b, _ := json.Marshal(res)
		testdb.Require(t, !strings.Contains(string(b), `"upcoming"`), "json = %s", b)
	}
	b, _ := json.Marshal(f.list(incomes.Query{Upcoming: upcoming.Params{Mode: upcoming.Only, To: "2026-11-30"}}))
	testdb.Require(t, strings.Contains(string(b), `"upcoming":[]`), "json = %s", b)
}

// Q 也作用在預排列。
func TestList_UpcomingQ(t *testing.T) {
	f := setup(t)
	upcomingFixture(f)
	f.earn("2026-12-07", f.bonus, "700", `,"note":"年終獎金"`, false)
	got := upItems(f.list(incomes.Query{Q: "年終", Upcoming: upcoming.Params{Mode: upcoming.With}}))
	testdb.Require(t, slices.Equal(got, []string{"2026-12-07:700:draft"}), "q = %v", got)
}

// Only 完全忽略 From、To：格式錯誤或先後顛倒都不回錯誤。
func TestList_UpcomingOnlyIgnoresFromTo(t *testing.T) {
	f := setup(t)
	upcomingFixture(f)
	for _, q := range []incomes.Query{
		{From: "bad", Upcoming: upcoming.Params{Mode: upcoming.Only}},
		{From: "2026-12-31", To: "2026-01-01", Upcoming: upcoming.Params{Mode: upcoming.Only}},
	} {
		res, err := f.svc.List(f.ctx, f.uid, q)
		testdb.Require(t, err == nil && len(upItems(res)) == 2, "%+v: err=%v upcoming=%v", q, err, upItems(res))
	}
}
