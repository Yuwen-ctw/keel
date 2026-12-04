package reports_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/finance/accounts"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/testdb"
)

func (f *fixture) confirmLines(kind, on, lines string) events.Event {
	f.t.Helper()
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: kind, OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	got, err := f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(f.t, err == nil, "confirm: %v", err)
	return got
}

// salary 確認一筆薪資事件：收入 amount，並依 entries 分配預算。
func (f *fixture) salary(on, amount string, entries ...string) {
	f.t.Helper()
	inc := f.category(categories.KindIncome, "薪資"+uuid.NewString()[:8], nil)
	f.confirmLines("salary", on, fmt.Sprintf(`{"incomes":[{"amount":"%s","category_id":"%s"}],"budget_entries":[%s]}`,
		amount, inc, strings.Join(entries, ",")))
}

func entry(budget uuid.UUID, amount, kind string) string {
	return fmt.Sprintf(`{"budget_id":"%s","amount":"%s","kind":"%s"}`, budget, amount, kind)
}

func (f *fixture) budgets(asOf string) map[string]string {
	f.t.Helper()
	got, err := f.rep.BudgetBalances(f.ctx, f.uid, asOf)
	testdb.Require(f.t, err == nil, "budgets: %v", err)
	m := map[string]string{}
	for _, b := range got.Budgets {
		m[b.Name] = b.Balance.String()
	}
	return m
}

func (f *fixture) account(name string, typ accounts.Type) uuid.UUID {
	f.t.Helper()
	a, err := (&accounts.Service{Pool: f.ev.Pool}).Create(f.ctx, f.uid, accounts.Account{Name: name, Type: typ, Currency: "TWD", BasketMode: basket(typ)})
	testdb.Require(f.t, err == nil, "create account: %v", err)
	return a.ID
}

func (f *fixture) snapshot(on string, acct uuid.UUID, amount string) {
	f.t.Helper()
	f.confirmLines("general", on, fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"%s"}]}`, acct, amount))
}

func TestBudgetBalances_AllocationMinusSpending(t *testing.T) {
	f := setup(t)
	living := f.category(categories.KindBudget, "生活伙食", nil)
	_, err := f.rules.Create(f.ctx, f.uid, f.food, living, "2026-01-01")
	testdb.Require(t, err == nil, "rule: %v", err)
	f.salary("2026-11-05", "28815", entry(living, "28815", "allocation"))
	f.spend("2026-11-06", f.food, "350")
	f.spend("2026-11-07", f.food, "1200")
	f.spend("2026-11-08", f.food, "-100")
	f.draft("2026-11-09", f.food, "999") // 草稿不計入
	got := f.budgets("2026-11-30")
	testdb.Require(t, got["生活伙食"] == "27365", "got %v", got)
}

func TestBudgetBalances_MoveBetweenBudgets(t *testing.T) {
	f := setup(t)
	invest := f.category(categories.KindBudget, "投資儲蓄", nil)
	fun := f.category(categories.KindBudget, "娛樂學習", nil)
	f.confirmLines("general", "2026-12-31", fmt.Sprintf(`{"budget_entries":[%s,%s]}`,
		entry(invest, "-5000", "move"), entry(fun, "5000", "move")))
	got := f.budgets("2026-12-31")
	testdb.Require(t, got["投資儲蓄"] == "-5000" && got["娛樂學習"] == "5000", "got %v", got)
}

func TestBudgetBalances_WithdrawalReducesBudget(t *testing.T) {
	f := setup(t)
	invest := f.category(categories.KindBudget, "投資儲蓄", nil)
	f.salary("2026-11-05", "20000", entry(invest, "20000", "allocation"))
	f.confirmLines("general", "2026-11-10", fmt.Sprintf(`{"budget_entries":[%s]}`, entry(invest, "-50000", "withdrawal")))
	got := f.budgets("2026-12-31")
	testdb.Require(t, got["投資儲蓄"] == "-30000", "got %v", got)
}

func TestBudgetBalances_AsOfExcludesLater(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindBudget, "投資儲蓄", nil)
	f.salary("2026-10-05", "100", entry(b, "100", "allocation"))
	f.salary("2026-11-05", "50", entry(b, "50", "allocation"))
	testdb.Require(t, f.budgets("2026-10-31")["投資儲蓄"] == "100", "oct")
	testdb.Require(t, f.budgets("2026-11-05")["投資儲蓄"] == "150", "nov")
	_, err := f.rep.BudgetBalances(f.ctx, f.uid, "bad")
	ae, ok := err.(*apperr.Error)
	testdb.Require(t, ok && ae.Code == "invalid", "got %v", err)
}

func TestBudgetBalances_MergedAndArchived(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindBudget, "甲", nil)
	b := f.category(categories.KindBudget, "乙", nil)
	arch := f.category(categories.KindBudget, "舊預算", nil)
	empty := f.category(categories.KindBudget, "空預算", nil)
	f.salary("2026-10-05", "30", entry(a, "10", "allocation"), entry(b, "20", "allocation"))
	f.salary("2026-10-06", "5", entry(arch, "5", "allocation"))
	_, err := f.cat.Merge(f.ctx, f.uid, a, b)
	testdb.Require(t, err == nil, "merge: %v", err)
	_, err = f.cat.Archive(f.ctx, f.uid, empty)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = f.cat.Archive(f.ctx, f.uid, arch)
	testdb.Require(t, err == nil, "archive: %v", err)
	got := f.budgets("2026-12-31")
	testdb.Require(t, got["乙"] == "30" && got["舊預算"] == "5" && got["生活費"] == "0" && len(got) == 3, "got %v", got)
}

func TestLatestAccountBalances_PicksNewestAndReportsDate(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	loan := f.account("房貸", accounts.TypeLoan)
	broker := f.account("券商", accounts.TypeBrokerage)
	f.snapshot("2026-10-01", bank, "100")
	f.snapshot("2026-11-01", bank, "300")
	f.snapshot("2026-09-01", bank, "999") // 較舊但較晚確認，不應勝出
	f.snapshot("2026-11-01", loan, "5000")
	f.snapshot("2026-11-01", loan, "4800") // 同日以較晚確認者為準
	f.snapshot("2026-11-01", broker, "1")
	got, err := f.rep.LatestAccountBalances(f.ctx, f.uid)
	testdb.Require(t, err == nil, "latest: %v", err)
	testdb.Require(t, len(got.Accounts) == 2 && got.Excluded.DraftCount == 0, "got %+v", got)
	acc := got.Accounts
	// 依類型順序（現金在貸款前）：銀行、房貸
	testdb.Require(t, acc[0].Name == "銀行" && acc[0].Amount.Equal(decimal.NewFromInt(300)) && acc[0].AsOf == "2026-11-01" && acc[0].Currency == "TWD", "got %+v", acc[0])
	testdb.Require(t, acc[1].Name == "房貸" && acc[1].Amount.Equal(decimal.NewFromInt(4800)) && acc[1].AsOf == "2026-11-01" && acc[1].Type == accounts.TypeLoan, "got %+v", acc[1])
}

func TestLatestAccountBalances_NeverUpdatedIsZeroWithEmptyDate(t *testing.T) {
	f := setup(t)
	f.account("新帳戶", accounts.TypeCash)
	closed := f.account("舊帳戶", accounts.TypeCash)
	closedStatus := "closed"
	_, err := (&accounts.Service{Pool: f.ev.Pool}).Update(f.ctx, f.uid, closed, nil, nil, &closedStatus)
	testdb.Require(t, err == nil, "close: %v", err)
	got, err := f.rep.LatestAccountBalances(f.ctx, f.uid)
	testdb.Require(t, err == nil, "latest: %v", err)
	testdb.Require(t, len(got.Accounts) == 1 && got.Accounts[0].Name == "新帳戶" && got.Accounts[0].Amount.IsZero() && got.Accounts[0].AsOf == "", "got %+v", got)
}

func (f *fixture) draftLines(on, lines string) {
	f.t.Helper()
	_, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: "general", OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
}

// 截止日以前的草稿（預算異動與支出）不計入餘額，另列於 excluded。
func TestBudgetBalances_ReportsExcludedDrafts(t *testing.T) {
	f := setup(t)
	living := f.category(categories.KindBudget, "生活伙食", nil)
	_, err := f.rules.Create(f.ctx, f.uid, f.food, living, "2026-01-01")
	testdb.Require(t, err == nil, "rule: %v", err)
	f.salary("2026-11-05", "1000", entry(living, "1000", "allocation"))
	f.draft("2026-11-09", f.food, "999")
	f.draftLines("2026-11-10", fmt.Sprintf(`{"budget_entries":[%s]}`, entry(living, "500", "allocation")))
	f.draft("2026-12-05", f.food, "7") // 截止日之後：不列入

	got, err := f.rep.BudgetBalances(f.ctx, f.uid, "2026-11-30")
	testdb.Require(t, err == nil, "budgets: %v", err)
	testdb.Require(t, got.AsOf == "2026-11-30", "as_of %q", got.AsOf)
	testdb.Require(t, got.Excluded.DraftCount == 2 && len(got.Excluded.DraftAmounts) == 1 && got.Excluded.DraftAmounts[0].Currency == "TWD" && got.Excluded.DraftAmounts[0].Amount.Equal(decimal.NewFromInt(-499)), "excluded %+v", got.Excluded)
	for _, b := range got.Budgets {
		if b.Name == "生活伙食" {
			testdb.Require(t, b.Balance.Equal(decimal.NewFromInt(1000)), "balance %s", b.Balance)
		}
	}
	raw, _ := json.Marshal(got)
	var shape map[string]json.RawMessage
	testdb.Require(t, json.Unmarshal(raw, &shape) == nil && shape["budgets"] != nil && shape["excluded"] != nil && shape["as_of"] != nil, "json %s", raw)
	testdb.Require(t, strings.Contains(string(shape["excluded"]), `"draft_count":2`) && strings.Contains(string(shape["excluded"]), `"draft_amounts":[{"currency":"TWD","amount":"-499"}]`), "json %s", raw)
}

func TestLatestAccountBalances_ReportsExcludedDrafts(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	f.snapshot("2026-10-01", bank, "100")
	f.draftLines("2026-11-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"500"}]}`, bank))
	got, err := f.rep.LatestAccountBalances(f.ctx, f.uid)
	testdb.Require(t, err == nil, "latest: %v", err)
	testdb.Require(t, len(got.Accounts) == 1 && got.Accounts[0].Amount.Equal(decimal.NewFromInt(100)), "got %+v", got)
	testdb.Require(t, got.Excluded.DraftCount == 1, "excluded %+v", got.Excluded)
	raw, _ := json.Marshal(got)
	testdb.Require(t, strings.Contains(string(raw), `"accounts":[`) && strings.Contains(string(raw), `"excluded":{"draft_count":1}`), "json %s", raw)
}

func basket(typ accounts.Type) *string {
	if typ != accounts.TypeBrokerage {
		return nil
	}
	m := accounts.BasketHoldings
	return &m
}

func (f *fixture) usdBudget(name string) uuid.UUID {
	f.t.Helper()
	usd := "USD"
	c, err := f.cat.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindBudget, Name: name, Currency: &usd})
	testdb.Require(f.t, err == nil, "create usd budget: %v", err)
	return c.ID
}

func TestBudgetBalances_Currency(t *testing.T) {
	f := setup(t)
	usd := f.usdBudget("美金預算")
	f.confirmLines("general", "2026-11-05", fmt.Sprintf(`{"budget_entries":[%s]}`, entry(usd, "1000", "allocation")))
	f.draftLines("2026-11-10", fmt.Sprintf(`{"expenses":[{"amount":"50","currency":"USD","category_id":"%s","budget_override_id":"%s"}]}`, f.food, usd))
	got, err := f.rep.BudgetBalances(f.ctx, f.uid, "2026-11-30")
	testdb.Require(t, err == nil, "budgets: %v", err)
	cur := map[string]string{}
	for _, b := range got.Budgets {
		cur[b.Name] = b.Currency + ":" + b.Balance.String()
	}
	testdb.Require(t, cur["美金預算"] == "USD:1000" && cur["生活費"] == "TWD:0", "got %v", cur)
	testdb.Require(t, got.Excluded.DraftCount == 1 && len(got.Excluded.DraftAmounts) == 1 &&
		got.Excluded.DraftAmounts[0].Currency == "USD" && got.Excluded.DraftAmounts[0].Amount.Equal(decimal.NewFromInt(-50)), "excluded %+v", got.Excluded)
}

// 預算總覽依分類自訂順序排列，不依名稱。
func TestBudgetBalances_OrderBySortOrder(t *testing.T) {
	f := setup(t)
	z := f.category(categories.KindBudget, "乙", nil)
	a := f.category(categories.KindBudget, "甲", nil)
	f.category(categories.KindBudget, "乙一", &z)
	names := func() string {
		got, err := f.rep.BudgetBalances(f.ctx, f.uid, "2026-11-30")
		testdb.Require(t, err == nil, "budgets: %v", err)
		out := []string{}
		for _, b := range got.Budgets {
			out = append(out, b.Name)
		}
		return strings.Join(out, ",")
	}
	testdb.Require(t, names() == "生活費,乙,乙一,甲", "got %s", names())
	err := f.cat.Reorder(f.ctx, f.uid, categories.KindBudget, nil, []uuid.UUID{a, f.bdgt, z})
	testdb.Require(t, err == nil, "reorder: %v", err)
	testdb.Require(t, names() == "甲,生活費,乙,乙一", "got %s", names())
}
