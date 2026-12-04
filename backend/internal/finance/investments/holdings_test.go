package investments_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/auth/authtest"
	"keel/internal/finance/accounts"
	"keel/internal/finance/investments"
	"keel/internal/platform/db"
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
	// 帳戶依建立時的預設順序（B 先建、排前面），不是名稱順序；同帳戶內依代號
	testdb.Require(t, got == "B帳戶0050,A帳戶0050,A帳戶2330,", "order %s", got)
	// 自訂順序改成 A 先：帳戶的列仍相連
	testdb.Require(t, f.acc.Reorder(context.Background(), f.uid, accounts.TypeBrokerage, []uuid.UUID{a, b}) == nil, "reorder")
	got = ""
	for _, h := range f.holdings("2026-11-18").Items {
		got += h.AccountName + h.Symbol + ","
	}
	testdb.Require(t, got == "A帳戶0050,A帳戶2330,B帳戶0050,", "custom order %s", got)
	_, err := f.inv.Holdings(context.Background(), f.uid, "bad")
	wantApp(t, err, "invalid", "as_of")
}

func TestTrades_ListIncludesNote(t *testing.T) {
	f := newSfx(t)
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("006208", "TW", "equity")
	other := f.inst("2330", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "10", "100", "1"))
	f.confirmed("2026-02-10", fmt.Sprintf(`{"trades":[{"account_id":"%s","symbol":"%s","quantity":"-2","price":"110","fee":"3","tax":"2","note":"持股校正"}]}`, broker, symbolOf(etf)))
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
	h := server.New(pool, authtest.Verifier{})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	testdb.Require(t, get("/v1/investments/holdings").Code == http.StatusBadRequest, "no as_of")
	rec := get("/v1/investments/holdings?as_of=2026-11-18")
	var body map[string]any
	testdb.Require(t, rec.Code == 200 && json.Unmarshal(rec.Body.Bytes(), &body) == nil && body["as_of"] == "2026-11-18", "holdings %d %s", rec.Code, rec.Body)
	testdb.Require(t, get("/v1/investments/holdings?as_of=2026-11-18&include_closed=1").Code == 200, "include_closed")
	testdb.Require(t, get("/v1/investments/trades").Code == http.StatusBadRequest, "no instrument_id")
	rec = get("/v1/investments/trades?instrument_id=" + uuid.NewString())
	testdb.Require(t, rec.Code == 200 && json.Unmarshal(rec.Body.Bytes(), &body) == nil && body["items"] != nil, "trades %d %s", rec.Code, rec.Body)
}

func TestHoldings_OversellCapsCost(t *testing.T) {
	f := newSfx(t)
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("00679B", "TW", "bond")
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "10", "100", "0"))
	f.confirmed("2026-01-20", tradeJSON(broker, etf, "10", "100", "0"))
	f.confirmed("2026-02-10", tradeJSON(broker, etf, "-20", "110", "0"))
	f.confirmed("2026-03-10", tradeJSON(broker, etf, "25", "120", "0"))
	// 作廢較早的一筆買進（例如校正），使賣出超過持有股數。
	err := db.WithUserTx(context.Background(), f.inv.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE finance.investment_trades SET voided_at = now() WHERE quantity = 10 AND price = 100 AND event_id IN (SELECT id FROM core.events WHERE occurred_on = '2026-01-20')`)
		return err
	})
	testdb.Require(t, err == nil, "void: %v", err)
	r := f.holdings("2026-03-31")
	testdb.Require(t, len(r.Items) == 1, "items %+v", r.Items)
	eq(t, "Quantity", r.Items[0].Quantity, "15")
	eq(t, "Cost", r.Items[0].Cost, "3000")
	eqp(t, "AvgCost", r.Items[0].AvgCost, "200")
	// 超賣後股數為負：成本為 0，avg_cost 為 null。
	r = f.holdings("2026-02-28")
	testdb.Require(t, len(r.Items) == 1 && r.Items[0].AvgCost == nil, "oversold %+v", r.Items)
	eq(t, "Cost oversold", r.Items[0].Cost, "0")
}

func TestHoldings_SameDayOrderStable(t *testing.T) {
	f := newSfx(t)
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("006208", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "10", "100", "0"))
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "10", "200", "0"))
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "-10", "150", "0"))
	r := f.holdings("2026-01-31")
	testdb.Require(t, len(r.Items) == 1, "items %+v", r.Items)
	eq(t, "Quantity", r.Items[0].Quantity, "10")
	eq(t, "Cost", r.Items[0].Cost, "1500") // (1000+2000) * 10/20
}

func TestHoldings_IncludeClosed(t *testing.T) {
	f := newSfx(t)
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("006208", "TW", "equity")
	gone := f.inst("2330", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(broker, etf, "10", "100", "0"))
	f.confirmed("2026-01-10", tradeJSON(broker, gone, "5", "50", "0"))
	f.confirmed("2026-02-10", tradeJSON(broker, gone, "-5", "60", "0"))
	r, err := f.inv.HoldingsIncludingClosed(context.Background(), f.uid, "2026-11-18")
	testdb.Require(t, err == nil && len(r.Items) == 2, "items %v %+v", err, r.Items)
	testdb.Require(t, r.Items[0].Symbol == "006208" && r.Items[1].Symbol == "2330", "order %+v", r.Items)
	z := r.Items[1]
	eq(t, "Quantity", z.Quantity, "0")
	eq(t, "Cost", z.Cost, "0")
	testdb.Require(t, z.InstrumentID == gone && z.AvgCost == nil && z.MarketValue == nil, "closed %+v", z)
	r = f.holdings("2026-11-18")
	testdb.Require(t, len(r.Items) == 1, "default hides closed %+v", r.Items)
}
