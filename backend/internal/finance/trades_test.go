package finance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/finance/accounts"
	"keel/internal/finance/investments"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func (f *fixture) instrument(symbol, market, assetClass, name string) uuid.UUID {
	f.t.Helper()
	cur := map[string]string{"TW": "TWD", "US": "USD"}[market]
	s := &investments.Service{Pool: f.ev.Pool}
	i, err := s.Create(context.Background(), f.uid, investments.Instrument{Symbol: symbol, Market: market, Currency: cur, AssetClass: assetClass, Name: name})
	testdb.Require(f.t, err == nil, "create instrument: %v", err)
	return i.ID
}

// trade 以代號產生一筆交易（新代號視為股票）。
func trade(acct uuid.UUID, symbol, qty string) string {
	return tradeSym(acct, symbol, "equity", qty)
}

// tradeSym 以代號與股債類別產生一筆交易；assetClass 為空時不帶該欄位。
func tradeSym(acct uuid.UUID, symbol, assetClass, qty string) string {
	ac := ""
	if assetClass != "" {
		ac = fmt.Sprintf(`,"asset_class":"%s"`, assetClass)
	}
	return fmt.Sprintf(`{"account_id":"%s","symbol":"%s"%s,"quantity":"%s","price":"100","fee":"20","tax":"0"}`, acct, symbol, ac, qty)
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

// instruments 回傳目前使用者的所有標的。
func (f *fixture) instruments() []investments.Instrument {
	f.t.Helper()
	list, err := (&investments.Service{Pool: f.ev.Pool}).List(context.Background(), f.uid)
	testdb.Require(f.t, err == nil, "list instruments: %v", err)
	return list
}

func TestTrades_DraftAndConfirm(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage)
	etf := "006208"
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
	testdb.Require(t, tr.AccountID == broker && tr.Symbol == etf, "trade %+v", tr)
	testdb.Require(t, tr.Quantity.Equal(decimal.NewFromInt(100)) && tr.Price.Equal(decimal.NewFromInt(100)) &&
		tr.Fee.Equal(decimal.NewFromInt(20)) && tr.Tax.IsZero(), "trade %+v", tr)
}

func TestTrades_AccountMustBeBrokerage(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	_, err := f.draft(trades(trade(cash, "006208", "100")))
	wantApp(t, err, "invalid", "trades[0].account_id")
	testdb.Require(t, len(f.instruments()) == 0, "不得先建立標的：%+v", f.instruments())
}

func TestTrades_SymbolCreatesInstrument(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage)
	ev, err := f.draft(trades(`{"account_id":"` + broker.String() + `","symbol":"006208","asset_class":"equity","name":"富邦台50","quantity":"100","price":"100"}`))
	testdb.Require(t, err == nil, "draft: %v", err)
	tr := readLines(t, ev).Trades[0]
	testdb.Require(t, tr.Symbol == "006208" && tr.AssetClass == "equity" && tr.Name == "富邦台50" && tr.NewInstrument, "trade %+v", tr)
	list := f.instruments()
	testdb.Require(t, len(list) == 1 && list[0].ID == tr.InstrumentID && list[0].Market == "TW" && list[0].Currency == "TWD",
		"instruments %+v", list)

	_, err = f.ev.Confirm(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	got, err := f.ev.Get(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	testdb.Require(t, !readLines(t, got).Trades[0].NewInstrument, "已入帳後不再是新標的：%s", got.Payload["finance"])
}

func TestTrades_MarketFollowsAccountCurrency(t *testing.T) {
	f := setup(t)
	usd := f.account("Firstrade", "USD", accounts.TypeBrokerage)
	ev, err := f.draft(trades(trade(usd, "vt", "10")))
	testdb.Require(t, err == nil, "draft: %v", err)
	tr := readLines(t, ev).Trades[0]
	list := f.instruments()
	testdb.Require(t, tr.Symbol == "VT" && len(list) == 1 && list[0].Market == "US" && list[0].Currency == "USD", "trade %+v list %+v", tr, list)
}

func TestTrades_SameNewSymbolTwiceOneInstrument(t *testing.T) {
	f := setup(t)
	usd := f.account("Firstrade", "USD", accounts.TypeBrokerage)
	ev, err := f.draft(trades(trade(usd, "VT", "10"), trade(usd, "VT", "5")))
	testdb.Require(t, err == nil, "draft: %v", err)
	l := readLines(t, ev)
	testdb.Require(t, len(l.Trades) == 2 && l.Trades[0].InstrumentID == l.Trades[1].InstrumentID, "trades %+v", l.Trades)
	testdb.Require(t, len(f.instruments()) == 1, "instruments %+v", f.instruments())
}

// 已有入帳交易的代號，草稿給了不同股債類別也不改動既有標的。
func TestTrades_ExistingSymbolKeepsAttributes(t *testing.T) {
	f := setup(t)
	usd := f.account("Firstrade", "USD", accounts.TypeBrokerage)
	vt := f.instrument("VT", "US", "equity", "全世界")
	f.confirmed("2026-10-01", trades(tradeSym(usd, "VT", "", "5")))
	ev, err := f.draft(trades(tradeSym(usd, "VT", "bond", "10")))
	testdb.Require(t, err == nil, "draft: %v", err)
	tr := readLines(t, ev).Trades[0]
	testdb.Require(t, tr.InstrumentID == vt && tr.AssetClass == "equity" && tr.Name == "全世界", "trade %+v", tr)
}

func TestTrades_NewSymbolRequiresAssetClass(t *testing.T) {
	f := setup(t)
	usd := f.account("Firstrade", "USD", accounts.TypeBrokerage)
	_, err := f.draft(trades(tradeSym(usd, "VT", "", "10")))
	wantApp(t, err, "invalid", "trades[0].asset_class")
}

func TestTrades_SymbolRequired(t *testing.T) {
	f := setup(t)
	usd := f.account("Firstrade", "USD", accounts.TypeBrokerage)
	vt := f.instrument("VT", "US", "equity", "")
	_, err := f.draft(trades(fmt.Sprintf(`{"account_id":"%s","instrument_id":"%s","quantity":"10","price":"100"}`, usd, vt)))
	wantApp(t, err, "invalid", "trades[0].symbol")
}

func TestTrades_RewriteReadBackPayload(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	usd := f.account("Firstrade", "USD", accounts.TypeBrokerage)
	ev, err := f.draft(trades(trade(usd, "VT", "10")))
	testdb.Require(t, err == nil, "draft: %v", err)
	before := readLines(t, ev).Trades[0]
	got, err := f.ev.ReplaceDraft(ctx, f.uid, ev.ID, events.CreateInput{
		Kind: "general", OccurredOn: "2026-11-02", Source: events.Source{Type: "manual"},
		Payload: map[string]json.RawMessage{"finance": ev.Payload["finance"]},
	})
	testdb.Require(t, err == nil, "rewrite read-back payload: %v", err)
	after := readLines(t, got).Trades[0]
	testdb.Require(t, after.InstrumentID == before.InstrumentID && len(f.instruments()) == 1, "before %+v after %+v", before, after)
}

func TestTrades_CannotSellMoreThanHeld(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage)
	etf := "006208"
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
	etf := "006208"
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
	etf := "006208"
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

// 捨棄草稿後重記同一個代號：標的還沒有已入帳交易，採用新的股債類別與名稱。
func TestTrades_DiscardThenRedraftUsesNewAttributes(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	usd := f.account("Firstrade", "USD", accounts.TypeBrokerage)
	ev, err := f.draft(trades(tradeSym(usd, "BWX", "equity", "10")))
	testdb.Require(t, err == nil, "draft: %v", err)
	testdb.Require(t, f.ev.Discard(ctx, f.uid, ev.ID) == nil, "discard")

	ev, err = f.draft(trades(`{"account_id":"` + usd.String() + `","symbol":"BWX","asset_class":"bond","name":"國際公債","quantity":"10","price":"22"}`))
	testdb.Require(t, err == nil, "redraft: %v", err)
	tr := readLines(t, ev).Trades[0]
	testdb.Require(t, tr.AssetClass == "bond" && tr.Name == "國際公債" && tr.NewInstrument, "trade %+v", tr)

	// 沒給屬性時不覆寫成空值。
	ev, err = f.draft(trades(tradeSym(usd, "BWX", "", "1")))
	testdb.Require(t, err == nil, "draft without attrs: %v", err)
	tr = readLines(t, ev).Trades[0]
	testdb.Require(t, tr.AssetClass == "bond" && tr.Name == "國際公債", "trade %+v", tr)
}

// 已關閉的證券帳戶 + 新代號但未給 asset_class：先回報帳戶已關閉，不是 asset_class。
func TestResolveInstruments_ClosedAccountReportedFirst(t *testing.T) {
	f := setup(t)
	usd := f.account("Firstrade", "USD", accounts.TypeBrokerage)
	closed := "closed"
	_, err := f.acc.Update(context.Background(), f.uid, usd, nil, nil, &closed)
	testdb.Require(t, err == nil, "close account: %v", err)
	_, err = f.draft(trades(tradeSym(usd, "VT", "", "10")))
	wantApp(t, err, "invalid", "trades[0].account_id")
}

// 回歸測試：捨棄含某代號交易的草稿後，該代號不再出現在 active_symbols。
func TestActiveSymbols_DiscardedDraftExcluded(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	usd := f.account("Firstrade", "USD", accounts.TypeBrokerage)
	ev, err := f.draft(trades(trade(usd, "BWX", "10")))
	testdb.Require(t, err == nil, "draft: %v", err)
	symbols := func() []string {
		rows, err := f.ev.Pool.Query(ctx, `SELECT symbol FROM finance.active_symbols('US')`)
		testdb.Require(t, err == nil, "query: %v", err)
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			testdb.Require(t, rows.Scan(&s) == nil, "scan")
			out = append(out, s)
		}
		return out
	}
	testdb.Require(t, slices.Contains(symbols(), "BWX"), "draft symbol should be active: %v", symbols())
	testdb.Require(t, f.ev.Discard(ctx, f.uid, ev.ID) == nil, "discard")
	testdb.Require(t, !slices.Contains(symbols(), "BWX"), "discarded symbol still active: %v", symbols())
}
