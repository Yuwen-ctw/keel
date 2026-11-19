package market_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/market"
	"keel/internal/platform/testdb"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func priceAsOf(t *testing.T, s *market.Store, mk, sym, date string) (market.Quote, bool) {
	t.Helper()
	tx, err := s.Pool.Begin(context.Background())
	testdb.Require(t, err == nil, "begin: %v", err)
	defer tx.Rollback(context.Background())
	q, ok, err := market.PriceAsOf(context.Background(), tx, mk, sym, date)
	testdb.Require(t, err == nil, "PriceAsOf: %v", err)
	return q, ok
}

var _ pgx.Tx

func TestUpsertPrices_IdempotentAndUpdates(t *testing.T) {
	s := &market.Store{Pool: testdb.New(t)}
	ctx := context.Background()
	_, err := s.UpsertPrices(ctx, []market.Price{{"TW", "2330", "2026-11-17", d("900"), "a"}})
	testdb.Require(t, err == nil, "%v", err)
	n, err := s.UpsertPrices(ctx, []market.Price{{"TW", "2330", "2026-11-17", d("910.5"), "b"}})
	testdb.Require(t, err == nil && n == 1, "n=%d err=%v", n, err)
	var cnt int
	var c decimal.Decimal
	var src string
	err = s.Pool.QueryRow(ctx, `SELECT count(*), max(close), max(source) FROM market.prices`).Scan(&cnt, &c, &src)
	testdb.Require(t, err == nil, "%v", err)
	testdb.Require(t, cnt == 1 && c.Equal(d("910.5")) && src == "b", "cnt=%d c=%s src=%s", cnt, c, src)
}

func TestPriceAsOf_UsesPreviousTradingDay(t *testing.T) {
	s := &market.Store{Pool: testdb.New(t)}
	_, err := s.UpsertPrices(context.Background(), []market.Price{
		{"TW", "2330", "2026-11-14", d("100"), "x"}, {"TW", "2330", "2026-11-17", d("110"), "x"}})
	testdb.Require(t, err == nil, "%v", err)
	q, ok := priceAsOf(t, s, "TW", "2330", "2026-11-16")
	testdb.Require(t, ok && q.Date == "2026-11-14" && q.Value.Equal(d("100")), "q=%+v ok=%v", q, ok)
	q, ok = priceAsOf(t, s, "TW", "2330", "2026-11-17")
	testdb.Require(t, ok && q.Date == "2026-11-17" && q.Value.Equal(d("110")), "q=%+v ok=%v", q, ok)
	ld, ok, err := s.LatestPriceDate(context.Background(), "TW", "2330")
	testdb.Require(t, err == nil && ok && ld == "2026-11-17", "ld=%s", ld)
	_, ok, err = s.LatestPriceDate(context.Background(), "TW", "0000")
	testdb.Require(t, err == nil && !ok, "ok=%v err=%v", ok, err)
}

func TestPriceAsOf_NoneBeforeDate(t *testing.T) {
	s := &market.Store{Pool: testdb.New(t)}
	_, err := s.UpsertPrices(context.Background(), []market.Price{{"US", "VOO", "2026-11-14", d("500"), "x"}})
	testdb.Require(t, err == nil, "%v", err)
	_, ok := priceAsOf(t, s, "US", "VOO", "2026-11-13")
	testdb.Require(t, !ok, "expected none")
}

func TestRateAsOf_UsesPrevious(t *testing.T) {
	s := &market.Store{Pool: testdb.New(t)}
	ctx := context.Background()
	n, err := s.UpsertRates(ctx, []market.Rate{
		{"USDTWD", "2026-11-14", d("31.5"), "x"}, {"USDTWD", "2026-11-17", d("31.7"), "x"}})
	testdb.Require(t, err == nil && n == 2, "n=%d err=%v", n, err)
	tx, err := s.Pool.Begin(ctx)
	testdb.Require(t, err == nil, "%v", err)
	defer tx.Rollback(ctx)
	q, ok, err := market.RateAsOf(ctx, tx, "USDTWD", "2026-11-16")
	testdb.Require(t, err == nil && ok && q.Date == "2026-11-14" && q.Value.Equal(d("31.5")), "q=%+v", q)
	_, ok, err = market.RateAsOf(ctx, tx, "USDTWD", "2026-11-01")
	testdb.Require(t, err == nil && !ok, "ok=%v", ok)
	ld, ok, err := s.LatestRateDate(ctx, "USDTWD")
	testdb.Require(t, err == nil && ok && ld == "2026-11-17", "ld=%s", ld)
}

func TestUpsertPrices_RejectsNonPositive(t *testing.T) {
	s := &market.Store{Pool: testdb.New(t)}
	ctx := context.Background()
	_, err := s.UpsertPrices(ctx, []market.Price{
		{"TW", "2330", "2026-11-14", d("100"), "x"}, {"TW", "2330", "2026-11-17", d("0"), "x"}})
	testdb.Require(t, err != nil, "expected error")
	var cnt int
	testdb.Require(t, s.Pool.QueryRow(ctx, `SELECT count(*) FROM market.prices`).Scan(&cnt) == nil, "count")
	testdb.Require(t, cnt == 0, "cnt=%d", cnt)
}
