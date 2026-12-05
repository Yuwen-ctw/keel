package investments_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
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
	eqp(t, "quantity", it.Quantity, "15")
	eqp(t, "avg cost", it.AvgCost, "26.666667") // 400/15 四捨五入 6 位
	eqp(t, "unrealized", it.Unrealized, "50")
}

func TestMarkets_AccountModeListsHoldingsAndCash(t *testing.T) {
	f := newSfx(t)
	f.scenarioA()
	ft := f.scenarioB()
	us := findMarket(t, f.withMarkets("2026-11-18"), "US")
	testdb.Require(t, len(us.Items) == 2, "items %+v", us.Items)
	vt, cash := us.Items[0], us.Items[1]
	testdb.Require(t, vt.Kind == "holding" && vt.Symbol == "VT" && vt.InstrumentID != nil && vt.AccountID == nil, "vt %+v", vt)
	eqp(t, "vt quantity", vt.Quantity, "20")
	eqp(t, "vt avg cost", vt.AvgCost, "120")
	eqp(t, "vt mv", vt.MarketValue, "2600")
	eqp(t, "vt unrealized", vt.Unrealized, "200")
	eqp(t, "vt return", vt.ReturnRate, "0.0833")
	testdb.Require(t, cash.Kind == "cash" && cash.AccountID != nil && *cash.AccountID == ft && cash.InstrumentID == nil && cash.Name == "Firstrade", "cash %+v", cash)
	eqp(t, "cash mv", cash.MarketValue, "2600")
	testdb.Require(t, cash.Unrealized == nil && cash.ReturnRate == nil && cash.Quantity == nil && cash.AvgCost == nil, "cash %+v", cash)
}

func TestMarkets_MergeAcrossModes(t *testing.T) {
	f := newSfx(t)
	ft := f.account("Firstrade", "USD", accounts.TypeBrokerage, accounts.BasketAccount)
	vt := f.inst("VT", "US", "equity")
	f.confirmed("2026-02-02", tradeJSON(ft, vt, "20", "120", "0"))
	f.confirmed("2026-11-18", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"2600"}]}`, ft))
	f.price("US", "VT", "2026-11-17", "130")
	f.rate("2026-11-18", "31.5")
	h := f.account("Schwab", "USD", accounts.TypeBrokerage, accounts.BasketHoldings)
	f.confirmed("2026-03-01", tradeJSON(h, vt, "10", "126", "0")) // 成本 1260
	us := findMarket(t, f.withMarkets("2026-11-18"), "US")
	testdb.Require(t, len(us.Items) == 2 && us.Items[0].Symbol == "VT" && us.Items[1].Kind == "cash", "items %+v", us.Items)
	merged := us.Items[0]
	eqp(t, "quantity", merged.Quantity, "30")
	eqp(t, "avg cost", merged.AvgCost, "122") // (2400+1260)/30
	eqp(t, "mv", merged.MarketValue, "3900")
	eqp(t, "unrealized", merged.Unrealized, "240")
}

func TestMarkets_CashZeroOrMissingOmitted(t *testing.T) {
	f := newSfx(t)
	bank := f.account("美元活存", "USD", accounts.TypeCash, "")
	noSnap := f.account("複委託", "USD", accounts.TypeBrokerage, accounts.BasketAccount)
	zero := f.account("嘉信", "USD", accounts.TypeBrokerage, accounts.BasketAccount)
	for _, to := range []uuid.UUID{noSnap, zero} {
		f.confirmed("2026-02-01", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"1000","amount_to":"1000"}]}`, bank, to))
	}
	f.confirmed("2026-11-18", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"0"}]}`, zero))
	f.rate("2026-11-18", "31.5")
	us := findMarket(t, f.withMarkets("2026-11-18"), "US")
	testdb.Require(t, len(us.Items) == 0, "items %+v", us.Items)
}

func TestMarkets_Closed(t *testing.T) {
	f := newSfx(t)
	broker := f.scenarioA()
	etf := f.inst("0050", "TW", "equity")
	f.confirmed("2026-05-01", tradeJSON(broker, etf, "10", "30", "0"))
	f.confirmed("2026-06-01", tradeJSON(broker, etf, "-10", "35", "0"))
	m := findMarket(t, f.withMarkets("2026-11-18"), "TW")
	testdb.Require(t, len(m.Items) == 1 && m.Items[0].Symbol == "006208", "items %+v", m.Items)
	testdb.Require(t, len(m.Closed) == 1 && m.Closed[0].InstrumentID == etf && m.Closed[0].Symbol == "0050", "closed %+v", m.Closed)
}

func TestMarkets_PartlyClosedNotInClosed(t *testing.T) {
	f := newSfx(t)
	a := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	b := f.account("元大", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("0050", "TW", "equity")
	f.confirmed("2026-01-10", tradeJSON(a, etf, "10", "25", "0"))
	f.confirmed("2026-01-11", tradeJSON(a, etf, "-10", "28", "0"))
	f.confirmed("2026-01-12", tradeJSON(b, etf, "4", "25", "0"))
	f.price("TW", "0050", "2026-11-18", "30")
	m := findMarket(t, f.withMarkets("2026-11-18"), "TW")
	testdb.Require(t, len(m.Items) == 1, "items %+v", m.Items)
	eqp(t, "quantity", m.Items[0].Quantity, "4")
	testdb.Require(t, m.Closed != nil && len(m.Closed) == 0, "closed %+v", m.Closed)
}

func TestMarkets_MissingPriceNulls(t *testing.T) {
	f := newSfx(t)
	h := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	e := f.inst("00679B", "TW", "bond")
	f.confirmed("2026-05-01", tradeJSON(h, e, "10", "30", "0"))
	m := findMarket(t, f.withMarkets("2026-11-18"), "TW")
	testdb.Require(t, len(m.Items) == 1, "items %+v", m.Items)
	it := m.Items[0]
	testdb.Require(t, it.MarketValue == nil && it.Unrealized == nil && it.ReturnRate == nil, "item %+v", it)
	eqp(t, "quantity", it.Quantity, "10")
	eqp(t, "avg cost", it.AvgCost, "30")
}

func TestMarkets_HoldingsSortedThenCash(t *testing.T) {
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
	testdb.Require(t, len(m.Items) == 2 && m.Items[0].Symbol == "0050" && m.Items[1].Symbol == "2330", "items %+v", m.Items)
	f.confirmed("2026-11-18", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"1000"}]}`, acct))
	m = findMarket(t, f.withMarkets("2026-11-18"), "TW")
	testdb.Require(t, len(m.Items) == 3 && m.Items[2].Kind == "cash" && m.Items[2].Name == "複委託", "items %+v", m.Items)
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

// 賣超無法經確認流程產生，直接寫入負股數交易。
func TestMarkets_OversoldAccountIgnoredWhenOtherPositive(t *testing.T) {
	f := newSfx(t)
	a := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	b := f.account("元大", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("0050", "TW", "equity")
	seedTrade(t, f.inv, f.uid, a, etf, "-5", "confirmed", false) // A 賣超到 -5
	f.confirmed("2026-01-11", tradeJSON(b, etf, "5", "20", "0"))
	f.price("TW", "0050", "2026-11-18", "30")
	m := findMarket(t, f.withMarkets("2026-11-18"), "TW")
	testdb.Require(t, len(m.Items) == 1 && len(m.Closed) == 0, "items %+v closed %+v", m.Items, m.Closed)
	eqp(t, "quantity", m.Items[0].Quantity, "5")
	eqp(t, "avg cost", m.Items[0].AvgCost, "20")
	eqp(t, "mv", m.Items[0].MarketValue, "150")
	eqp(t, "unrealized", m.Items[0].Unrealized, "50")
}

func TestMarkets_OversoldIgnoredAverageCost(t *testing.T) {
	f := newSfx(t)
	a := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	b := f.account("元大", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("0050", "TW", "equity")
	seedTrade(t, f.inv, f.uid, a, etf, "-5", "confirmed", false)
	f.confirmed("2026-01-11", tradeJSON(b, etf, "10", "100", "0")) // 成本 1000
	f.price("TW", "0050", "2026-11-18", "110")
	m := findMarket(t, f.withMarkets("2026-11-18"), "TW")
	eqp(t, "quantity", m.Items[0].Quantity, "10")
	eqp(t, "avg cost", m.Items[0].AvgCost, "100")
	eqp(t, "unrealized", m.Items[0].Unrealized, "100")
}

func TestMarkets_AllNegativeListedWithoutAvgCost(t *testing.T) {
	f := newSfx(t)
	a := f.account("永豐", "TWD", accounts.TypeBrokerage, accounts.BasketHoldings)
	etf := f.inst("0050", "TW", "equity")
	seedTrade(t, f.inv, f.uid, a, etf, "-5", "confirmed", false)
	f.price("TW", "0050", "2026-11-18", "30")
	m := findMarket(t, f.withMarkets("2026-11-18"), "TW")
	testdb.Require(t, len(m.Items) == 1 && len(m.Closed) == 0, "items %+v closed %+v", m.Items, m.Closed)
	it := m.Items[0]
	eqp(t, "quantity", it.Quantity, "-5")
	testdb.Require(t, it.AvgCost == nil && it.Unrealized == nil && it.ReturnRate == nil, "item %+v", it)
}
