package finance

import (
	"strings"
	"testing"

	"github.com/shopspring/decimal"
)

func TestFormatAmount(t *testing.T) {
	for in, want := range map[string]string{
		"0": "0", "999": "999", "1000": "1,000", "58815": "58,815", "59815.0000": "59,815",
		"-1000": "-1,000", "1234567.5": "1,234,567.5", "-0.25": "-0.25", "100000": "100,000",
	} {
		if got := formatAmount(decimal.RequireFromString(in)); got != want {
			t.Errorf("formatAmount(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckTotals_MoveThreeCurrenciesInvalid(t *testing.T) {
	d := decimal.RequireFromString
	moves := map[string]decimal.Decimal{"TWD": d("-32000"), "USD": d("1000"), "JPY": d("1")}
	signs := map[string][2]bool{"TWD": {true, false}, "USD": {false, true}, "JPY": {false, true}}
	if err := checkTotals("budget_entries", "general", nil, nil, moves, signs); err == nil {
		t.Fatal("三種幣別的移轉應被拒絕")
	}
}

func TestCheckTotals_SalaryPerCurrencyMessage(t *testing.T) {
	d := decimal.RequireFromString
	err := checkTotals("budget_entries", "salary",
		map[string]decimal.Decimal{"TWD": d("50000"), "USD": d("100")},
		map[string]decimal.Decimal{"TWD": d("50000"), "USD": d("90")}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "90 USD") {
		t.Fatalf("want error mentioning 90 USD, got %v", err)
	}
}
