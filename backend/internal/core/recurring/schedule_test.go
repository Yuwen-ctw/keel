package recurring_test

import (
	"testing"

	"keel/internal/core/recurring"
)

func TestNextOn_ClampsToMonthEnd(t *testing.T) {
	// anchor 31、每 1 個月：2026-01-31 → 2026-02-28 → 2026-03-31
	got := recurring.NextOn(31, 1, "2026-01-31")
	if got != "2026-02-28" {
		t.Fatalf("NextOn(31,1,2026-01-31) = %s, want 2026-02-28", got)
	}
	got = recurring.NextOn(31, 1, got)
	if got != "2026-03-31" {
		t.Fatalf("NextOn(31,1,2026-02-28) = %s, want 2026-03-31", got)
	}
}

func TestNextOn_Yearly(t *testing.T) {
	// anchor 15、每 12 個月：2026-03-15 → 2027-03-15
	if got := recurring.NextOn(15, 12, "2026-03-15"); got != "2027-03-15" {
		t.Fatalf("NextOn(15,12,2026-03-15) = %s, want 2027-03-15", got)
	}
}

func TestNextOn_LeapYearAndYearWrap(t *testing.T) {
	cases := []struct {
		anchor, every int
		from, want    string
	}{
		{31, 1, "2028-01-31", "2028-02-29"}, // 閏年
		{31, 1, "2026-12-31", "2027-01-31"}, // 跨年
		{29, 12, "2028-02-29", "2029-02-28"},
		{5, 3, "2026-11-05", "2027-02-05"},
	}
	for _, c := range cases {
		if got := recurring.NextOn(c.anchor, c.every, c.from); got != c.want {
			t.Errorf("NextOn(%d,%d,%s) = %s, want %s", c.anchor, c.every, c.from, got, c.want)
		}
	}
}
