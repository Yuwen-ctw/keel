package reports_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/finance/accounts"
	"keel/internal/finance/reports"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func (f *fixture) nwSnapshot(uid uuid.UUID, date, amount string) {
	f.t.Helper()
	err := db.WithUserTx(f.ctx, f.pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `INSERT INTO finance.net_worth_snapshots (user_id, date, net_worth, source_ref) VALUES ($1, $2::date, $3::numeric, 'test')`, uid, date, amount)
		return err
	})
	testdb.Require(f.t, err == nil, "insert snapshot: %v", err)
}

func TestNetWorth_NoSnapshotsUnchanged(t *testing.T) {
	f := setup(t)
	nw := f.netWorth("2026-10-31")
	testdb.Require(t, nw.Source == "computed" && nw.Snapshot == nil, "nw = %+v", nw)
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-09-01", "2026-11-20", "")
	testdb.Require(t, err == nil && res.SnapshotBoundary == "" && len(res.Points) == 3, "series %+v %v", res, err)
	for _, p := range res.Points {
		testdb.Require(t, p.Source == "computed", "point %+v", p)
	}
}

func TestNetWorth_UsesSnapshotOnOrBeforeBoundary(t *testing.T) {
	f := setup(t)
	f.nwSnapshot(f.uid, "2026-09-30", "1000")
	f.nwSnapshot(f.uid, "2026-10-31", "1200")
	nw := f.netWorth("2026-10-31")
	deq(t, "NetWorth", nw.NetWorth, "1200")
	testdb.Require(t, nw.Source == "snapshot" && !nw.Incomplete && nw.Snapshot != nil && nw.Snapshot.Date == "2026-10-31", "nw = %+v", nw)
	nw = f.netWorth("2026-10-15")
	deq(t, "NetWorth mid", nw.NetWorth, "1000")
	testdb.Require(t, nw.Incomplete && nw.Source == "snapshot", "nw = %+v", nw)
}

func TestNetWorth_BeforeEarliestSnapshotIncomplete(t *testing.T) {
	f := setup(t)
	f.nwSnapshot(f.uid, "2026-10-31", "1200")
	nw := f.netWorth("2026-01-31")
	deq(t, "NetWorth", nw.NetWorth, "0")
	testdb.Require(t, nw.Incomplete && nw.Source == "snapshot", "nw = %+v", nw)
}

func TestNetWorth_AfterBoundaryComputed(t *testing.T) {
	f := setup(t)
	f.nwSnapshot(f.uid, "2026-10-31", "1200")
	cash := f.acct("活存", "TWD", accounts.TypeCash)
	f.snapshot("2026-10-31", cash, "500")
	nw := f.netWorth("2026-11-15")
	deq(t, "NetWorth", nw.NetWorth, "500")
	testdb.Require(t, nw.Source == "computed", "nw = %+v", nw)
}

func TestNetWorthSeries_MixedSources(t *testing.T) {
	f := setup(t)
	f.nwSnapshot(f.uid, "2026-09-30", "1000")
	f.nwSnapshot(f.uid, "2026-10-31", "1200")
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-09-01", "2026-11-20", "")
	testdb.Require(t, err == nil && len(res.Points) == 3, "series %+v %v", res, err)
	want := []string{"snapshot", "snapshot", "computed"}
	for i, p := range res.Points {
		testdb.Require(t, p.Source == want[i], "point %d = %+v", i, p)
	}
	testdb.Require(t, res.SnapshotBoundary == "2026-10-31", "boundary %q", res.SnapshotBoundary)
}

func TestNetWorthChange_AcrossBoundary(t *testing.T) {
	f := setup(t)
	f.nwSnapshot(f.uid, "2026-10-31", "1200")
	cash := f.acct("活存", "TWD", accounts.TypeCash)
	f.snapshot("2026-10-31", cash, "500")
	c := f.netWorthChange("2026-10-31", "2026-11-15")
	deq(t, "Change", c.Change, "-700")
	deq(t, "InvestmentChange", c.InvestmentChange, "0")
	deq(t, "Other", c.Other, "-700")
	testdb.Require(t, c.Incomplete, "change %+v", c)
}

func TestNetWorthSnapshots_RLS(t *testing.T) {
	f := setup(t)
	f.nwSnapshot(f.uid, "2026-10-31", "1200")
	other := testdb.NewUser(t, f.pool)
	nw, err := f.rep.NetWorth(f.ctx, other, "2026-10-31")
	testdb.Require(t, err == nil && nw.Source == "computed", "other nw %+v %v", nw, err)
	res, err := f.rep.NetWorthSeries(f.ctx, other, "2026-10-01", "2026-10-31", "")
	testdb.Require(t, err == nil && res.SnapshotBoundary == "", "other series %+v %v", res, err)
}

func TestNetWorthSeries_OmittedFromStartsAtEarliestSnapshot(t *testing.T) {
	f := setup(t)
	f.nwSnapshot(f.uid, "2026-09-30", "1000")
	f.nwSnapshot(f.uid, "2026-10-31", "1200")
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "", "2026-11-20", "month")
	testdb.Require(t, err == nil && len(res.Points) == 3, "series %+v %v", res, err)
	testdb.Require(t, res.Points[0].Date == "2026-09-30" && res.Points[2].Date == "2026-11-20", "points %+v", res.Points)
	testdb.Require(t, res.SnapshotStart == "2026-09-30", "start %q", res.SnapshotStart)
}

func TestNetWorthSeries_OmittedFromWithoutSnapshotsStartsOneYearBack(t *testing.T) {
	f := setup(t)
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "", "2026-11-20", "")
	testdb.Require(t, err == nil, "series %v", err)
	testdb.Require(t, res.SnapshotStart == "", "start %q", res.SnapshotStart)
	testdb.Require(t, len(res.Points) == 13 && res.Points[0].Date == "2025-11-30" && res.Points[12].Date == "2026-11-20", "points %+v", res.Points)
}

func TestNetWorthSeries_SnapshotStartPresentWhenFromGiven(t *testing.T) {
	f := setup(t)
	f.nwSnapshot(f.uid, "2026-09-30", "1000")
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-10-01", "2026-11-20", "month")
	testdb.Require(t, err == nil && res.SnapshotStart == "2026-09-30" && res.Points[0].Date == "2026-10-31", "series %+v %v", res, err)
}

func TestNetWorthSeries_OmittedFromRequiredForDay(t *testing.T) {
	f := setup(t)
	_, err := f.rep.NetWorthSeries(f.ctx, f.uid, "", "2026-11-20", "day")
	wantInvalid(t, err, "from")
}

func seriesDates(pts []reports.NetWorthPoint) []string {
	var got []string
	for _, p := range pts {
		got = append(got, p.Date)
	}
	return got
}

func TestNetWorthSeries_WeekCrossingBoundaryUsesMonthEnds(t *testing.T) {
	f := setup(t)
	f.nwSnapshot(f.uid, "2026-08-31", "900")
	f.nwSnapshot(f.uid, "2026-09-30", "1000")
	f.nwSnapshot(f.uid, "2026-10-31", "1200")
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-08-01", "2026-11-18", "week")
	testdb.Require(t, err == nil, "series %v", err)
	want := []string{"2026-08-31", "2026-09-30", "2026-10-31", "2026-11-01", "2026-11-08", "2026-11-15", "2026-11-18"}
	testdb.Require(t, slices.Equal(seriesDates(res.Points), want), "dates %v", seriesDates(res.Points))
	for _, p := range res.Points[:3] {
		testdb.Require(t, p.Source == "snapshot" && !p.Incomplete, "point %+v", p)
	}
	for _, p := range res.Points[3:] {
		testdb.Require(t, p.Source == "computed", "point %+v", p)
	}
}

func TestNetWorthSeries_DayCrossingBoundaryIncludesBoundary(t *testing.T) {
	f := setup(t)
	f.nwSnapshot(f.uid, "2026-09-30", "1000")
	f.nwSnapshot(f.uid, "2026-10-15", "1100")
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-09-20", "2026-10-18", "day")
	testdb.Require(t, err == nil, "series %v", err)
	want := []string{"2026-09-30", "2026-10-15", "2026-10-16", "2026-10-17", "2026-10-18"}
	testdb.Require(t, slices.Equal(seriesDates(res.Points), want), "dates %v", seriesDates(res.Points))
}

func TestNetWorthSeries_WeekEntirelyBeforeBoundary(t *testing.T) {
	f := setup(t)
	f.nwSnapshot(f.uid, "2026-08-31", "900")
	f.nwSnapshot(f.uid, "2026-10-31", "1200")
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-08-10", "2026-09-20", "week")
	testdb.Require(t, err == nil, "series %v", err)
	want := []string{"2026-08-31", "2026-09-20"}
	testdb.Require(t, slices.Equal(seriesDates(res.Points), want), "dates %v", seriesDates(res.Points))
}
