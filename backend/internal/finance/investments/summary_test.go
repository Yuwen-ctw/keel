package investments_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/auth/authtest"
	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/accounts"
	"keel/internal/finance/categories"
	"keel/internal/finance/investments"
	"keel/internal/finance/prices"
	"keel/internal/market"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

type sfx struct {
	t   *testing.T
	ev  *events.Service
	acc *accounts.Service
	inv *investments.Service
	mk  *market.Store
	uid uuid.UUID
	pay uuid.UUID // 收入分類
}

func newSfx(t *testing.T) *sfx {
	t.Helper()
	pool := testdb.New(t)
	f := &sfx{
		t:   t,
		ev:  &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}},
		acc: &accounts.Service{Pool: pool},
		inv: &investments.Service{Pool: pool},
		mk:  &market.Store{Pool: pool},
		uid: testdb.NewUser(t, pool),
	}
	c, err := (&categories.Service{Pool: pool}).Create(context.Background(), f.uid, categories.CreateInput{Kind: categories.KindIncome, Name: "股利"})
	testdb.Require(t, err == nil, "create category: %v", err)
	f.pay = c.ID
	return f
}

func (f *sfx) account(name, cur string, typ accounts.Type, mode string) uuid.UUID {
	f.t.Helper()
	var m *string
	if mode != "" {
		m = &mode
	}
	a, err := f.acc.Create(context.Background(), f.uid, accounts.Account{Name: name, Type: typ, Currency: cur, BasketMode: m})
	testdb.Require(f.t, err == nil, "create account: %v", err)
	return a.ID
}

func (f *sfx) inst(sym, mkt, class string) uuid.UUID {
	f.t.Helper()
	cur := map[string]string{"TW": "TWD", "US": "USD"}[mkt]
	i, err := f.inv.Create(context.Background(), f.uid, investments.Instrument{Symbol: sym, Market: mkt, Currency: cur, AssetClass: class})
	testdb.Require(f.t, err == nil, "create instrument: %v", err)
	instSymbols.Store(i.ID, i.Symbol)
	return i.ID
}

func (f *sfx) draft(on, lines string) events.Event {
	f.t.Helper()
	ev, err := f.ev.CreateDraft(context.Background(), f.uid, events.CreateInput{
		Kind: "general", OccurredOn: on, Source: events.Source{Type: "manual"},
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	return ev
}

func (f *sfx) confirmed(on, lines string) {
	f.t.Helper()
	ev := f.draft(on, lines)
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(f.t, err == nil, "confirm %s: %v", lines, err)
}

func (f *sfx) price(mkt, sym, date, close string) {
	f.t.Helper()
	_, err := f.mk.UpsertPrices(context.Background(), []market.Price{{Market: mkt, Symbol: sym, Date: date, Close: decimal.RequireFromString(close), Source: "test"}})
	testdb.Require(f.t, err == nil, "upsert price: %v", err)
}

func (f *sfx) rate(date, rate string) {
	f.t.Helper()
	_, err := f.mk.UpsertRates(context.Background(), []market.Rate{{Pair: "USDTWD", Date: date, Rate: decimal.RequireFromString(rate), Source: "test"}})
	testdb.Require(f.t, err == nil, "upsert rate: %v", err)
}

func tradeJSON(acct, inst uuid.UUID, qty, price, fee string) string {
	return fmt.Sprintf(`{"trades":[{"account_id":"%s","symbol":"%s","quantity":"%s","price":"%s","fee":"%s","tax":"0"}]}`, acct, symbolOf(inst), qty, price, fee)
}

// scenarioA：台股 holdings 模式。
func (f *sfx) scenarioA() uuid.UUID {
	f.t.Helper()
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("006208", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "100", "100", "20"))
	f.confirmed("2026-04-10", tradeJSON(broker, etf, "100", "110", "20"))
	f.confirmed("2026-07-20", fmt.Sprintf(`{"incomes":[{"amount":"600","category_id":"%s","basket_account_id":"%s"}]}`, f.pay, broker))
	f.price("TW", "006208", "2026-11-18", "120")
	return broker
}

// scenarioB：美股 account 模式。
func (f *sfx) scenarioB() uuid.UUID {
	f.t.Helper()
	bank := f.account("台幣活存", "TWD", accounts.TypeCash, "")
	ft := f.account("Firstrade", "USD", accounts.TypeBrokerage, accounts.BasketAccount)
	vt := f.inst("VT", "US", "equity")
	f.confirmed("2026-02-01", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"158395","amount_to":"5000","fx_rate":"31.679"}]}`, bank, ft))
	f.confirmed("2026-02-02", tradeJSON(ft, vt, "20", "120", "0"))
	f.confirmed("2026-11-18", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"2600"}]}`, ft))
	f.price("US", "VT", "2026-11-17", "130")
	f.rate("2026-11-18", "31.5")
	return ft
}

func (f *sfx) summary(asOf string) investments.Summary {
	f.t.Helper()
	s, err := f.inv.Summary(context.Background(), f.uid, asOf)
	testdb.Require(f.t, err == nil, "summary: %v", err)
	return s
}

func findBasket(t *testing.T, s investments.Summary, id uuid.UUID) investments.Basket {
	t.Helper()
	for _, b := range s.Baskets {
		if b.AccountID == id {
			return b
		}
	}
	t.Fatalf("basket %s not found in %+v", id, s.Baskets)
	return investments.Basket{}
}

func eq(t *testing.T, name string, got decimal.Decimal, want string) {
	t.Helper()
	testdb.Require(t, got.Equal(decimal.RequireFromString(want)), "%s = %s, want %s", name, got, want)
}

func eqp(t *testing.T, name string, got *decimal.Decimal, want string) {
	t.Helper()
	testdb.Require(t, got != nil, "%s = nil, want %s", name, want)
	eq(t, name, *got, want)
}

func TestSummary_HoldingsBasket(t *testing.T) {
	f := newSfx(t)
	broker := f.scenarioA()
	s := f.summary("2026-11-18")
	testdb.Require(t, s.AsOf == "2026-11-18" && len(s.Baskets) == 1, "summary %+v", s)
	b := findBasket(t, s, broker)
	testdb.Require(t, b.Mode == "holdings" && b.Currency == "TWD" && b.Name == "永豐", "basket %+v", b)
	testdb.Require(t, len(b.Holdings) == 1 && b.Holdings[0].Symbol == "006208", "holdings %+v", b.Holdings)
	eq(t, "Quantity", b.Holdings[0].Quantity, "200")
	eq(t, "Inflow", b.Inflow, "21040")
	eq(t, "Outflow", b.Outflow, "600")
	eqp(t, "TotalValue", b.TotalValue, "24000")
	eqp(t, "ReturnRate", b.ReturnRate, "0.1692")
	eqp(t, "DividendReturn", b.DividendReturn, "0.0285")
	eqp(t, "PriceReturn", b.PriceReturn, "0.1407")
	testdb.Require(t, b.XIRR != nil && b.XIRR.IsPositive(), "XIRR %v", b.XIRR)
	testdb.Require(t, b.Cash == nil && b.CashDate == "", "holdings mode cash %v", b.Cash)
	eqp(t, "TotalValueTWD", s.TotalValueTWD, "24000")
	testdb.Require(t, s.Fx == nil && !s.Incomplete && !s.MissingFx && len(s.MissingPrices) == 0, "summary %+v", s)
}

func TestSummary_AccountBasket(t *testing.T) {
	f := newSfx(t)
	ft := f.scenarioB()
	s := f.summary("2026-11-18")
	b := findBasket(t, s, ft)
	testdb.Require(t, b.Mode == "account" && b.Currency == "USD", "basket %+v", b)
	testdb.Require(t, len(b.Holdings) == 1 && b.Holdings[0].Symbol == "VT", "holdings %+v", b.Holdings)
	h := b.Holdings[0]
	eq(t, "Quantity", h.Quantity, "20")
	eqp(t, "Price", h.Price, "130")
	testdb.Require(t, h.PriceDate == "2026-11-17", "PriceDate %q", h.PriceDate)
	eqp(t, "MarketValue", h.MarketValue, "2600")
	eqp(t, "Cash", b.Cash, "2600")
	testdb.Require(t, b.CashDate == "2026-11-18", "CashDate %q", b.CashDate)
	eqp(t, "TotalValue", b.TotalValue, "5200")
	eq(t, "Inflow", b.Inflow, "5000")
	eq(t, "Outflow", b.Outflow, "0")
	eqp(t, "ReturnRate", b.ReturnRate, "0.04")
	testdb.Require(t, b.DividendReturn == nil && b.PriceReturn == nil, "account mode split %v %v", b.DividendReturn, b.PriceReturn)
	testdb.Require(t, s.Fx != nil && s.Fx.Value.Equal(decimal.RequireFromString("31.5")) && s.Fx.Date == "2026-11-18", "fx %+v", s.Fx)
	eqp(t, "TotalValueTWD", s.TotalValueTWD, "163800")
}

func TestSummary_EquityBondRatioAndTWDTotal(t *testing.T) {
	f := newSfx(t)
	f.scenarioA()
	ft := f.scenarioB()
	bwx := f.inst("BWX", "US", "bond")
	f.confirmed("2026-03-01", tradeJSON(ft, bwx, "10", "22", "0"))
	f.price("US", "BWX", "2026-11-18", "22")
	s := f.summary("2026-11-18")
	testdb.Require(t, len(s.Baskets) == 2 && s.Baskets[0].Name == "永豐" && s.Baskets[1].Name == "Firstrade", "baskets %+v", s.Baskets)
	b := findBasket(t, s, ft)
	testdb.Require(t, len(b.Holdings) == 2 && b.Holdings[0].Symbol == "BWX" && b.Holdings[1].Symbol == "VT", "holdings %+v", b.Holdings)
	want := decimal.NewFromInt(24000).Add(decimal.NewFromInt(2600 + 2600 + 220).Mul(decimal.RequireFromString("31.5")))
	eqp(t, "TotalValueTWD", s.TotalValueTWD, want.String())
	eqp(t, "EquityRatio", s.EquityRatio, "0.9386")
	eqp(t, "BondRatio", s.BondRatio, "0.0614")
}

func TestSummary_MissingPriceIsNullNotZero(t *testing.T) {
	f := newSfx(t)
	broker := f.scenarioA()
	never := f.inst("00679B", "TW", "bond")
	f.confirmed("2026-05-01", tradeJSON(broker, never, "10", "30", "0"))
	s := f.summary("2026-11-18")
	b := findBasket(t, s, broker)
	testdb.Require(t, b.TotalValue == nil && b.ReturnRate == nil && b.XIRR == nil, "basket %+v", b)
	testdb.Require(t, slices.Contains(b.MissingPrices, "00679B"), "basket missing %v", b.MissingPrices)
	var miss investments.Holding
	for _, h := range b.Holdings {
		if h.Symbol == "00679B" {
			miss = h
		}
	}
	testdb.Require(t, miss.Symbol == "00679B" && miss.Price == nil && miss.MarketValue == nil && miss.PriceDate == "", "holding %+v", miss)
	testdb.Require(t, s.Incomplete && s.TotalValueTWD == nil && slices.Contains(s.MissingPrices, "00679B"), "summary %+v", s)
}

func TestSummary_AsOfBeforeTradesExcludesThem(t *testing.T) {
	f := newSfx(t)
	broker := f.scenarioA()
	f.price("TW", "006208", "2026-02-27", "105")
	s := f.summary("2026-03-01")
	b := findBasket(t, s, broker)
	testdb.Require(t, len(b.Holdings) == 1, "holdings %+v", b.Holdings)
	eq(t, "Quantity", b.Holdings[0].Quantity, "100")
	testdb.Require(t, b.Holdings[0].PriceDate == "2026-02-27", "PriceDate %q", b.Holdings[0].PriceDate)
	eq(t, "Inflow", b.Inflow, "10020")
	eq(t, "Outflow", b.Outflow, "0")
	eqp(t, "TotalValue", b.TotalValue, "10500")

	// 早於所有交易的日期：沒有任何籃子。
	s = f.summary("2026-01-09")
	testdb.Require(t, len(s.Baskets) == 0, "baskets %+v", s.Baskets)
}

func TestSummary_DraftTradesExcluded(t *testing.T) {
	f := newSfx(t)
	broker := f.scenarioA()
	var etf uuid.UUID
	list, err := f.inv.List(context.Background(), f.uid)
	testdb.Require(t, err == nil && len(list) == 1, "list %v %v", err, list)
	etf = list[0].ID
	f.draft("2026-11-01", tradeJSON(broker, etf, "50", "118", "20"))
	s := f.summary("2026-11-18")
	b := findBasket(t, s, broker)
	eq(t, "Quantity", b.Holdings[0].Quantity, "200")
	eq(t, "Inflow", b.Inflow, "21040")
	testdb.Require(t, s.Excluded.DraftCount == 1, "DraftCount = %d", s.Excluded.DraftCount)
}

func TestSummary_OtherUserSeesNothing(t *testing.T) {
	f := newSfx(t)
	broker := f.scenarioA()
	other := testdb.NewUser(t, f.inv.Pool)
	s, err := f.inv.Summary(context.Background(), other, "2026-11-18")
	testdb.Require(t, err == nil && len(s.Baskets) == 0 && s.Excluded.DraftCount == 0, "other summary %v %+v", err, s)
	err = db.WithUserTx(context.Background(), f.inv.Pool, other, func(tx pgx.Tx) error {
		_, err := f.inv.Basket(context.Background(), tx, broker, "2026-11-18")
		return err
	})
	wantApp(t, err, "not_found", "")
}

func TestSummary_NonBrokerageBasketNotFound(t *testing.T) {
	f := newSfx(t)
	bank := f.account("台幣活存", "TWD", accounts.TypeCash, "")
	err := db.WithUserTx(context.Background(), f.inv.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := f.inv.Basket(context.Background(), tx, bank, "2026-11-18")
		return err
	})
	wantApp(t, err, "not_found", "")
}

func TestSummary_InvalidAsOf(t *testing.T) {
	f := newSfx(t)
	for _, v := range []string{"", "2026-13-01", "20261118"} {
		_, err := f.inv.Summary(context.Background(), f.uid, v)
		wantApp(t, err, "invalid", "as_of")
	}
}

func TestSummary_Handler(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	get := func(q string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/v1/investments/summary"+q, nil)
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := get("")
	testdb.Require(t, rec.Code == http.StatusBadRequest, "no as_of = %d %s", rec.Code, rec.Body)
	rec = get("?as_of=2026-02-30")
	testdb.Require(t, rec.Code == http.StatusBadRequest, "bad as_of = %d %s", rec.Code, rec.Body)
	rec = get("?as_of=2026-11-18")
	testdb.Require(t, rec.Code == http.StatusOK, "ok = %d %s", rec.Code, rec.Body)
	var body map[string]any
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &body) == nil, "decode %s", rec.Body)
	_, hasBaskets := body["baskets"]
	_, hasExcluded := body["excluded"]
	_, hasMarkets := body["markets"]
	testdb.Require(t, body["as_of"] == "2026-11-18" && hasBaskets && hasExcluded && hasMarkets, "body %s", rec.Body)
}

func TestSummary_HoldingsSellIsOutflow(t *testing.T) {
	f := newSfx(t)
	broker := f.scenarioA()
	list, err := f.inv.List(context.Background(), f.uid)
	testdb.Require(t, err == nil && len(list) == 1, "list %v %v", err, list)
	f.confirmed("2026-10-01", fmt.Sprintf(`{"trades":[{"account_id":"%s","symbol":"%s","quantity":"-50","price":"120","fee":"20","tax":"18"}]}`, broker, list[0].Symbol))
	b := findBasket(t, f.summary("2026-11-18"), broker)
	eq(t, "Quantity", b.Holdings[0].Quantity, "150")
	eq(t, "Inflow", b.Inflow, "21040")
	eq(t, "Outflow", b.Outflow, "6562") // 600 配息 + 50×120 − 20 − 18
	eqp(t, "TotalValue", b.TotalValue, "18000")
	eqp(t, "ReturnRate", b.ReturnRate, "0.1674")
}

// manual 以 2026-11-18 為「今天」寫入手動價格。
func (f *sfx) manual(in prices.SetInput) {
	f.t.Helper()
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.FixedZone("Asia/Taipei", 8*3600))
	_, err := (&prices.Service{Pool: f.inv.Pool, Now: func() time.Time { return now }}).Set(context.Background(), f.uid, in)
	testdb.Require(f.t, err == nil, "manual price: %v", err)
}

func TestSummary_UsesManualPrice(t *testing.T) {
	f := newSfx(t)
	broker := f.scenarioA()
	tw := "TW"
	f.manual(prices.SetInput{Kind: "price", Market: &tw, Symbol: "006208", Value: "130"})
	b := findBasket(t, f.summary("2026-11-18"), broker)
	eqp(t, "TotalValue", b.TotalValue, "26000")
	testdb.Require(t, b.Holdings[0].PriceSource == "manual", "source %q", b.Holdings[0].PriceSource)

	// 其他使用者持有同一檔標的、只有自動價格：不受 A 的手動價格影響
	bOwner := testdb.NewUser(t, f.inv.Pool)
	aUser := f.uid
	f.uid = bOwner
	bBroker := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	bEtf := f.inst("006208", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(bBroker, bEtf, "100", "100", "20"))
	bb := findBasket(t, f.summary("2026-11-18"), bBroker)
	f.uid = aUser
	eqp(t, "B TotalValue", bb.TotalValue, "12000")
	testdb.Require(t, bb.Holdings[0].PriceSource != "manual" && bb.Holdings[0].PriceSource == "test", "B source %q", bb.Holdings[0].PriceSource)
}

func TestSummary_UsesManualFx(t *testing.T) {
	f := newSfx(t)
	f.scenarioB()
	f.manual(prices.SetInput{Kind: "fx", Symbol: "USDTWD", Value: "32"})
	s := f.summary("2026-11-18")
	testdb.Require(t, s.Fx != nil && s.Fx.Source == "manual" && s.Fx.Value.Equal(decimal.NewFromInt(32)), "fx %+v", s.Fx)
	eqp(t, "TotalValueTWD", s.TotalValueTWD, "166400")
}

// BasketValue 只算市值：總值、持股與現金與 Basket 相同，不計算流量與報酬。
func TestBasketValue_MatchesBasketWithoutReturns(t *testing.T) {
	f := newSfx(t)
	ids := []uuid.UUID{f.scenarioA(), f.scenarioB()}
	ctx := context.Background()
	for _, id := range ids {
		err := db.WithUserTx(ctx, f.inv.Pool, f.uid, func(tx pgx.Tx) error {
			full, err := f.inv.Basket(ctx, tx, id, "2026-11-18")
			if err != nil {
				return err
			}
			v, err := f.inv.BasketValue(ctx, tx, id, "2026-11-18")
			if err != nil {
				return err
			}
			testdb.Require(t, full.TotalValue != nil && v.TotalValue != nil && v.TotalValue.Equal(*full.TotalValue),
				"total: basket %v value %v", full.TotalValue, v.TotalValue)
			testdb.Require(t, len(v.Holdings) == len(full.Holdings) && v.CashDate == full.CashDate && v.Currency == full.Currency,
				"value %+v vs basket %+v", v, full)
			testdb.Require(t, full.XIRR != nil && v.XIRR == nil && v.ReturnRate == nil && v.Inflow.IsZero() && v.Outflow.IsZero(),
				"value should not compute returns: %+v", v)
			return nil
		})
		testdb.Require(t, err == nil, "tx: %v", err)
	}
}

// instSymbols 記錄測試建立的標的代號；交易草稿以代號指定標的。
var instSymbols sync.Map

func symbolOf(id uuid.UUID) string {
	s, _ := instSymbols.Load(id)
	return s.(string)
}
