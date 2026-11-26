package prices_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/prices"
	"keel/internal/market"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

type fx struct {
	t  *testing.T
	mk *market.Store
}

func setup(t *testing.T) (*fx, *prices.Service, uuid.UUID) {
	t.Helper()
	pool := testdb.New(t)
	s := &prices.Service{Pool: pool}
	return &fx{t: t, mk: &market.Store{Pool: pool}}, s, testdb.NewUser(t, pool)
}

func (f *fx) auto(mkt, sym, date, v string) {
	f.t.Helper()
	_, err := f.mk.UpsertPrices(context.Background(), []market.Price{{Market: mkt, Symbol: sym, Date: date, Close: decimal.RequireFromString(v), Source: "twse"}})
	testdb.Require(f.t, err == nil, "auto: %v", err)
}

func (f *fx) autoRate(date, v string) {
	f.t.Helper()
	_, err := f.mk.UpsertRates(context.Background(), []market.Rate{{Pair: "USDTWD", Date: date, Rate: decimal.RequireFromString(v), Source: "yahoo"}})
	testdb.Require(f.t, err == nil, "autoRate: %v", err)
}

func mp(kind, mkt, sym, date, v string) prices.CreateInput {
	var m *string
	if mkt != "" {
		m = &mkt
	}
	return prices.CreateInput{Kind: kind, Market: m, Symbol: sym, Date: date, Value: v}
}

func priceAt(t *testing.T, s *prices.Service, uid uuid.UUID, mkt, sym, date string) (market.Quote, bool) {
	t.Helper()
	var q market.Quote
	var ok bool
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) (err error) {
		q, ok, err = prices.PriceAsOf(context.Background(), tx, mkt, sym, date)
		return
	})
	testdb.Require(t, err == nil, "PriceAsOf: %v", err)
	return q, ok
}

func rateAt(t *testing.T, s *prices.Service, uid uuid.UUID, date string) (market.Quote, bool) {
	t.Helper()
	var q market.Quote
	var ok bool
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) (err error) {
		q, ok, err = prices.RateAsOf(context.Background(), tx, "USDTWD", date)
		return
	})
	testdb.Require(t, err == nil, "RateAsOf: %v", err)
	return q, ok
}

func wantApp(t *testing.T, err error, code, field string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae), "want apperr, got %v", err)
	testdb.Require(t, ae.Code == code && ae.Field == field, "want %s/%s, got %s/%s", code, field, ae.Code, ae.Field)
}

func TestMerge_AutoNewerWins(t *testing.T) {
	f, s, uid := setup(t)
	f.auto("TW", "2330", "2026-11-18", "900")
	_, err := s.Create(context.Background(), uid, mp("price", "TW", "2330", "2026-11-17", "880"))
	testdb.Require(t, err == nil, "%v", err)
	q, ok := priceAt(t, s, uid, "TW", "2330", "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.NewFromInt(900)) && q.Source == "twse" && q.Date == "2026-11-18", "%+v", q)
}

func TestMerge_SameDayManualWrittenLaterWins(t *testing.T) {
	f, s, uid := setup(t)
	f.auto("TW", "2330", "2026-11-18", "900")
	_, err := s.Create(context.Background(), uid, mp("price", "TW", "2330", "2026-11-18", "905.5"))
	testdb.Require(t, err == nil, "%v", err)
	q, ok := priceAt(t, s, uid, "TW", "2330", "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.RequireFromString("905.5")) && q.Source == "manual", "%+v", q)
}

func TestMerge_SameDayAutoFetchedLaterWins(t *testing.T) {
	f, s, uid := setup(t)
	_, err := s.Create(context.Background(), uid, mp("price", "TW", "2330", "2026-11-18", "905.5"))
	testdb.Require(t, err == nil, "%v", err)
	f.auto("TW", "2330", "2026-11-18", "900")
	q, ok := priceAt(t, s, uid, "TW", "2330", "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.NewFromInt(900)) && q.Source == "twse", "%+v", q)
}

func TestMerge_OlderDateRefetchDoesNotOverrideManual(t *testing.T) {
	f, s, uid := setup(t)
	_, err := s.Create(context.Background(), uid, mp("price", "TW", "2330", "2026-11-18", "950"))
	testdb.Require(t, err == nil, "%v", err)
	f.auto("TW", "2330", "2026-11-17", "900")
	q, ok := priceAt(t, s, uid, "TW", "2330", "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.NewFromInt(950)) && q.Source == "manual", "%+v", q)
}

func TestMerge_ManualNewerWinsAndManualOnly(t *testing.T) {
	f, s, uid := setup(t)
	f.auto("TW", "2330", "2026-11-10", "900")
	_, err := s.Create(context.Background(), uid, mp("price", "TW", "2330", "2026-11-17", "950"))
	testdb.Require(t, err == nil, "%v", err)
	q, _ := priceAt(t, s, uid, "TW", "2330", "2026-11-18")
	testdb.Require(t, q.Source == "manual" && q.Date == "2026-11-17", "%+v", q)
	// 查詢日早於手動日期時只看得到自動價格
	q, ok := priceAt(t, s, uid, "TW", "2330", "2026-11-12")
	testdb.Require(t, ok && q.Source == "twse", "%+v", q)

	_, err = s.Create(context.Background(), uid, mp("price", "US", "VT", "2026-11-17", "130"))
	testdb.Require(t, err == nil, "%v", err)
	q, ok = priceAt(t, s, uid, "US", "VT", "2026-11-18")
	testdb.Require(t, ok && q.Source == "manual", "%+v", q)
	_, ok = priceAt(t, s, uid, "US", "VT", "2026-11-01")
	testdb.Require(t, !ok, "should be none")
}

func TestMerge_Fx(t *testing.T) {
	f, s, uid := setup(t)
	_, err := s.Create(context.Background(), uid, mp("fx", "", "USDTWD", "2026-11-18", "32"))
	testdb.Require(t, err == nil, "%v", err)
	f.autoRate("2026-11-18", "31.5")
	q, ok := rateAt(t, s, uid, "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.RequireFromString("31.5")) && q.Source == "yahoo", "%+v", q)
}

func TestRLS_OtherUserCannotSee(t *testing.T) {
	_, s, a := setup(t)
	b := testdb.NewUser(t, s.Pool)
	it, err := s.Create(context.Background(), a, mp("price", "TW", "2330", "2026-11-17", "950"))
	testdb.Require(t, err == nil, "%v", err)
	list, err := s.List(context.Background(), b)
	testdb.Require(t, err == nil && len(list) == 0, "list b: %v %v", list, err)
	_, ok := priceAt(t, s, b, "TW", "2330", "2026-11-18")
	testdb.Require(t, !ok, "b sees a's manual price")
	wantApp(t, s.Delete(context.Background(), b, it.ID), "not_found", "")
	list, _ = s.List(context.Background(), a)
	testdb.Require(t, len(list) == 1, "a list %v", list)
}

func TestCreate_DuplicateConflict_FxDuplicate(t *testing.T) {
	_, s, uid := setup(t)
	ctx := context.Background()
	_, err := s.Create(ctx, uid, mp("price", "TW", "2330", "2026-11-17", "950"))
	testdb.Require(t, err == nil, "%v", err)
	_, err = s.Create(ctx, uid, mp("price", "TW", "2330", "2026-11-17", "951"))
	wantApp(t, err, "conflict", "")
	_, err = s.Create(ctx, uid, mp("fx", "", "USDTWD", "2026-11-17", "32"))
	testdb.Require(t, err == nil, "%v", err)
	_, err = s.Create(ctx, uid, mp("fx", "", "USDTWD", "2026-11-17", "33"))
	wantApp(t, err, "conflict", "")
}

func TestCreate_Validation(t *testing.T) {
	_, s, uid := setup(t)
	ctx := context.Background()
	for _, c := range []struct {
		in    prices.CreateInput
		field string
	}{
		{mp("other", "TW", "2330", "2026-11-17", "1"), "kind"},
		{mp("price", "", "2330", "2026-11-17", "1"), "market"},
		{mp("price", "JP", "2330", "2026-11-17", "1"), "market"},
		{mp("price", "TW", "", "2026-11-17", "1"), "symbol"},
		{mp("price", "TW", "AB CD", "2026-11-17", "1"), "symbol"},
		{mp("price", "TW", "ABCDEFGHIJKLM", "2026-11-17", "1"), "symbol"},
		{mp("price", "TW", "2330;--", "2026-11-17", "1"), "symbol"},
		{mp("fx", "", "EURTWD", "2026-11-17", "1"), "symbol"},
		{mp("price", "TW", "2330", "2026/11/17", "1"), "date"},
		{mp("price", "TW", "2330", "2026-11-17", "0"), "value"},
		{mp("price", "TW", "2330", "2026-11-17", "-3"), "value"},
		{mp("price", "TW", "2330", "2026-11-17", "abc"), "value"},
	} {
		_, err := s.Create(ctx, uid, c.in)
		wantApp(t, err, "invalid", c.field)
	}
}

func TestDelete(t *testing.T) {
	_, s, uid := setup(t)
	ctx := context.Background()
	it, err := s.Create(ctx, uid, mp("price", "TW", "2330", "2026-11-17", "950"))
	testdb.Require(t, err == nil, "%v", err)
	testdb.Require(t, s.Delete(ctx, uid, it.ID) == nil, "delete")
	wantApp(t, s.Delete(ctx, uid, it.ID), "not_found", "")
}

func TestCreate_NoteAndSymbolNormalization(t *testing.T) {
	_, s, uid := setup(t)
	ctx := context.Background()
	long := strings.Repeat("字", 101)
	in := mp("price", "US", "vt", "2026-11-17", "1")
	in.Note = &long
	_, err := s.Create(ctx, uid, in)
	wantApp(t, err, "invalid", "note")

	blank := "   "
	in.Note = &blank
	it, err := s.Create(ctx, uid, in)
	testdb.Require(t, err == nil, "%v", err)
	testdb.Require(t, it.Symbol == "VT" && it.Note == nil, "%+v", it)
	q, ok := priceAt(t, s, uid, "US", "VT", "2026-11-17")
	testdb.Require(t, ok && q.Source == "manual", "%+v", q)
}
