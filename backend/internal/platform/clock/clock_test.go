package clock_test

import (
	"testing"
	"time"

	"ledger/internal/platform/clock"
)

func TestTodayTaipei_CrossesMidnight(t *testing.T) {
	now := time.Date(2026, 11, 19, 16, 30, 0, 0, time.UTC)
	if got := clock.TodayTaipei(now); got != "2026-11-20" {
		t.Fatalf("got %s, want 2026-11-20", got)
	}
}
