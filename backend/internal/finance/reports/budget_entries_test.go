package reports_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/jackc/pgx/v5"

	"keel/internal/auth/authtest"
	"keel/internal/core/events"
	"keel/internal/finance/categories"
	"keel/internal/finance/reports"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func (f *fixture) budgetRow(asOf, month, name string) reports.BudgetBalance {
	f.t.Helper()
	got, err := f.rep.BudgetBalancesPeriod(f.ctx, f.uid, asOf, month, "")
	testdb.Require(f.t, err == nil, "budgets: %v", err)
	for _, b := range got.Budgets {
		if b.Name == name {
			return b
		}
	}
	f.t.Fatalf("budget %s not found", name)
	return reports.BudgetBalance{}
}

func TestBudgets_MonthInOut(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindBudget, "投資儲蓄", nil)
	other := f.category(categories.KindBudget, "娛樂", nil)
	f.salary("2026-10-05", "1000", entry(b, "1000", "allocation"))
	f.confirmLines("general", "2026-10-20", `{"budget_entries":[`+entry(b, "-300", "withdrawal")+`]}`)
	f.salary("2026-11-05", "500", entry(b, "500", "allocation"))
	f.confirmLines("general", "2026-11-10", `{"budget_entries":[`+entry(b, "-200", "move")+`,`+entry(other, "200", "move")+`]}`)
	f.confirmLines("general", "2026-11-12", `{"budget_entries":[`+entry(b, "-50", "withdrawal")+`]}`)
	f.draftLines("2026-11-13", `{"budget_entries":[`+entry(b, "9999", "move")+`]}`) // 草稿不計

	oct := f.budgetRow("2026-11-30", "2026-10", "投資儲蓄")
	testdb.Require(t, oct.PeriodIn.String() == "1000" && oct.PeriodOut.String() == "300" && oct.Balance.String() == "950", "oct %+v", oct)
	nov := f.budgetRow("2026-11-30", "2026-11", "投資儲蓄")
	testdb.Require(t, nov.PeriodIn.String() == "500" && nov.PeriodOut.String() == "250", "nov %+v", nov)
	// month 預設為 as_of 所在月
	def := f.budgetRow("2026-11-30", "", "投資儲蓄")
	testdb.Require(t, def.PeriodIn.String() == "500" && def.PeriodOut.String() == "250", "default %+v", def)
	empty := f.budgetRow("2026-11-30", "2026-09", "投資儲蓄")
	testdb.Require(t, empty.PeriodIn.String() == "0" && empty.PeriodOut.String() == "0", "empty %+v", empty)

	_, err := f.rep.BudgetBalancesPeriod(f.ctx, f.uid, "2026-11-30", "2026-13", "")
	ae, ok := err.(*apperr.Error)
	testdb.Require(t, ok && ae.Code == "invalid", "bad month %v", err)
}

func TestBudgets_MonthInOutStopsAtAsOf(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindBudget, "投資儲蓄", nil)
	usd := f.usdBudget("美金預算")
	f.salary("2026-10-05", "70", entry(b, "70", "allocation"))
	f.salary("2026-11-10", "500", entry(b, "500", "allocation"))
	f.confirmLines("general", "2026-11-20", `{"budget_entries":[`+entry(b, "-200", "withdrawal")+`]}`)
	f.salary("2026-12-05", "40", entry(b, "40", "allocation"))
	f.confirmLines("general", "2026-11-25", `{"budget_entries":[`+entry(usd, "30", "allocation")+`]}`)

	mid := f.budgetRow("2026-11-15", "", "投資儲蓄")
	testdb.Require(t, mid.PeriodIn.String() == "500" && mid.PeriodOut.String() == "0", "mid %+v", mid)
	midUSD := f.budgetRow("2026-11-15", "", "美金預算")
	testdb.Require(t, midUSD.PeriodIn.String() == "0", "usd %+v", midUSD)
	day := f.budgetRow("2026-11-20", "", "投資儲蓄")
	testdb.Require(t, day.PeriodOut.String() == "200", "day %+v", day)
	past := f.budgetRow("2026-11-15", "2026-10", "投資儲蓄")
	testdb.Require(t, past.PeriodIn.String() == "70" && past.PeriodOut.String() == "0", "past %+v", past)
	next := f.budgetRow("2026-11-15", "2026-12", "投資儲蓄")
	testdb.Require(t, next.PeriodIn.String() == "0" && next.PeriodOut.String() == "0", "next %+v", next)
	nextUSD := f.budgetRow("2026-11-15", "2026-12", "美金預算")
	testdb.Require(t, nextUSD.PeriodIn.String() == "0", "next usd %+v", nextUSD)
}

func TestBudgetEntries_RunningBalance(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindBudget, "投資儲蓄", nil)
	f.salary("2026-10-05", "1000", entry(b, "1000", "allocation"))
	f.confirmLines("general", "2026-10-20", `{"budget_entries":[`+entry(b, "-300", "withdrawal")+`]}`)
	f.salary("2026-11-05", "500", entry(b, "500", "allocation"))
	f.confirmLines("general", "2026-11-10", `{"budget_entries":[`+entry(b, "-50", "withdrawal")+`]}`)

	res, err := f.rep.BudgetEntries(f.ctx, f.uid, b, "", "")
	testdb.Require(t, err == nil, "entries: %v", err)
	testdb.Require(t, res.Opening.String() == "0" && len(res.Items) == 4, "res %+v", res)
	testdb.Require(t, res.Budget.ID == b && res.Budget.Name == "投資儲蓄" && res.Budget.Balance.String() == "1150", "budget %+v", res.Budget)
	top := res.Items[0]
	testdb.Require(t, top.Date == "2026-11-10" && top.Amount.String() == "-50" && top.BalanceAfter.String() == "1150" && top.Kind == "withdrawal" && top.Expense == nil, "top %+v", top)
	want := []string{"1150", "1200", "700", "1000"}
	for i, it := range res.Items {
		testdb.Require(t, it.BalanceAfter.String() == want[i], "item %d %+v", i, it)
	}
	list := f.budgetRow("2026-12-31", "", "投資儲蓄")
	testdb.Require(t, top.BalanceAfter.Equal(list.Balance), "top %s list %s", top.BalanceAfter, list.Balance)

	part, err := f.rep.BudgetEntries(f.ctx, f.uid, b, "2026-11-01", "")
	testdb.Require(t, err == nil, "entries: %v", err)
	testdb.Require(t, part.Opening.String() == "700" && len(part.Items) == 2 && part.Items[0].BalanceAfter.String() == "1150" && part.Items[1].BalanceAfter.String() == "1200", "part %+v", part)

	ranged, err := f.rep.BudgetEntries(f.ctx, f.uid, b, "2026-10-10", "2026-10-31")
	testdb.Require(t, err == nil, "entries: %v", err)
	testdb.Require(t, ranged.Opening.String() == "1000" && len(ranged.Items) == 1 && ranged.Items[0].BalanceAfter.String() == "700", "ranged %+v", ranged)
	testdb.Require(t, ranged.Budget.Balance.String() == "1150", "budget balance is overall: %+v", ranged.Budget)

	_, err = f.rep.BudgetEntries(f.ctx, f.uid, b, "bad", "")
	ae, ok := err.(*apperr.Error)
	testdb.Require(t, ok && ae.Code == "invalid", "bad from %v", err)
}

func TestBudgetEntries_MergedCategoryCounts(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindBudget, "甲", nil)
	b := f.category(categories.KindBudget, "乙", nil)
	f.salary("2026-10-05", "30", entry(a, "10", "allocation"), entry(b, "20", "allocation"))
	_, err := f.cat.Merge(f.ctx, f.uid, a, b)
	testdb.Require(t, err == nil, "merge: %v", err)
	res, err := f.rep.BudgetEntries(f.ctx, f.uid, b, "", "")
	testdb.Require(t, err == nil && len(res.Items) == 2 && res.Budget.Balance.String() == "30", "res %+v %v", res, err)
}

func TestBudgetEntries_ExpenseLink(t *testing.T) {
	f := setup(t)
	_, err := f.rules.Create(f.ctx, f.uid, f.food, f.bdgt, "2026-01-01")
	testdb.Require(t, err == nil, "rule: %v", err)
	f.salary("2026-11-01", "1000", entry(f.bdgt, "1000", "allocation"))
	f.confirmLines("general", "2026-11-02", `{"expenses":[{"amount":"120","category_id":"`+f.food.String()+`","merchant":"全聯","item":"午餐"}]}`)

	res, err := f.rep.BudgetEntries(f.ctx, f.uid, f.bdgt, "", "")
	testdb.Require(t, err == nil && len(res.Items) == 2, "res %+v %v", res, err)
	ded := res.Items[0]
	testdb.Require(t, ded.Kind == "auto_deduction" && ded.Amount.String() == "-120" && ded.BalanceAfter.String() == "880", "ded %+v", ded)
	testdb.Require(t, ded.Expense != nil && ded.Expense.Item == "午餐" && ded.Expense.Merchant == "全聯" && ded.Expense.CategoryName == "伙食", "expense %+v", ded.Expense)
	testdb.Require(t, res.Items[1].Expense == nil, "allocation has no expense")
}

func TestBudgetEntries_Currency(t *testing.T) {
	f := setup(t)
	usd := f.usdBudget("美元旅費")
	f.confirmLines("general", "2026-11-02", fmt.Sprintf(`{"expenses":[{"amount":"12.5","currency":"USD","category_id":"%s","budget_override_id":"%s"}]}`, f.food, usd))
	res, err := f.rep.BudgetEntries(f.ctx, f.uid, usd, "", "")
	testdb.Require(t, err == nil && len(res.Items) == 1, "res %+v %v", res, err)
	testdb.Require(t, res.Budget.Currency == "USD" && res.Budget.Balance.String() == "-12.5", "budget %+v", res.Budget)
	twd, err := f.rep.BudgetEntries(f.ctx, f.uid, f.bdgt, "", "")
	testdb.Require(t, err == nil && twd.Budget.Currency == "TWD", "twd budget %+v %v", twd.Budget, err)
}

func TestBudgetEntries_NotFoundAndRLS(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindBudget, "投資儲蓄", nil)
	f.salary("2026-10-05", "10", entry(b, "10", "allocation"))
	notFound := func(id uuid.UUID, uid uuid.UUID) {
		t.Helper()
		_, err := f.rep.BudgetEntries(f.ctx, uid, id, "", "")
		ae, ok := err.(*apperr.Error)
		testdb.Require(t, ok && ae.Code == "not_found", "id %s: %v", id, err)
	}
	notFound(uuid.New(), f.uid)
	notFound(f.food, f.uid) // 不是 budget 類型
	notFound(b, testdb.NewUser(t, f.pool))

	h := server.New(f.pool, authtest.Verifier{})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := get("/v1/budgets/" + uuid.NewString() + "/entries")
	testdb.Require(t, rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), `"not_found"`), "nf = %d %s", rec.Code, rec.Body)
	rec = get("/v1/budgets/" + uuid.NewString() + "/entries?from=bad")
	testdb.Require(t, rec.Code == http.StatusBadRequest, "bad from = %d %s", rec.Code, rec.Body)
	rec = get("/v1/budgets/not-a-uuid/entries")
	testdb.Require(t, rec.Code == http.StatusNotFound || rec.Code == http.StatusBadRequest, "bad id = %d", rec.Code)
	rec = get("/v1/reports/budgets?as_of=2026-11-30&month=2026-13")
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"invalid"`), "bad month = %d %s", rec.Code, rec.Body)
	raw, err := json.Marshal(f.budgetRow("2026-11-30", "2026-11", "投資儲蓄"))
	testdb.Require(t, err == nil && strings.Contains(string(raw), `"period_in":"0"`) && strings.Contains(string(raw), `"period_out":"0"`), "json %s", raw)
}

func TestBudgetEntries_SourceType(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindBudget, "生活", nil)
	inc := f.category(categories.KindIncome, "薪資"+uuid.NewString()[:8], nil)
	draft, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: "salary", OccurredOn: "2026-10-01",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(`{"incomes":[{"amount":"1000","category_id":"` + inc.String() + `"}],"budget_entries":[` + entry(b, "1000", "allocation") + `]}`)},
	})
	testdb.Require(t, err == nil, "draft: %v", err)
	err = db.WithUserTx(f.ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE core.events SET source_type = 'import' WHERE id = $1`, draft.ID)
		return err
	})
	testdb.Require(t, err == nil, "set source: %v", err)
	_, err = f.ev.Confirm(f.ctx, f.uid, draft.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	f.confirmLines("general", "2026-10-02", `{"budget_entries":[`+entry(b, "-50", "withdrawal")+`]}`)

	res, err := f.rep.BudgetEntries(f.ctx, f.uid, b, "", "")
	testdb.Require(t, err == nil && len(res.Items) == 2, "entries: %v %+v", err, res)
	testdb.Require(t, res.Items[1].Kind == "allocation" && res.Items[1].SourceType == "import", "opening %+v", res.Items[1])
	testdb.Require(t, res.Items[0].SourceType != "import", "other %+v", res.Items[0])
}

func (f *fixture) budgetYear(asOf, year, name string) (reports.BudgetBalancesResult, reports.BudgetBalance) {
	f.t.Helper()
	got, err := f.rep.BudgetBalancesPeriod(f.ctx, f.uid, asOf, "", year)
	testdb.Require(f.t, err == nil, "budgets: %v", err)
	for _, b := range got.Budgets {
		if b.Name == name {
			return got, b
		}
	}
	f.t.Fatalf("budget %s not found", name)
	return got, reports.BudgetBalance{}
}

func TestBudgets_YearInOut(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindBudget, "投資儲蓄", nil)
	f.salary("2025-12-20", "400", entry(b, "400", "allocation"))
	f.salary("2026-01-05", "1000", entry(b, "1000", "allocation"))
	f.confirmLines("general", "2026-03-10", `{"budget_entries":[`+entry(b, "-300", "withdrawal")+`]}`)

	res, row := f.budgetYear("2026-12-05", "2026", "投資儲蓄")
	testdb.Require(t, res.From == "2026-01-01" && res.To == "2026-12-05", "range %s %s", res.From, res.To)
	testdb.Require(t, row.PeriodIn.String() == "1000" && row.PeriodOut.String() == "300" && row.Balance.String() == "1100", "row %+v", row)
}

func TestBudgets_MonthRange(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindBudget, "投資儲蓄", nil)
	f.confirmLines("general", "2026-03-10", `{"budget_entries":[`+entry(b, "-300", "withdrawal")+`]}`)
	got := f.budgetRow("2026-11-30", "2026-03", "投資儲蓄")
	testdb.Require(t, got.PeriodOut.String() == "300", "month %+v", got)
	rng := func(asOf, month string) (string, string) {
		t.Helper()
		res, err := f.rep.BudgetBalancesPeriod(f.ctx, f.uid, asOf, month, "")
		testdb.Require(t, err == nil, "range: %v", err)
		return res.From, res.To
	}
	from, to := rng("2026-11-30", "2026-03")
	testdb.Require(t, from == "2026-03-01" && to == "2026-03-31", "past month %s %s", from, to)
	from, to = rng("2026-11-15", "")
	testdb.Require(t, from == "2026-11-01" && to == "2026-11-15", "as_of month %s %s", from, to)
	from, to = rng("2026-11-15", "2026-11")
	testdb.Require(t, from == "2026-11-01" && to == "2026-11-15", "explicit as_of month %s %s", from, to)
	from, to = rng("2026-11-15", "2026-12")
	testdb.Require(t, from == "2026-12-01" && to == "2026-12-31", "future month %s %s", from, to)
}

func TestBudgets_YearStopsAtAsOf(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindBudget, "投資儲蓄", nil)
	f.salary("2026-02-05", "100", entry(b, "100", "allocation"))
	f.salary("2026-12-10", "900", entry(b, "900", "allocation"))
	_, row := f.budgetYear("2026-12-05", "2026", "投資儲蓄")
	testdb.Require(t, row.PeriodIn.String() == "100" && row.Balance.String() == "100", "row %+v", row)
}

func TestBudgets_PastYear(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindBudget, "投資儲蓄", nil)
	f.salary("2025-06-05", "700", entry(b, "700", "allocation"))
	f.salary("2026-02-05", "100", entry(b, "100", "allocation"))
	res, row := f.budgetYear("2026-12-05", "2025", "投資儲蓄")
	testdb.Require(t, res.From == "2025-01-01" && res.To == "2025-12-31", "range %s %s", res.From, res.To)
	testdb.Require(t, row.PeriodIn.String() == "700" && row.Balance.String() == "800", "row %+v", row)
}

func TestBudgets_YearInvalid(t *testing.T) {
	f := setup(t)
	for _, c := range []struct{ month, year string }{{"", "2027"}, {"", "abc"}, {"2026-03", "2026"}} {
		_, err := f.rep.BudgetBalancesPeriod(f.ctx, f.uid, "2026-12-05", c.month, c.year)
		ae, ok := err.(*apperr.Error)
		testdb.Require(t, ok && ae.Code == "invalid" && ae.Field == "year", "month=%q year=%q: %v", c.month, c.year, err)
	}
	h := server.New(f.pool, authtest.Verifier{})
	for _, q := range []string{"year=2027", "year=abc", "year=2026&month=2026-03"} {
		req := httptest.NewRequest("GET", "/v1/reports/budgets?as_of=2026-12-05&"+q, nil)
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"field":"year"`), "%s: http = %d %s", q, rec.Code, rec.Body)
	}
}
