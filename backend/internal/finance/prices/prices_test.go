package prices_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/accounts"
	"keel/internal/finance/prices"
	"keel/internal/market"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

type fx struct {
	t     *testing.T
	pool  *pgxpool.Pool
	mk    *market.Store
	ev    *events.Service
	uid   uuid.UUID
	accts map[string]uuid.UUID // 每個市場預設的證券帳戶
}

// day 回傳台北時間該日中午，作為 Service.Now。
func day(d string) func() time.Time {
	t, err := time.Parse(time.RFC3339, d+"T12:00:00+08:00")
	if err != nil {
		panic(err)
	}
	return func() time.Time { return t }
}

func setup(t *testing.T) (*fx, *prices.Service, uuid.UUID) {
	t.Helper()
	pool := testdb.New(t)
	s := &prices.Service{Pool: pool, Now: day("2026-11-18")}
	uid := testdb.NewUser(t, pool)
	return &fx{
		t: t, pool: pool, mk: &market.Store{Pool: pool},
		ev:  &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}},
		uid: uid, accts: map[string]uuid.UUID{},
	}, s, uid
}

// as 回傳操作另一位使用者的 fixture。
func (f *fx) as(uid uuid.UUID) *fx {
	g := *f
	g.uid = uid
	g.accts = map[string]uuid.UUID{}
	return &g
}

func (f *fx) account(mkt string) uuid.UUID {
	f.t.Helper()
	cur := map[string]string{"TW": "TWD", "US": "USD"}[mkt]
	mode := accounts.BasketHoldings
	a, err := (&accounts.Service{Pool: f.pool}).Create(context.Background(), f.uid,
		accounts.Account{Name: fmt.Sprintf("證券%d", len(f.accts)+1) + uuid.NewString()[:4], Type: accounts.TypeBrokerage, Currency: cur, BasketMode: &mode})
	testdb.Require(f.t, err == nil, "create account: %v", err)
	return a.ID
}

// trade 在指定帳戶寫入一筆交易草稿；confirm 為 true 時確認入帳。
func (f *fx) trade(acct uuid.UUID, sym, qty string, confirm bool) {
	f.t.Helper()
	lines := fmt.Sprintf(`{"trades":[{"account_id":"%s","symbol":"%s","asset_class":"equity","name":"%s 名","quantity":"%s","price":"10","fee":"0","tax":"0"}]}`,
		acct, sym, sym, qty)
	ev, err := f.ev.CreateDraft(context.Background(), f.uid, events.CreateInput{
		Kind: "general", OccurredOn: "2026-11-01", Source: events.Source{Type: "manual"},
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	if confirm {
		_, err = f.ev.Confirm(context.Background(), f.uid, ev.ID)
		testdb.Require(f.t, err == nil, "confirm: %v", err)
	}
}

// hold 在該市場的預設證券帳戶入帳一筆交易（qty 為負數時是賣出）。
func (f *fx) hold(mkt, sym, qty string) {
	f.t.Helper()
	a, ok := f.accts[mkt]
	if !ok {
		a = f.account(mkt)
		f.accts[mkt] = a
	}
	f.trade(a, sym, qty, true)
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

func setIn(kind, mkt, sym, v string) prices.SetInput {
	var m *string
	if mkt != "" {
		m = &mkt
	}
	return prices.SetInput{Kind: kind, Market: m, Symbol: sym, Value: v}
}

func mustSet(t *testing.T, s *prices.Service, uid uuid.UUID, in prices.SetInput) prices.Quote {
	t.Helper()
	q, err := s.Set(context.Background(), uid, in)
	testdb.Require(t, err == nil, "set %+v: %v", in, err)
	return q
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
	f.hold("TW", "2330", "100")
	f.auto("TW", "2330", "2026-11-18", "900")
	s.Now = day("2026-11-17")
	mustSet(t, s, uid, setIn("price", "TW", "2330", "880"))
	q, ok := priceAt(t, s, uid, "TW", "2330", "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.NewFromInt(900)) && q.Source == "twse" && q.Date == "2026-11-18", "%+v", q)
}

func TestMerge_SameDayManualWrittenLaterWins(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("TW", "2330", "100")
	f.auto("TW", "2330", "2026-11-18", "900")
	mustSet(t, s, uid, setIn("price", "TW", "2330", "905.5"))
	q, ok := priceAt(t, s, uid, "TW", "2330", "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.RequireFromString("905.5")) && q.Source == "manual", "%+v", q)
}

func TestMerge_SameDayAutoFetchedLaterWins(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("TW", "2330", "100")
	mustSet(t, s, uid, setIn("price", "TW", "2330", "905.5"))
	f.auto("TW", "2330", "2026-11-18", "900")
	q, ok := priceAt(t, s, uid, "TW", "2330", "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.NewFromInt(900)) && q.Source == "twse", "%+v", q)
}

func TestMerge_OlderDateRefetchDoesNotOverrideManual(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("TW", "2330", "100")
	mustSet(t, s, uid, setIn("price", "TW", "2330", "950"))
	f.auto("TW", "2330", "2026-11-17", "900")
	q, ok := priceAt(t, s, uid, "TW", "2330", "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.NewFromInt(950)) && q.Source == "manual", "%+v", q)
}

func TestMerge_ManualNewerWinsAndManualOnly(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("TW", "2330", "100")
	f.hold("US", "VT", "10")
	f.auto("TW", "2330", "2026-11-10", "900")
	s.Now = day("2026-11-17")
	mustSet(t, s, uid, setIn("price", "TW", "2330", "950"))
	q, _ := priceAt(t, s, uid, "TW", "2330", "2026-11-18")
	testdb.Require(t, q.Source == "manual" && q.Date == "2026-11-17", "%+v", q)
	// 查詢日早於手動日期時只看得到自動價格
	q, ok := priceAt(t, s, uid, "TW", "2330", "2026-11-12")
	testdb.Require(t, ok && q.Source == "twse", "%+v", q)

	mustSet(t, s, uid, setIn("price", "US", "VT", "130"))
	q, ok = priceAt(t, s, uid, "US", "VT", "2026-11-18")
	testdb.Require(t, ok && q.Source == "manual", "%+v", q)
	_, ok = priceAt(t, s, uid, "US", "VT", "2026-11-01")
	testdb.Require(t, !ok, "should be none")
}

func TestMerge_Fx(t *testing.T) {
	f, s, uid := setup(t)
	mustSet(t, s, uid, setIn("fx", "", "USDTWD", "32"))
	f.autoRate("2026-11-18", "31.5")
	q, ok := rateAt(t, s, uid, "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.RequireFromString("31.5")) && q.Source == "yahoo", "%+v", q)
}

func TestSet_WritesTodayAndOverwrites(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("TW", "2330", "100")
	q := mustSet(t, s, uid, setIn("price", "TW", "2330", "950"))
	testdb.Require(t, q.Value != nil && q.Value.Equal(decimal.NewFromInt(950)) && q.Date == "2026-11-18" && q.Source == "manual" &&
		q.Kind == "price" && q.Market != nil && *q.Market == "TW" && q.Symbol == "2330", "%+v", q)

	created := func() (int, time.Time) {
		var n int
		var at time.Time
		err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
			return tx.QueryRow(context.Background(), `SELECT count(*), max(created_at) FROM finance.manual_prices`).Scan(&n, &at)
		})
		testdb.Require(t, err == nil, "count: %v", err)
		return n, at
	}
	_, first := created()
	q = mustSet(t, s, uid, setIn("price", "TW", "2330", "960"))
	testdb.Require(t, q.Value != nil && q.Value.Equal(decimal.NewFromInt(960)) && q.Date == "2026-11-18", "%+v", q)
	n, second := created()
	testdb.Require(t, n == 1, "rows = %d", n)
	testdb.Require(t, second.After(first), "created_at %v should be after %v", second, first)
}

func TestSet_FxTwiceSameDayOverwrites(t *testing.T) {
	_, s, uid := setup(t)
	mustSet(t, s, uid, setIn("fx", "", "USDTWD", "32"))
	q := mustSet(t, s, uid, setIn("fx", "", "USDTWD", "33"))
	testdb.Require(t, q.Value != nil && q.Value.Equal(decimal.NewFromInt(33)) && q.Date == "2026-11-18", "%+v", q)
	var n int
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT count(*) FROM finance.manual_prices WHERE kind = 'fx'`).Scan(&n)
	})
	testdb.Require(t, err == nil, "count: %v", err)
	testdb.Require(t, n == 1, "fx rows = %d", n)
	testdb.Require(t, list(t, s, uid).Fx[0].Value.Equal(decimal.NewFromInt(33)), "list fx")
}

func TestSet_NormalizesSymbol(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("US", "VT", "10")
	q := mustSet(t, s, uid, setIn("price", "US", " vt ", "130"))
	testdb.Require(t, q.Symbol == "VT" && q.Source == "manual", "%+v", q)
}

func TestSet_RejectsNotHeld(t *testing.T) {
	f, s, uid := setup(t)
	_, err := s.Set(context.Background(), uid, setIn("price", "TW", "2330", "950"))
	wantApp(t, err, "invalid", "symbol")
	// 已全部賣出也不算持有
	f.hold("TW", "0050", "10")
	f.hold("TW", "0050", "-10")
	_, err = s.Set(context.Background(), uid, setIn("price", "TW", "0050", "150"))
	wantApp(t, err, "invalid", "symbol")
	// 同代號在另一個市場持有不算
	f.hold("US", "VT", "10")
	_, err = s.Set(context.Background(), uid, setIn("price", "TW", "VT", "130"))
	wantApp(t, err, "invalid", "symbol")
}

func TestSet_Validation(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("TW", "2330", "100")
	ctx := context.Background()
	for _, c := range []struct {
		in    prices.SetInput
		field string
	}{
		{setIn("other", "TW", "2330", "1"), "kind"},
		{setIn("price", "", "2330", "1"), "market"},
		{setIn("price", "JP", "2330", "1"), "market"},
		{setIn("price", "TW", "", "1"), "symbol"},
		{setIn("price", "TW", "2330;--", "1"), "symbol"},
		{setIn("fx", "", "EURTWD", "1"), "symbol"},
		{setIn("fx", "TW", "USDTWD", "1"), "market"},
		{setIn("price", "TW", "2330", "0"), "value"},
		{setIn("price", "TW", "2330", "-3"), "value"},
		{setIn("price", "TW", "2330", "abc"), "value"},
		{setIn("price", "TW", "2330", "1.1234567"), "value"},
	} {
		_, err := s.Set(ctx, uid, c.in)
		wantApp(t, err, "invalid", c.field)
	}
}

func TestSet_FxNoHoldingNeeded(t *testing.T) {
	_, s, uid := setup(t)
	q := mustSet(t, s, uid, prices.SetInput{Kind: "fx", Symbol: "USDTWD", Value: "32"})
	testdb.Require(t, q.Kind == "fx" && q.Market == nil && q.Symbol == "USDTWD" && q.Value != nil &&
		q.Value.Equal(decimal.NewFromInt(32)) && q.Source == "manual" && q.Date == "2026-11-18", "%+v", q)
}

func list(t *testing.T, s *prices.Service, uid uuid.UUID) prices.QuotesResult {
	t.Helper()
	r, err := s.List(context.Background(), uid)
	testdb.Require(t, err == nil, "list: %v", err)
	return r
}

func TestList_OnlyHeld(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("TW", "2330", "100")
	f.hold("TW", "0050", "10")
	f.hold("TW", "0050", "-10")
	f.trade(f.account("US"), "VT", "5", false) // 只有草稿
	f.auto("TW", "2330", "2026-11-18", "900")
	r := list(t, s, uid)
	testdb.Require(t, len(r.Prices) == 1, "prices %+v", r.Prices)
	p := r.Prices[0]
	testdb.Require(t, p.Kind == "price" && p.Market != nil && *p.Market == "TW" && p.Symbol == "2330" && p.Name == "2330 名" &&
		p.Value != nil && p.Value.Equal(decimal.NewFromInt(900)) && p.Date == "2026-11-18" && p.Source == "twse", "%+v", p)
}

func TestList_SortedByMarketAndSymbol(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("US", "VT", "1")
	f.hold("TW", "2330", "1")
	f.hold("TW", "0050", "1")
	r := list(t, s, uid)
	got := []string{}
	for _, p := range r.Prices {
		got = append(got, *p.Market+":"+p.Symbol)
	}
	testdb.Require(t, fmt.Sprint(got) == "[TW:0050 TW:2330 US:VT]", "order %v", got)
}

func TestList_DedupAcrossAccounts(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("TW", "2330", "100")
	f.trade(f.account("TW"), "2330", "50", true)
	r := list(t, s, uid)
	testdb.Require(t, len(r.Prices) == 1 && r.Prices[0].Symbol == "2330", "prices %+v", r.Prices)
}

func TestList_NoQuoteStillListed(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("TW", "2330", "100")
	r := list(t, s, uid)
	testdb.Require(t, len(r.Prices) == 1, "prices %+v", r.Prices)
	p := r.Prices[0]
	testdb.Require(t, p.Value == nil && p.Date == "" && p.Source == "", "%+v", p)
}

func TestList_FutureQuoteNotShown(t *testing.T) {
	f, s, uid := setup(t)
	f.hold("TW", "2330", "100")
	f.auto("TW", "2330", "2026-11-19", "999") // 晚於今天
	f.auto("TW", "2330", "2026-11-17", "900")
	r := list(t, s, uid)
	testdb.Require(t, r.Prices[0].Date == "2026-11-17", "%+v", r.Prices[0])
}

func TestList_FxRow(t *testing.T) {
	f, s, uid := setup(t)
	r := list(t, s, uid)
	testdb.Require(t, r.Prices != nil && len(r.Prices) == 0, "prices %+v", r.Prices)
	testdb.Require(t, len(r.Fx) == 1, "fx %+v", r.Fx)
	x := r.Fx[0]
	testdb.Require(t, x.Kind == "fx" && x.Market == nil && x.Symbol == "USDTWD" && x.Name == "" && x.Value == nil && x.Date == "" && x.Source == "", "%+v", x)

	f.autoRate("2026-11-18", "31.5")
	x = list(t, s, uid).Fx[0]
	testdb.Require(t, x.Value != nil && x.Value.Equal(decimal.RequireFromString("31.5")) && x.Source == "yahoo" && x.Date == "2026-11-18", "%+v", x)
}

func TestList_RLS(t *testing.T) {
	f, s, a := setup(t)
	b := testdb.NewUser(t, s.Pool)
	f.hold("TW", "2330", "100")
	f.as(b).hold("TW", "2330", "100")
	mustSet(t, s, a, setIn("price", "TW", "2330", "950"))

	pb := list(t, s, b).Prices
	testdb.Require(t, len(pb) == 1 && pb[0].Value == nil, "b sees %+v", pb)
	f.auto("TW", "2330", "2026-11-17", "900")
	pb = list(t, s, b).Prices
	testdb.Require(t, len(pb) == 1 && pb[0].Source == "twse", "b sees %+v", pb)
	pa := list(t, s, a).Prices
	testdb.Require(t, len(pa) == 1 && pa[0].Source == "manual", "a sees %+v", pa)

	// A 的手動匯率也不影響 B
	mustSet(t, s, a, setIn("fx", "", "USDTWD", "32"))
	testdb.Require(t, list(t, s, b).Fx[0].Value == nil, "b sees a's fx")
}

func TestList_OtherUserHoldingNotListed(t *testing.T) {
	f, s, a := setup(t)
	b := testdb.NewUser(t, s.Pool)
	f.hold("TW", "2330", "100")
	testdb.Require(t, len(list(t, s, a).Prices) == 1, "a should hold one")
	pb := list(t, s, b).Prices
	testdb.Require(t, pb != nil && len(pb) == 0, "b sees %+v", pb)
}

// 同日寫入自動與手動匯率：寫入較晚者勝出，完全相同取手動。
func TestFxRatesEffective_ManualLaterWins(t *testing.T) {
	f, s, uid := setup(t)
	f.autoRate("2026-11-18", "32.0")
	mustSet(t, s, uid, setIn("fx", "", "USDTWD", "32.5"))
	q, ok := rateAt(t, s, uid, "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.RequireFromString("32.5")) && q.Source == "manual", "手動較晚：%+v", q)

	// 手動較早寫入，自動後來才抓取。
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE finance.manual_prices SET created_at = now() - interval '1 day' WHERE kind = 'fx'`)
		return err
	})
	testdb.Require(t, err == nil, "調整手動寫入時間：%v", err)
	q, ok = rateAt(t, s, uid, "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.RequireFromString("32.0")) && q.Source == "yahoo", "手動較早：%+v", q)
}

func TestFxRatesEffective_ManualOnly(t *testing.T) {
	_, s, uid := setup(t)
	mustSet(t, s, uid, setIn("fx", "", "USDTWD", "31.9"))
	q, ok := rateAt(t, s, uid, "2026-11-18")
	testdb.Require(t, ok && q.Value.Equal(decimal.RequireFromString("31.9")) && q.Source == "manual", "%+v", q)
}
