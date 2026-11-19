package finance

import (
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
