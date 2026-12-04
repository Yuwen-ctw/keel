package investments_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/finance/investments"
	"keel/internal/platform/testdb"
)

func (f *sfx) withMarkets(asOf string) investments.SummaryWithMarkets {
	f.t.Helper()
	s, err := f.inv.SummaryWithMarkets(context.Background(), f.uid, asOf)
	testdb.Require(f.t, err == nil, "summary with markets: %v", err)
	return s
}

func findMarket(t *testing.T, s investments.SummaryWithMarkets, market string) investments.Market {
	t.Helper()
	for _, m := range s.Markets {
		if m.Market == market {
			return m
		}
	}
	t.Fatalf("market %s not found in %+v", market, s.Markets)
	return investments.Market{}
}

func TestMarkets_SplitByCurrency(t *testing.T) {
	f := newSfx(t)
	f.scenarioA()
	f.scenarioB()
	s := f.withMarkets("2026-11-18")
	testdb.Require(t, len(s.Markets) == 2 && s.Markets[0].Market == "TW" && s.Markets[1].Market == "US", "markets %+v", s.Markets)
	tw, us := s.Markets[0], s.Markets[1]
	testdb.Require(t, tw.Currency == "TWD" && us.Currency == "USD", "currencies %s %s", tw.Currency, us.Currency)
	eqp(t, "TW total", tw.TotalValue, "24000")
	eqp(t, "TW total twd", tw.TotalValueTWD, "24000")
	eqp(t, "US total", us.TotalValue, "5200")
	eqp(t, "US total twd", us.TotalValueTWD, "163800") // 5200 × 31.5
	testdb.Require(t, len(s.Baskets) == 2 && s.Fx != nil, "summary part %+v", s.Summary)
}

func TestMarkets_USMissingFxTWDNull(t *testing.T) {
	f := newSfx(t)
	ft := f.account("Firstrade", "USD", accounts.TypeBrokerage, accounts.BasketHoldings)
	vt := f.inst("VT", "US", "equity")
	f.confirmed("2026-02-02", tradeJSON(ft, vt, "20", "120", "0"))
	f.price("US", "VT", "2026-11-17", "130")
	s := f.withMarkets("2026-11-18")
	us := findMarket(t, s, "US")
	eqp(t, "US total", us.TotalValue, "2600")
	testdb.Require(t, us.TotalValueTWD == nil && s.MissingFx, "twd %v missingFx %v", us.TotalValueTWD, s.MissingFx)
}

func TestMarkets_OnlyTW(t *testing.T) {
	f := newSfx(t)
	f.scenarioA()
	s := f.withMarkets("2026-11-18")
	testdb.Require(t, len(s.Markets) == 1 && s.Markets[0].Market == "TW", "markets %+v", s.Markets)
	testdb.Require(t, len(s.Markets[0].Items) == 1 && s.Markets[0].Items[0].Kind == "holding" && s.Markets[0].Items[0].Symbol == "006208", "items %+v", s.Markets[0].Items)
}

func TestMarkets_Empty(t *testing.T) {
	f := newSfx(t)
	s := f.withMarkets("2026-11-18")
	testdb.Require(t, s.Markets != nil && len(s.Markets) == 0, "markets %+v", s.Markets)
}

func TestMarkets_MergeSameInstrument(t *testing.T) {
	f := newSfx(t)
	a := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	b := f.account("元大", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("0050", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(a, etf, "4", "25", "0"))  // 成本 100，市值 120
	f.confirmed("2026-01-11", tradeJSON(b, etf, "11", "27", "3")) // 成本 297 + 3 = 300，市值 330
	f.price("TW", "0050", "2026-11-18", "30")
	m := findMarket(t, f.withMarkets("2026-11-18"), "TW")
	testdb.Require(t, len(m.Items) == 1, "items %+v", m.Items)
	it := m.Items[0]
	testdb.Require(t, it.Kind == "holding" && it.Symbol == "0050" && it.InstrumentID != nil && it.AccountID == nil, "item %+v", it)
	eqp(t, "mv", it.MarketValue, "450")
	eqp(t, "return", it.ReturnRate, "0.125") // (450-400)/400；帳戶各自為 0.2 與 0.1，平均會得到 0.15
}

func TestMarkets_AccountModeOneRow(t *testing.T) {
	f := newSfx(t)
	f.scenarioA()
	ft := f.scenarioB()
	us := findMarket(t, f.withMarkets("2026-11-18"), "US")
	testdb.Require(t, len(us.Items) == 1, "items %+v", us.Items)
	it := us.Items[0]
	testdb.Require(t, it.Kind == "account" && it.AccountID != nil && *it.AccountID == ft && it.InstrumentID == nil && it.Name == "Firstrade", "item %+v", it)
	eqp(t, "mv", it.MarketValue, "5200")
	eqp(t, "return", it.ReturnRate, "0.04")
}

func TestMarkets_HoldingsSortedThenAccounts(t *testing.T) {
	f := newSfx(t)
	bank := f.account("台幣活存", "TWD", accounts.TypeCash, "")
	acct := f.account("複委託", "TWD", accounts.TypeBrokerage, accounts.BasketAccount)
	f.confirmed("2026-02-01", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"1000","amount_to":"1000"}]}`, bank, acct))
	h := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	z := f.inst("2330", "TW", "equity")
	e := f.inst("0050", "TW", "equity")
	f.confirmed("2026-03-01", tradeJSON(h, z, "1", "500", "0"))
	f.confirmed("2026-03-01", tradeJSON(h, e, "1", "100", "0"))
	f.price("TW", "2330", "2026-11-18", "600")
	f.price("TW", "0050", "2026-11-18", "110")
	m := findMarket(t, f.withMarkets("2026-11-18"), "TW")
	testdb.Require(t, len(m.Items) == 3 && m.Items[0].Symbol == "0050" && m.Items[1].Symbol == "2330" && m.Items[2].Kind == "account", "items %+v", m.Items)
}

func TestMarkets_ReturnAndXIRRFromMergedFlows(t *testing.T) {
	f := newSfx(t)
	f.scenarioA()
	b := f.account("元大", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("0050", "TW", "equity")
	f.confirmed("2026-03-01", tradeJSON(b, etf, "10", "50", "0"))
	f.price("TW", "0050", "2026-11-18", "120")
	m := findMarket(t, f.withMarkets("2026-11-18"), "TW")
	// 流入 10020 + 11020 + 500、流出 600；總值 24000 + 1200
	eqp(t, "total", m.TotalValue, "25200")
	eqp(t, "return", m.ReturnRate, "0.1978") // (25200 + 600 - 21540) / 21540
	want := investments.XIRR([]investments.CashFlow{
		{Date: "2026-01-10", Amount: decimal.NewFromInt(-10020)},
		{Date: "2026-03-01", Amount: decimal.NewFromInt(-500)},
		{Date: "2026-04-10", Amount: decimal.NewFromInt(-11020)},
		{Date: "2026-07-20", Amount: decimal.NewFromInt(600)},
		{Date: "2026-11-18", Amount: decimal.NewFromInt(25200)},
	})
	testdb.Require(t, want != nil && m.XIRR != nil && m.XIRR.Equal(*want), "xirr %v want %v", m.XIRR, want)
}

func TestMarkets_MissingPrice(t *testing.T) {
	f := newSfx(t)
	broker := f.scenarioA()
	never := f.inst("00679B", "TW", "bond")
	f.confirmed("2026-05-01", tradeJSON(broker, never, "10", "30", "0"))
	s := f.withMarkets("2026-11-18")
	m := findMarket(t, s, "TW")
	testdb.Require(t, s.Incomplete, "incomplete")
	testdb.Require(t, m.TotalValue == nil && m.TotalValueTWD == nil && m.ReturnRate == nil && m.XIRR == nil, "market %+v", m)
	var found bool
	for _, it := range m.Items {
		if it.Symbol == "00679B" {
			found = true
			testdb.Require(t, it.MarketValue == nil && it.ReturnRate == nil, "item %+v", it)
		} else {
			testdb.Require(t, it.MarketValue != nil, "priced item %+v", it)
		}
	}
	testdb.Require(t, found, "missing-price holding must still be listed: %+v", m.Items)
}

func TestMarkets_ClosedHoldingOmitted(t *testing.T) {
	f := newSfx(t)
	broker := f.scenarioA()
	etf := f.inst("0050", "TW", "equity")
	f.confirmed("2026-05-01", tradeJSON(broker, etf, "10", "30", "0"))
	f.confirmed("2026-06-01", tradeJSON(broker, etf, "-10", "35", "0"))
	m := findMarket(t, f.withMarkets("2026-11-18"), "TW")
	testdb.Require(t, len(m.Items) == 1 && m.Items[0].Symbol == "006208", "items %+v", m.Items)
}

func TestMarkets_ZeroCostHoldingHasNoReturnRate(t *testing.T) {
	f := newSfx(t)
	h := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	e := f.inst("0050", "TW", "equity")
	f.confirmed("2026-03-01", tradeJSON(h, e, "10", "0.000001", "0")) // 成本 0.00001 四捨五入後為 0
	f.price("TW", "0050", "2026-11-18", "30")
	m := findMarket(t, f.withMarkets("2026-11-18"), "TW")
	testdb.Require(t, len(m.Items) == 1, "items %+v", m.Items)
	eqp(t, "mv", m.Items[0].MarketValue, "300")
	testdb.Require(t, m.Items[0].ReturnRate == nil, "return %v", m.Items[0].ReturnRate)
}
