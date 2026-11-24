package networth

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"keel/internal/finance/accounts"
	"keel/internal/finance/reports"
	"keel/internal/platform/testdb"
)

func (f *fixture) capture(today string) CaptureResult {
	f.t.Helper()
	r, err := f.svc.CaptureMonthEnds(f.ctx, today)
	testdb.Require(f.t, err == nil, "capture: %v", err)
	return r
}

func (f *fixture) snapAt(date string) *Snapshot {
	f.t.Helper()
	var s *Snapshot
	f.inTx(func(tx pgx.Tx) error {
		var err error
		s, err = snapshotAt(f.ctx, tx, date)
		return err
	})
	return s
}

func TestCaptureMonthEnds_WritesPreviousMonthEnd(t *testing.T) {
	f := setup(t)
	a := f.cash("2026-10-15", "500")
	r := f.capture("2026-11-01")
	testdb.Require(t, r == CaptureResult{Created: 1}, "result %+v", r)
	s := f.snapAt("2026-10-31")
	testdb.Require(t, s != nil && s.Source == SourceComputed && len(s.Items) == 1, "snapshot %+v", s)
	deq(t, "NetWorth", s.NetWorth, "500")
	testdb.Require(t, s.Items[0].AccountID != nil && *s.Items[0].AccountID == a, "item %+v", s.Items[0])
	deq(t, "item", s.Items[0].AmountTWD, "500")
}

func TestCaptureMonthEnds_LiabilitiesNegative(t *testing.T) {
	f := setup(t)
	f.cash("2026-10-15", "500")
	loan := f.acct("信貸", accounts.TypeLoan, "TWD")
	f.balance("2026-10-15", loan, "200")
	f.capture("2026-11-01")
	s := f.snapAt("2026-10-31")
	testdb.Require(t, s != nil && len(s.Items) == 2, "snapshot %+v", s)
	deq(t, "NetWorth", s.NetWorth, "300")
	var sum = s.Items[0].AmountTWD.Add(s.Items[1].AmountTWD)
	deq(t, "items sum", sum, "300")
}

func TestCaptureMonthEnds_SkipsExisting(t *testing.T) {
	f := setup(t)
	f.cash("2026-10-15", "500")
	f.importSnap("2026-10-31", "999")
	r := f.capture("2026-11-01")
	testdb.Require(t, r == CaptureResult{Skipped: 1}, "result %+v", r)
	deq(t, "kept", f.snapAt("2026-10-31").NetWorth, "999")
}

func TestCaptureMonthEnds_DefersWhenIncomplete(t *testing.T) {
	f := setup(t)
	f.cash("2026-10-15", "500")
	broker := f.acct("證券", accounts.TypeBrokerage, "TWD")
	f.trade("2026-10-20", broker, f.inst("VTIX"), "10", "100")
	r := f.capture("2026-11-01")
	testdb.Require(t, r == CaptureResult{Deferred: 1} && f.snapAt("2026-10-31") == nil, "result %+v", r)
	f.price("VTIX", "2026-10-31", "110")
	r = f.capture("2026-11-02")
	testdb.Require(t, r == CaptureResult{Created: 1}, "retry %+v", r)
	deq(t, "NetWorth", f.snapAt("2026-10-31").NetWorth, "1600")
}

func TestCaptureMonthEnds_BackfillsAllMissing(t *testing.T) {
	f := setup(t)
	f.cash("2026-07-10", "500")
	f.importSnap("2026-09-30", "1")
	r := f.capture("2026-11-03")
	testdb.Require(t, r == CaptureResult{Created: 3, Skipped: 1}, "result %+v", r)
	for _, d := range []string{"2026-07-31", "2026-08-31", "2026-10-31"} {
		s := f.snapAt(d)
		testdb.Require(t, s != nil && s.Source == SourceComputed, "%s = %+v", d, s)
	}
	testdb.Require(t, f.snapAt("2026-11-30") == nil, "current month must not be captured")
}

func TestCaptureMonthEnds_NoValuationStart(t *testing.T) {
	f := setup(t)
	r := f.capture("2026-11-01")
	testdb.Require(t, r == CaptureResult{}, "result %+v", r)
	_, err := f.svc.CaptureMonthEnds(f.ctx, "bad")
	wantInvalid(t, err, "today")
}

// racingValuer 在即時計算時，模擬另一個排程搶先寫入同一天的快照。
type racingValuer struct {
	Valuer
	f *fixture
}

func (v racingValuer) ComputeNetWorth(ctx context.Context, tx pgx.Tx, asOf string) (reports.NetWorth, error) {
	v.f.importSnap(asOf, "1") // 另一個連線、已 commit
	return v.Valuer.ComputeNetWorth(ctx, tx, asOf)
}

func TestCaptureMonthEnds_ConcurrentRunCountsAsSkipped(t *testing.T) {
	f := setup(t)
	f.cash("2026-10-15", "500")
	f.svc.Valuer = racingValuer{Valuer: f.svc.Valuer, f: f}
	r := f.capture("2026-11-01")
	testdb.Require(t, r == CaptureResult{Skipped: 1}, "result %+v", r)
	deq(t, "kept", f.snapAt("2026-10-31").NetWorth, "1")
}
