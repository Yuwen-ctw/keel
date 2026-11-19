package investments

import (
	"math"
	"time"

	"github.com/shopspring/decimal"
)

// CashFlow 是 XIRR 的一筆現金流；投入為負、取回與期末價值為正。
type CashFlow struct {
	Date   string // YYYY-MM-DD
	Amount decimal.Decimal
}

// XIRR 回傳年化報酬（小數 4 位）；無解時回 nil。
func XIRR(flows []CashFlow) *decimal.Decimal {
	if len(flows) == 0 {
		return nil
	}
	times := make([]time.Time, len(flows))
	amts := make([]float64, len(flows))
	hasNeg, hasPos := false, false
	for i, f := range flows {
		t, err := time.Parse("2006-01-02", f.Date)
		if err != nil {
			return nil
		}
		times[i] = t
		a, _ := f.Amount.Float64()
		if math.IsNaN(a) || math.IsInf(a, 0) {
			return nil
		}
		amts[i] = a
		if a < 0 {
			hasNeg = true
		} else if a > 0 {
			hasPos = true
		}
	}
	if !hasNeg || !hasPos {
		return nil
	}
	t0, last := times[0], times[0]
	for _, t := range times {
		if t.Before(t0) {
			t0 = t
		}
		if t.After(last) {
			last = t
		}
	}
	if t0.Equal(last) {
		return nil
	}
	years := make([]float64, len(flows))
	for i, t := range times {
		years[i] = t.Sub(t0).Hours() / 24 / 365
	}
	npv := func(r float64) float64 {
		s := 0.0
		for i, a := range amts {
			s += a / math.Pow(1+r, years[i])
		}
		return s
	}
	dnpv := func(r float64) float64 {
		s := 0.0
		for i, a := range amts {
			s -= years[i] * a / math.Pow(1+r, years[i]+1)
		}
		return s
	}
	ok := func(r float64) bool { return !math.IsNaN(r) && !math.IsInf(r, 0) }
	finish := func(r float64) *decimal.Decimal {
		if !ok(r) {
			return nil
		}
		v := decimal.NewFromFloat(r).Round(4)
		return &v
	}

	r := 0.1
	for i := 0; i < 100; i++ {
		f, df := npv(r), dnpv(r)
		if !ok(f) || !ok(df) || df == 0 {
			break
		}
		next := r - f/df
		if !ok(next) || next <= -1 {
			break
		}
		if math.Abs(next-r) < 1e-9 {
			return finish(next)
		}
		r = next
	}

	lo, hi := -0.9999, 100.0
	flo, fhi := npv(lo), npv(hi)
	if !ok(flo) || !ok(fhi) || flo*fhi > 0 {
		return nil
	}
	for i := 0; i < 200; i++ {
		mid := (lo + hi) / 2
		fm := npv(mid)
		if !ok(fm) {
			return nil
		}
		if fm == 0 || hi-lo < 1e-12 {
			return finish(mid)
		}
		if flo*fm < 0 {
			hi = mid
		} else {
			lo, flo = mid, fm
		}
	}
	return finish((lo + hi) / 2)
}
