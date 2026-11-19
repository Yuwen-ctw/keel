package investments

import (
	"math"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestXIRR_OneYearTenPercent(t *testing.T) {
	r := XIRR([]CashFlow{{"2025-01-01", d("-1000")}, {"2026-01-01", d("1100")}})
	if r == nil || !r.Equal(d("0.1")) {
		t.Fatalf("got %v", r)
	}
}

func TestXIRR_MultipleFlowsNPVNearZero(t *testing.T) {
	flows := []CashFlow{{"2025-01-01", d("-1000")}, {"2025-07-01", d("-1000")}, {"2026-01-01", d("2200")}}
	r := XIRR(flows)
	if r == nil {
		t.Fatal("nil")
	}
	rate, _ := r.Float64()
	t0, _ := time.Parse("2006-01-02", flows[0].Date)
	npv := 0.0
	for _, f := range flows {
		ft, _ := time.Parse("2006-01-02", f.Date)
		a, _ := f.Amount.Float64()
		npv += a / math.Pow(1+rate, ft.Sub(t0).Hours()/24/365)
	}
	if math.Abs(npv) >= 0.1 {
		t.Fatalf("npv %v rate %v", npv, rate)
	}
}

func TestXIRR_NoSolutionReturnsNil(t *testing.T) {
	cases := map[string][]CashFlow{
		"only negative": {{"2025-01-01", d("-1000")}, {"2026-01-01", d("-5")}},
		"same day":      {{"2025-01-01", d("-1000")}, {"2025-01-01", d("1100")}},
		"empty":         nil,
		"bad date":      {{"nope", d("-1000")}, {"2026-01-01", d("1100")}},
	}
	for name, f := range cases {
		if r := XIRR(f); r != nil {
			t.Errorf("%s: got %v", name, r)
		}
	}
}

func TestXIRR_Loss(t *testing.T) {
	r := XIRR([]CashFlow{{"2025-01-01", d("-1000")}, {"2026-01-01", d("900")}})
	if r == nil || !r.Equal(d("-0.1")) {
		t.Fatalf("got %v", r)
	}
}
