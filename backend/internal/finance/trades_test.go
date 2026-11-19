package finance_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/finance/investments"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func (f *fixture) instrument(symbol, market string) uuid.UUID {
	f.t.Helper()
	cur := map[string]string{"TW": "TWD", "US": "USD"}[market]
	s := &investments.Service{Pool: f.ev.Pool}
	i, err := s.Create(context.Background(), f.uid, investments.Instrument{Symbol: symbol, Market: market, Currency: cur, AssetClass: "equity"})
	testdb.Require(f.t, err == nil, "create instrument: %v", err)
	return i.ID
}

func trade(acct, inst uuid.UUID, qty string) string {
	return fmt.Sprintf(`{"account_id":"%s","instrument_id":"%s","quantity":"%s","price":"100","fee":"20","tax":"0"}`, acct, inst, qty)
}

func trades(ts ...string) string {
	out := `{"trades":[`
	for i, t := range ts {
		if i > 0 {
			out += ","
		}
		out += t
	}
	return out + `]}`
}

func (f *fixture) postedTrades(eventID uuid.UUID) int {
	f.t.Helper()
	var n int
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(),
			`SELECT count(*) FROM finance.posted_investment_trades WHERE event_id=$1`, eventID).Scan(&n)
	})
	testdb.Require(f.t, err == nil, "posted trades: %v", err)
	return n
}

func TestTrades_DraftAndConfirm(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage)
	etf := f.instrument("006208", "TW")
	ev := f.draftOn("general", "2026-11-01", trades(trade(broker, etf, "100")))
	got, err := f.ev.Confirm(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	testdb.Require(t, f.postedTrades(ev.ID) == 1, "want 1 posted trade")

	got, err = f.ev.Get(ctx, f.uid, got.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	l := readLines(t, got)
	testdb.Require(t, len(l.Trades) == 1, "trades %s", got.Payload["finance"])
	tr := l.Trades[0]
	testdb.Require(t, tr.ID != nil && *tr.ID == f.lineID("investment_trades", ev.ID, ""), "trade id %v", tr.ID)
	testdb.Require(t, tr.AccountID == broker && tr.InstrumentID == etf, "trade %+v", tr)
	testdb.Require(t, tr.Quantity.Equal(decimal.NewFromInt(100)) && tr.Price.Equal(decimal.NewFromInt(100)) &&
		tr.Fee.Equal(decimal.NewFromInt(20)) && tr.Tax.IsZero(), "trade %+v", tr)
}

func TestTrades_AccountMustBeBrokerage(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	etf := f.instrument("006208", "TW")
	_, err := f.draft(trades(trade(cash, etf, "100")))
	wantApp(t, err, "invalid", "trades[0].account_id")
}

func TestTrades_InstrumentCurrencyMustMatchAccount(t *testing.T) {
	f := setup(t)
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage)
	vt := f.instrument("VT", "US")
	_, err := f.draft(trades(trade(broker, vt, "10")))
	wantApp(t, err, "invalid", "trades[0].instrument_id")
}

func TestTrades_CannotSellMoreThanHeld(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage)
	etf := f.instrument("006208", "TW")
	f.confirmed("2026-03-01", trades(trade(broker, etf, "100")))

	bad := f.draftOn("general", "2026-04-01", trades(trade(broker, etf, "-150")))
	_, err := f.ev.Confirm(ctx, f.uid, bad.ID)
	wantApp(t, err, "invalid", "trades[0].quantity")

	ok := f.draftOn("general", "2026-04-01", trades(trade(broker, etf, "-100")))
	_, err = f.ev.Confirm(ctx, f.uid, ok.ID)
	testdb.Require(t, err == nil, "sell all: %v", err)
}

func TestTrades_SellBeforeBuyDateIsInvalid(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage)
	etf := f.instrument("006208", "TW")
	f.confirmed("2026-03-01", trades(trade(broker, etf, "100")))

	early := f.draftOn("general", "2026-02-01", trades(trade(broker, etf, "-50")))
	_, err := f.ev.Confirm(ctx, f.uid, early.ID)
	wantApp(t, err, "invalid", "trades[0].quantity")
}

func TestIncome_BasketAccountMustBeHoldingsMode(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mode := accounts.BasketAccount
	whole, err := f.acc.Create(ctx, f.uid, accounts.Account{Name: "複委託", Type: accounts.TypeBrokerage, Currency: "TWD", BasketMode: &mode})
	testdb.Require(t, err == nil, "create account: %v", err)
	_, err = f.draft(fmt.Sprintf(`{"incomes":[{"amount":"500","category_id":"%s","basket_account_id":"%s"}]}`, f.pay, whole.ID))
	wantApp(t, err, "invalid", "incomes[0].basket_account_id")

	holdings := f.account("永豐", "TWD", accounts.TypeBrokerage)
	ev, err := f.draft(fmt.Sprintf(`{"incomes":[{"amount":"500","category_id":"%s","basket_account_id":"%s"}]}`, f.pay, holdings))
	testdb.Require(t, err == nil, "holdings basket: %v", err)
	l := readLines(t, ev)
	testdb.Require(t, len(l.Incomes) == 1 && l.Incomes[0].BasketAccountID != nil && *l.Incomes[0].BasketAccountID == holdings,
		"incomes %s", ev.Payload["finance"])
}

func TestAmend_TradeQuantityRechecksHoldings(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage)
	etf := f.instrument("006208", "TW")
	buy := f.confirmed("2026-03-01", trades(trade(broker, etf, "100")))
	f.confirmed("2026-04-01", trades(trade(broker, etf, "-100")))
	buyID := f.lineID("investment_trades", buy.ID, "")

	bad := f.mustAmendDraft("2026-11-15", one("investment_trade", buyID, "update", `{"quantity":"80"}`))
	_, err := f.ev.Confirm(ctx, f.uid, bad.ID)
	testdb.Require(t, err != nil && contains(err, "賣出股數超過持有股數"), "want holdings error, got %v", err)
	wantApp(t, err, "invalid", "amendments[0].set.quantity")

	ok := f.mustAmendDraft("2026-11-15", one("investment_trade", buyID, "update", `{"quantity":"120"}`))
	_, err = f.ev.Confirm(ctx, f.uid, ok.ID)
	testdb.Require(t, err == nil, "confirm amendment: %v", err)
	cs := f.changes(ok.ID)
	testdb.Require(t, len(cs) == 1 && cs[0].table == "finance.investment_trades" && cs[0].target == buyID, "changes %+v", cs)
	testdb.Require(t, cs[0].before["quantity"] == "100" && cs[0].after["quantity"] == "120", "before %v after %v", cs[0].before, cs[0].after)
}
