package networth

import (
	"slices"
	"strings"
	"testing"

	"keel/internal/finance/accounts"
	"keel/internal/platform/testdb"
)

func TestAt_SnapshotWins(t *testing.T) {
	f := setup(t)
	f.importSnap("2026-10-31", "1200", item("存款", "1500"), item("貸款", "-300"))
	f.cash("2026-10-31", "999")
	v := f.at("2026-10-31")
	testdb.Require(t, v.Available && v.Source == SourceImport && v.Snapshot != nil && v.Live == nil, "v %+v", v)
	deq(t, "NetWorth", v.NetWorth, "1200")
	testdb.Require(t, len(v.Snapshot.Items) == 2 && v.Snapshot.Items[0].Label == "存款", "items %+v", v.Snapshot.Items)
	testdb.Require(t, v.ValuationStart == "2026-10-31", "start %q", v.ValuationStart)
}

func TestAt_LiveAfterValuationStart(t *testing.T) {
	f := setup(t)
	f.cash("2026-11-18", "500")
	v := f.at("2026-11-20")
	testdb.Require(t, v.Available && v.Source == SourceLive && v.Live != nil && v.Snapshot == nil, "v %+v", v)
	deq(t, "NetWorth", v.NetWorth, "500")
}

func TestAt_UnavailableBeforeStart(t *testing.T) {
	f := setup(t)
	f.importSnap("2026-10-31", "1200")
	f.cash("2026-11-18", "500")
	v := f.at("2026-11-05")
	testdb.Require(t, !v.Available && v.Snapshot == nil && v.Live == nil, "v %+v", v)
	deq(t, "NetWorth", v.NetWorth, "0")
}

func TestAt_NoDataAtAll(t *testing.T) {
	f := setup(t)
	v := f.at("2026-11-05")
	testdb.Require(t, !v.Available && v.ValuationStart == "", "v %+v", v)
	_, err := f.svc.At(f.ctx, f.uid, "2026-02-30")
	wantInvalid(t, err, "as_of")
}

func TestSeries_WeekGridIncludesMonthEnds(t *testing.T) {
	f := setup(t)
	f.importSnap("2026-08-31", "100")
	f.importSnap("2026-09-30", "200")
	f.importSnap("2026-10-31", "300")
	f.cash("2026-11-18", "500")
	r := f.series("2026-08-01", "2026-11-24", "week")
	want := []string{"2026-08-31", "2026-09-30", "2026-10-31", "2026-11-22", "2026-11-24"}
	testdb.Require(t, slices.Equal(dates(r), want), "dates %v", dates(r))
	var src []string
	for _, p := range r.Points {
		src = append(src, p.Source)
	}
	testdb.Require(t, slices.Equal(src, []string{"import", "import", "import", "live", "live"}), "sources %v", src)
}

func TestSeries_MonthDefaultFromEarliest(t *testing.T) {
	f := setup(t)
	f.importSnap("2017-12-31", "10")
	r := f.series("", "2018-02-15", "")
	testdb.Require(t, slices.Equal(dates(r), []string{"2017-12-31"}), "dates %v", dates(r))

	g := setup(t)
	g.cash("2026-09-10", "100")
	r = g.series("", "2026-11-18", "month")
	testdb.Require(t, slices.Equal(dates(r), []string{"2026-09-30", "2026-10-31", "2026-11-18"}), "dates %v", dates(r))

	h := setup(t)
	r = h.series("", "2026-11-18", "")
	testdb.Require(t, len(r.Points) == 0, "no data %+v", r)
}

func TestSeries_MonthEnds(t *testing.T) {
	f := setup(t)
	a := f.cash("2025-12-01", "100")
	f.balance("2026-10-15", a, "200")
	r := f.series("2026-09-15", "2026-11-18", "")
	testdb.Require(t, slices.Equal(dates(r), []string{"2026-09-30", "2026-10-31", "2026-11-18"}), "dates %v", dates(r))
	deq(t, "09-30", r.Points[0].NetWorth, "100")
	deq(t, "10-31", r.Points[1].NetWorth, "200")
	r = f.series("2026-11-02", "2026-11-18", "")
	testdb.Require(t, slices.Equal(dates(r), []string{"2026-11-18"}), "same month %v", dates(r))
	r = f.series("2025-12-31", "2026-02-01", "")
	testdb.Require(t, slices.Equal(dates(r), []string{"2025-12-31", "2026-01-31", "2026-02-01"}), "year boundary %v", dates(r))

	_, err := f.svc.Series(f.ctx, f.uid, "bad", "2026-11-18", "")
	wantInvalid(t, err, "from")
	_, err = f.svc.Series(f.ctx, f.uid, "2026-09-15", "", "")
	wantInvalid(t, err, "to")
	_, err = f.svc.Series(f.ctx, f.uid, "2026-11-19", "2026-11-18", "")
	wantInvalid(t, err, "from")
}

func TestSeries_IncompletePointKept(t *testing.T) {
	f := setup(t)
	f.cash("2026-11-01", "100")
	broker := f.acct("證券", accounts.TypeBrokerage, "TWD")
	f.trade("2026-11-02", broker, f.inst("006208"), "10", "100")
	r := f.series("2026-11-18", "2026-11-18", "day")
	testdb.Require(t, len(r.Points) == 1 && r.Points[0].Incomplete, "points %+v", r.Points)
}

func TestSeries_DayInterval(t *testing.T) {
	f := setup(t)
	f.cash("2026-11-01", "100")
	r := f.series("2026-11-09", "2026-11-18", "day")
	testdb.Require(t, len(r.Points) == 10 && r.Points[0].Date == "2026-11-09" && r.Points[9].Date == "2026-11-18", "days %v", dates(r))
	r = f.series("2026-11-18", "2026-11-18", "day")
	testdb.Require(t, len(r.Points) == 1, "single %v", dates(r))
}

func TestSeries_WeekInterval(t *testing.T) {
	f := setup(t)
	f.cash("2026-10-01", "100")
	// 2026-11-18 為週三；11-01、11-08、11-15 為週日；10-31 為月底。
	r := f.series("2026-10-28", "2026-11-18", "week")
	want := []string{"2026-10-31", "2026-11-01", "2026-11-08", "2026-11-15", "2026-11-18"}
	testdb.Require(t, slices.Equal(dates(r), want), "week %v", dates(r))
	r = f.series("2026-11-02", "2026-11-15", "week")
	testdb.Require(t, slices.Equal(dates(r), []string{"2026-11-08", "2026-11-15"}), "sunday to %v", dates(r))
}

func TestSeries_Limits(t *testing.T) {
	f := setup(t)
	f.cash("1970-01-01", "1")
	_, err := f.svc.Series(f.ctx, f.uid, "1976-01-01", "2026-01-01", "")
	wantInvalid(t, err, "from")
	r := f.series("1976-02-01", "2026-01-01", "")
	testdb.Require(t, len(r.Points) == 600, "600 points %d", len(r.Points))
	_, err = f.svc.Series(f.ctx, f.uid, "2026-01-01", "2027-02-05", "day")
	wantInvalid(t, err, "from")
	r = f.series("2026-01-02", "2027-02-05", "day")
	testdb.Require(t, len(r.Points) == 400, "400 days %d", len(r.Points))
	_, err = f.svc.Series(f.ctx, f.uid, "2010-01-01", "2026-01-01", "week")
	wantInvalid(t, err, "from")
	_, err = f.svc.Series(f.ctx, f.uid, "2026-10-01", "2026-11-18", "year")
	wantInvalid(t, err, "interval")
}

func TestSeries_ExcludedDrafts(t *testing.T) {
	f := setup(t)
	a := f.cash("2026-11-01", "100")
	f.lines("2026-11-10", `{"balances":[{"account_id":"`+a.String()+`","amount":"99999"}]}`, false)
	f.lines("2026-11-30", `{"balances":[{"account_id":"`+a.String()+`","amount":"1"}]}`, false) // to 之後：不列入
	r := f.series("2026-10-01", "2026-11-18", "")
	testdb.Require(t, r.Excluded.DraftCount == 1, "series excluded %+v", r.Excluded)
	c, err := f.svc.Change(f.ctx, f.uid, "2026-11-01", "2026-11-18")
	testdb.Require(t, err == nil && c.Excluded.DraftCount == 1, "change excluded %+v %v", c.Excluded, err)
	testdb.Require(t, f.at("2026-11-18").Excluded.DraftCount == 1, "at excluded")
}

func TestChange_SplitOnlyWhenBothLive(t *testing.T) {
	f := setup(t)
	f.importSnap("2026-10-31", "1000")
	f.cash("2026-11-18", "500")
	broker := f.acct("證券", accounts.TypeBrokerage, "TWD")
	etf := f.inst("006208")
	f.trade("2026-11-01", broker, etf, "100", "100")
	f.price("006208", "2026-11-18", "110")
	f.price("006208", "2026-11-24", "120")

	c, err := f.svc.Change(f.ctx, f.uid, "2026-10-31", "2026-11-24")
	testdb.Require(t, err == nil && !c.Split, "change %+v %v", c, err)
	deq(t, "Start", *c.Start, "1000")
	deq(t, "End", *c.End, "12500")
	deq(t, "InvestmentChange", c.InvestmentChange, "0")
	deq(t, "Other", *c.Other, c.Change.String())

	c, err = f.svc.Change(f.ctx, f.uid, "2026-11-18", "2026-11-24")
	testdb.Require(t, err == nil && c.Split && !c.Incomplete, "change %+v %v", c, err)
	deq(t, "Start", *c.Start, "11500")
	deq(t, "InvestmentChange", c.InvestmentChange, "1000")
	deq(t, "Other", *c.Other, "0")

	_, err = f.svc.Change(f.ctx, f.uid, "2026-11-25", "2026-11-24")
	wantInvalid(t, err, "from")
}

func TestChange_UnavailableEndHasNoNumbers(t *testing.T) {
	f := setup(t)
	f.cash("2026-11-18", "500")
	c, err := f.svc.Change(f.ctx, f.uid, "2026-01-01", "2026-11-24")
	testdb.Require(t, err == nil && !c.StartAvailable && c.EndAvailable, "change %+v %v", c, err)
	testdb.Require(t, c.Start == nil && c.Change == nil && c.Other == nil && c.End != nil, "numbers must be nil when an end has no data: %+v", c)
	deq(t, "End", *c.End, "500")
}

func TestSeries_WeekAndDayRequireFrom(t *testing.T) {
	f := setup(t)
	for _, iv := range []string{"week", "day"} {
		_, err := f.svc.Series(f.ctx, f.uid, "", "2026-11-24", iv)
		wantInvalid(t, err, "from")
		testdb.Require(t, strings.Contains(err.Error(), "必須指定 from"), "%s: %v", iv, err)
	}
}
