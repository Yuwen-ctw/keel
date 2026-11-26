package pivot_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/pivot"
	"keel/internal/core/events"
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

// usdDraft 建立一筆美元支出的草稿事件。
func (f *fixture) usdDraft(on string, cat uuid.UUID, amount string) events.Event {
	f.t.Helper()
	lines := fmt.Sprintf(`{"expenses":[{"amount":"%s","category_id":"%s","currency":"USD"}]}`, amount, cat)
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: "general", OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	return ev
}

func (f *fixture) usdSpend(on string, cat uuid.UUID, amount string) {
	f.t.Helper()
	ev := f.usdDraft(on, cat, amount)
	_, err := f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(f.t, err == nil, "confirm: %v", err)
}

func TestPivot_USDExpenseConverted(t *testing.T) {
	f := setup(t)
	usd := "USD"
	cloud := f.category(categories.KindExpense, "雲端", nil)
	c, err := f.cat.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindBudget, Name: "美金預算", Currency: &usd})
	testdb.Require(t, err == nil, "create usd budget: %v", err)
	_, err = f.rules.Create(f.ctx, f.uid, cloud, c.ID, "2026-01-01")
	testdb.Require(t, err == nil, "rule: %v", err)
	f.rate("2026-02-01", "32")
	f.usdSpend("2026-02-10", cloud, "10")
	f.spend("2026-02-11", f.med, "25")
	f.usdDraft("2026-02-12", cloud, "5")

	res := f.pivot(pivot.PivotQuery{Rows: []pivot.Dim{pivot.DimBudget}})
	vals := map[string]string{}
	for _, c := range res.Cells {
		vals[c.Row[0]] = c.Value.String()
	}
	testdb.Require(t, vals["美金預算"] == "320" && vals["(未對應預算)"] == "25" && len(vals) == 2, "got %v", vals)
	wantTotal(t, res, "345")
	testdb.Require(t, res.Excluded.DraftCount == 1 && res.Excluded.DraftAmount.Equal(decimal.NewFromInt(160)), "excluded %+v", res.Excluded)
	testdb.Require(t, !res.Incomplete && len(res.Missing) == 0, "incomplete %v missing %v", res.Incomplete, res.Missing)
}

func TestPivot_MissingRate(t *testing.T) {
	f := setup(t)
	f.usdSpend("2026-02-10", f.food, "10")
	f.spend("2026-02-11", f.med, "25")
	f.rate("2026-03-01", "32")
	res := f.pivot(yearCat())
	wantTotal(t, res, "25")
	testdb.Require(t, res.Basis.LineCount == 2, "basis %+v", res.Basis)
	testdb.Require(t, res.Incomplete && slices.Equal(res.Missing, []string{"USDTWD"}), "incomplete %v missing %v", res.Incomplete, res.Missing)
}
