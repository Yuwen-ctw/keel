package metrics_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/metrics"
	"keel/internal/finance/categories"
	"keel/internal/market"
	"keel/internal/platform/testdb"
)

// rate 寫入一筆自動抓取的 USDTWD 匯率。
func (f *fixture) rate(date, rate string) {
	f.t.Helper()
	_, err := (&market.Store{Pool: f.pool}).UpsertRates(f.ctx, []market.Rate{{Pair: "USDTWD", Date: date, Rate: decimal.RequireFromString(rate), Source: "test"}})
	testdb.Require(f.t, err == nil, "upsert rate: %v", err)
}

func usdExpenseJSON(cat uuid.UUID, amount string) string {
	return fmt.Sprintf(`{"expenses":[{"amount":"%s","category_id":"%s","currency":"USD"}]}`, amount, cat)
}

func usdIncomeJSON(cat uuid.UUID, amount string) string {
	return fmt.Sprintf(`{"incomes":[{"amount":"%s","category_id":"%s","currency":"USD"}]}`, amount, cat)
}

// report 建立只有一項的報表定義。
func (f *fixture) report(name string, term metrics.Term) metrics.Definition {
	f.t.Helper()
	d, err := f.svc.Create(f.ctx, f.uid, metrics.Definition{Kind: "report", Name: name, Items: []metrics.Item{{Name: name, Terms: []metrics.Term{term}}}})
	testdb.Require(f.t, err == nil, "create %s: %v", name, err)
	return d
}

func november() metrics.EvalQuery { return metrics.EvalQuery{From: "2026-11-01", To: "2026-11-30"} }

func TestEvaluate_USDExpenseConverted(t *testing.T) {
	f := setup(t)
	food := f.category(categories.KindExpense, "伙食", nil, nil)
	f.rate("2026-11-01", "32")
	f.confirmEvent("2026-11-10", usdExpenseJSON(food, "10"))
	f.spend("2026-11-20", food, "100")
	d := f.report("支出", metrics.Term{Sign: 1, Source: metrics.SourceExpense})
	res := f.eval(d.ID, november())
	testdb.Require(t, len(res.Items) == 1 && res.Items[0].Amount.Equal(dec("420")), "items %+v", res.Items)
	testdb.Require(t, !res.Incomplete && len(res.Missing) == 0, "incomplete %v missing %v", res.Incomplete, res.Missing)
}

func TestEvaluate_UsesPriorRate(t *testing.T) {
	f := setup(t)
	pay := f.category(categories.KindIncome, "接案", nil, nil)
	f.rate("2026-11-01", "32")
	f.rate("2026-11-05", "31")
	f.confirmEvent("2026-11-03", usdIncomeJSON(pay, "100"))
	d := f.report("收入", metrics.Term{Sign: 1, Source: metrics.SourceIncome})
	res := f.eval(d.ID, november())
	testdb.Require(t, len(res.Items) == 1 && res.Items[0].Amount.Equal(dec("3200")), "items %+v", res.Items)
}

func TestEvaluate_NoRateYet(t *testing.T) {
	f := setup(t)
	food := f.category(categories.KindExpense, "伙食", nil, nil)
	f.confirmEvent("2026-11-03", usdExpenseJSON(food, "10"))
	f.spend("2026-11-04", food, "100")
	f.rate("2026-11-15", "32")
	d := f.report("支出", metrics.Term{Sign: 1, Source: metrics.SourceExpense})
	res := f.eval(d.ID, november())
	testdb.Require(t, len(res.Items) == 1 && res.Items[0].Amount.Equal(dec("100")), "items %+v", res.Items)
	testdb.Require(t, res.Incomplete && slices.Equal(res.Missing, []string{"USDTWD"}), "incomplete %v missing %v", res.Incomplete, res.Missing)
}

func TestEvaluate_DraftAmountsConverted(t *testing.T) {
	f := setup(t)
	food := f.category(categories.KindExpense, "伙食", nil, nil)
	pay := f.category(categories.KindIncome, "接案", nil, nil)
	f.rate("2026-11-01", "32")
	f.draftEvent("2026-11-10", usdExpenseJSON(food, "10"))
	f.draftEvent("2026-11-11", usdIncomeJSON(pay, "2"))
	d := f.report("支出", metrics.Term{Sign: 1, Source: metrics.SourceExpense})
	res := f.eval(d.ID, november())
	testdb.Require(t, res.Excluded.DraftCount == 2 && res.Excluded.DraftExpenseAmount.Equal(dec("320")) &&
		res.Excluded.DraftIncomeAmount.Equal(dec("64")), "excluded %+v", res.Excluded)
}

func TestEvaluate_UnmappedConverted(t *testing.T) {
	f := setup(t)
	food := f.category(categories.KindExpense, "伙食", nil, nil)
	cloud := f.category(categories.KindExpense, "雲端", nil, nil)
	f.rate("2026-11-01", "32")
	f.spend("2026-11-02", food, "100")
	f.confirmEvent("2026-11-10", usdExpenseJSON(cloud, "10"))
	f.confirmEvent("2026-11-11", usdExpenseJSON(cloud, "5"))
	d := f.report("伙食", metrics.Term{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{CategoryIDs: []uuid.UUID{food}}})
	res := f.eval(d.ID, november())
	testdb.Require(t, len(res.Unmapped) == 1 && res.Unmapped[0].CategoryID == cloud && res.Unmapped[0].Amount.Equal(dec("480")),
		"unmapped %+v", res.Unmapped)
}
