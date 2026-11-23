package investments_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/finance/accounts"
	"keel/internal/finance/investments"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func (f *sfx) holdings(asOf string) investments.HoldingsResult {
	f.t.Helper()
	r, err := f.inv.Holdings(context.Background(), f.uid, asOf)
	testdb.Require(f.t, err == nil, "holdings: %v", err)
	return r
}

func TestHoldings_AverageCost(t *testing.T) {
	f := newSfx(t)
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("006208", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "10", "100", "1"))
	f.confirmed("2026-02-10", tradeJSON(broker, etf, "10", "120", "0"))
	f.confirmed("2026-03-10", tradeJSON(broker, etf, "-5", "130", "0"))
	f.price("TW", "006208", "2026-11-18", "130")
	r := f.holdings("2026-11-18")
	testdb.Require(t, r.AsOf == "2026-11-18" && len(r.Items) == 1, "result %+v", r)
	h := r.Items[0]
	testdb.Require(t, h.AccountName == "永豐" && h.Symbol == "006208" && h.Market == "TW" && h.Currency == "TWD", "item %+v", h)
	eq(t, "Quantity", h.Quantity, "15")
	eq(t, "Cost", h.Cost, "1650.75")
	eqp(t, "AvgCost", h.AvgCost, "110.05")
	eqp(t, "Price", h.Price, "130")
	testdb.Require(t, h.PriceDate == "2026-11-18" && h.PriceSource == "test", "price meta %+v", h)
	eqp(t, "MarketValue", h.MarketValue, "1950")
	eqp(t, "Unrealized", h.Unrealized, "299.25")
	eqp(t, "ReturnRate", h.ReturnRate, "0.1813")
}

func TestHoldings_SellAllThenBuy(t *testing.T) {
	f := newSfx(t)
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("006208", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "10", "100", "0"))
	f.confirmed("2026-02-10", tradeJSON(broker, etf, "-10", "110", "0"))
	r := f.holdings("2026-02-28")
	testdb.Require(t, len(r.Items) == 0, "sold out should be hidden: %+v", r.Items)
	f.confirmed("2026-03-10", tradeJSON(broker, etf, "5", "200", "0"))
	f.price("TW", "006208", "2026-03-11", "210")
	r = f.holdings("2026-03-31")
	testdb.Require(t, len(r.Items) == 1, "items %+v", r.Items)
	eq(t, "Cost", r.Items[0].Cost, "1000")
	eqp(t, "AvgCost", r.Items[0].AvgCost, "200")
	eqp(t, "Unrealized", r.Items[0].Unrealized, "50")
}

func TestHoldings_MissingPrice(t *testing.T) {
	f := newSfx(t)
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("00679B", "TW", "bond")
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "10", "30", "0"))
	r := f.holdings("2026-11-18")
	testdb.Require(t, len(r.Items) == 1, "items %+v", r.Items)
	h := r.Items[0]
	eq(t, "Cost", h.Cost, "300")
	eqp(t, "AvgCost", h.AvgCost, "30")
	testdb.Require(t, h.Price == nil && h.MarketValue == nil && h.Unrealized == nil && h.ReturnRate == nil && h.PriceDate == "" && h.PriceSource == "", "missing price %+v", h)
}

func TestHoldings_SortedAndInvalidAsOf(t *testing.T) {
	f := newSfx(t)
	b := f.account("B帳戶", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	a := f.account("A帳戶", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	x := f.inst("2330", "TW", "equity")
	y := f.inst("0050", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(b, y, "1", "10", "0"))
	f.confirmed("2026-01-10", tradeJSON(a, x, "1", "10", "0"))
	f.confirmed("2026-01-10", tradeJSON(a, y, "1", "10", "0"))
	r := f.holdings("2026-11-18")
	got := ""
	for _, h := range r.Items {
		got += h.AccountName + h.Symbol + ","
	}
	testdb.Require(t, got == "A帳戶0050,A帳戶2330,B帳戶0050,", "order %s", got)
	_, err := f.inv.Holdings(context.Background(), f.uid, "bad")
	wantApp(t, err, "invalid", "as_of")
}

func TestTrades_ListIncludesNote(t *testing.T) {
	f := newSfx(t)
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("006208", "TW", "equity")
	other := f.inst("2330", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "10", "100", "1"))
	f.confirmed("2026-02-10", fmt.Sprintf(`{"trades":[{"account_id":"%s","instrument_id":"%s","quantity":"-2","price":"110","fee":"3","tax":"2","note":"持股校正"}]}`, broker, etf))
	f.confirmed("2026-02-11", tradeJSON(broker, other, "1", "5", "0"))
	items, err := f.inv.Trades(context.Background(), f.uid, etf)
	testdb.Require(t, err == nil && len(items) == 2, "trades %v %+v", err, items)
	testdb.Require(t, items[0].Date == "2026-02-10" && items[1].Date == "2026-01-10", "order %+v", items)
	testdb.Require(t, items[0].Note == "持股校正" && items[0].AccountName == "永豐" && items[0].EventID != uuid.Nil && items[0].TradeID != uuid.Nil, "item %+v", items[0])
	eq(t, "Quantity", items[0].Quantity, "-2")
	eq(t, "Amount", items[0].Amount, "-215") // -2*110 + 3 + 2
	eq(t, "Amount buy", items[1].Amount, "1001")
}

func TestHoldings_RLS(t *testing.T) {
	f := newSfx(t)
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("006208", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "10", "100", "0"))
	other := testdb.NewUser(t, f.inv.Pool)
	r, err := f.inv.Holdings(context.Background(), other, "2026-11-18")
	testdb.Require(t, err == nil && len(r.Items) == 0, "other holdings %v %+v", err, r.Items)
	items, err := f.inv.Trades(context.Background(), other, etf)
	testdb.Require(t, err == nil && len(items) == 0, "other trades %v %+v", err, items)
}

func TestHoldings_Handler(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, auth.DevVerifier{})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer dev:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	testdb.Require(t, get("/v1/investments/holdings").Code == http.StatusBadRequest, "no as_of")
	rec := get("/v1/investments/holdings?as_of=2026-11-18")
	var body map[string]any
	testdb.Require(t, rec.Code == 200 && json.Unmarshal(rec.Body.Bytes(), &body) == nil && body["as_of"] == "2026-11-18", "holdings %d %s", rec.Code, rec.Body)
	testdb.Require(t, get("/v1/investments/trades").Code == http.StatusBadRequest, "no instrument_id")
	rec = get("/v1/investments/trades?instrument_id=" + uuid.NewString())
	testdb.Require(t, rec.Code == 200 && json.Unmarshal(rec.Body.Bytes(), &body) == nil && body["items"] != nil, "trades %d %s", rec.Code, rec.Body)
}
