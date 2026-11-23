package reports_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/auth"
	"keel/internal/finance/accounts"
	"keel/internal/finance/categories"
	"keel/internal/finance/investments"
	"keel/internal/finance/prices"
	"keel/internal/finance/reports"
	"keel/internal/market"
	"keel/internal/platform/apperr"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func (f *fixture) acct(name, cur string, typ accounts.Type) uuid.UUID {
	f.t.Helper()
	a, err := (&accounts.Service{Pool: f.pool}).Create(f.ctx, f.uid, accounts.Account{Name: name, Type: typ, Currency: cur, BasketMode: basket(typ)})
	testdb.Require(f.t, err == nil, "create account: %v", err)
	return a.ID
}

func (f *fixture) inst(sym, mkt, class string) uuid.UUID {
	f.t.Helper()
	cur := map[string]string{"TW": "TWD", "US": "USD"}[mkt]
	i, err := (&investments.Service{Pool: f.pool}).Create(f.ctx, f.uid, investments.Instrument{Symbol: sym, Market: mkt, Currency: cur, AssetClass: class})
	testdb.Require(f.t, err == nil, "create instrument: %v", err)
	return i.ID
}

func (f *fixture) price(mkt, sym, date, close string) {
	f.t.Helper()
	_, err := (&market.Store{Pool: f.pool}).UpsertPrices(f.ctx, []market.Price{{Market: mkt, Symbol: sym, Date: date, Close: decimal.RequireFromString(close), Source: "test"}})
	testdb.Require(f.t, err == nil, "upsert price: %v", err)
}

func (f *fixture) rate(date, rate string) {
	f.t.Helper()
	_, err := (&market.Store{Pool: f.pool}).UpsertRates(f.ctx, []market.Rate{{Pair: "USDTWD", Date: date, Rate: decimal.RequireFromString(rate), Source: "test"}})
	testdb.Require(f.t, err == nil, "upsert rate: %v", err)
}

func tradeLines(acct, inst uuid.UUID, qty, price, fee string) string {
	return fmt.Sprintf(`{"trades":[{"account_id":"%s","instrument_id":"%s","quantity":"%s","price":"%s","fee":"%s","tax":"0"}]}`, acct, inst, qty, price, fee)
}

// scenC 是情境 C 的帳戶代號。
type scenC struct {
	cashTWD, cashUSD, broker, policy, loan, card uuid.UUID
}

// scenarioA：台股 holdings 模式籃子，2026-11-18 市值 24,000。
func (f *fixture) scenarioA() uuid.UUID {
	f.t.Helper()
	broker := f.acct("永豐", "TWD", accounts.TypeBrokerage)
	etf := f.inst("006208", "TW", "equity")
	pay := f.category(categories.KindIncome, "股利", nil)
	f.confirmLines("general", "2026-01-10", tradeLines(broker, etf, "100", "100", "20"))
	f.confirmLines("general", "2026-04-10", tradeLines(broker, etf, "100", "110", "20"))
	f.confirmLines("general", "2026-07-20", fmt.Sprintf(`{"incomes":[{"amount":"600","category_id":"%s","basket_account_id":"%s"}]}`, pay, broker))
	f.price("TW", "006208", "2026-11-18", "120")
	return broker
}

// scenarioC 建立情境 C；withRate 為 false 時不寫入任何匯率。
func (f *fixture) scenarioC(withRate bool) scenC {
	f.t.Helper()
	var c scenC
	c.cashTWD = f.acct("台幣活存", "TWD", accounts.TypeCash)
	c.cashUSD = f.acct("美元活存", "USD", accounts.TypeCash)
	c.broker = f.scenarioA()
	c.policy = f.acct("投資型保單", "TWD", accounts.TypeValuedAsset)
	c.loan = f.acct("信貸", "TWD", accounts.TypeLoan)
	c.card = f.acct("信用卡", "TWD", accounts.TypeCreditCard)
	f.snapshot("2026-11-01", c.cashTWD, "52300")
	f.snapshot("2026-11-01", c.cashUSD, "1000")
	f.snapshot("2026-11-01", c.policy, "300000")
	f.snapshot("2026-11-01", c.loan, "200000")
	f.snapshot("2026-11-01", c.card, "15000")
	if withRate {
		f.rate("2026-11-18", "31.5")
	}
	living := f.category(categories.KindBudget, "生活伙食", nil)
	f.salary("2026-11-05", "60000", entry(living, "60000", "allocation"))
	return c
}

func (f *fixture) netWorth(asOf string) reports.NetWorth {
	f.t.Helper()
	nw, err := f.rep.NetWorth(f.ctx, f.uid, asOf)
	testdb.Require(f.t, err == nil, "net worth: %v", err)
	return nw
}

func findLine(t *testing.T, lines []reports.AssetLine, id uuid.UUID) reports.AssetLine {
	t.Helper()
	for _, l := range lines {
		if l.AccountID == id {
			return l
		}
	}
	t.Fatalf("line %s not found in %+v", id, lines)
	return reports.AssetLine{}
}

func deq(t *testing.T, name string, got decimal.Decimal, want string) {
	t.Helper()
	testdb.Require(t, got.Equal(decimal.RequireFromString(want)), "%s = %s, want %s", name, got, want)
}

func deqp(t *testing.T, name string, got *decimal.Decimal, want string) {
	t.Helper()
	testdb.Require(t, got != nil, "%s = nil, want %s", name, want)
	deq(t, name, *got, want)
}

func wantInvalid(t *testing.T, err error, field string) {
	t.Helper()
	ae, ok := err.(*apperr.Error)
	testdb.Require(t, ok && ae.Code == "invalid" && ae.Field == field, "got %v, want invalid %s", err, field)
}

func TestNetWorth_AllAccountTypes(t *testing.T) {
	f := setup(t)
	c := f.scenarioC(true)
	nw := f.netWorth("2026-11-18")
	testdb.Require(t, nw.AsOf == "2026-11-18" && len(nw.Assets) == 4 && len(nw.Liabilities) == 2, "nw %+v", nw)
	deq(t, "TotalAssets", nw.TotalAssets, "407800")
	deq(t, "TotalLiabilities", nw.TotalLiabilities, "215000")
	deq(t, "NetWorth", nw.NetWorth, "192800")
	testdb.Require(t, !nw.Incomplete && len(nw.Missing) == 0, "incomplete %v %v", nw.Incomplete, nw.Missing)
	testdb.Require(t, nw.Fx != nil && nw.Fx.Value.Equal(decimal.RequireFromString("31.5")) && nw.Fx.Date == "2026-11-18", "fx %+v", nw.Fx)

	usd := findLine(t, nw.Assets, c.cashUSD)
	testdb.Require(t, usd.Currency == "USD" && usd.Type == "cash" && usd.Name == "美元活存", "usd %+v", usd)
	deqp(t, "USD Amount", usd.Amount, "1000")
	deqp(t, "USD AmountTWD", usd.AmountTWD, "31500")
	testdb.Require(t, usd.AsOfDate == "2026-11-01", "usd AsOfDate %q", usd.AsOfDate)

	twd := findLine(t, nw.Assets, c.cashTWD)
	deqp(t, "TWD AmountTWD", twd.AmountTWD, "52300")
	testdb.Require(t, twd.AsOfDate == "2026-11-01", "twd AsOfDate %q", twd.AsOfDate)

	br := findLine(t, nw.Assets, c.broker)
	testdb.Require(t, br.Type == "brokerage", "broker %+v", br)
	deqp(t, "broker AmountTWD", br.AmountTWD, "24000")
	testdb.Require(t, br.AsOfDate == "2026-11-18", "broker AsOfDate %q", br.AsOfDate)

	pol := findLine(t, nw.Assets, c.policy)
	deqp(t, "policy AmountTWD", pol.AmountTWD, "300000")
	testdb.Require(t, pol.AsOfDate == "2026-11-01", "policy AsOfDate %q", pol.AsOfDate)

	loan := findLine(t, nw.Liabilities, c.loan)
	deqp(t, "loan AmountTWD", loan.AmountTWD, "200000")
	card := findLine(t, nw.Liabilities, c.card)
	deqp(t, "card AmountTWD", card.AmountTWD, "15000")
	testdb.Require(t, loan.AsOfDate == "2026-11-01" && card.AsOfDate == "2026-11-01", "liab dates %q %q", loan.AsOfDate, card.AsOfDate)
	testdb.Require(t, nw.Excluded.DraftCount == 0, "drafts %d", nw.Excluded.DraftCount)
}

func TestNetWorth_BackfilledSnapshotChangesPast(t *testing.T) {
	f := setup(t)
	bank := f.acct("台幣活存", "TWD", accounts.TypeCash)
	f.snapshot("2026-11-01", bank, "52300")

	before := f.netWorth("2026-10-31")
	deq(t, "NetWorth before", before.NetWorth, "0")
	l := findLine(t, before.Assets, bank)
	testdb.Require(t, l.Amount == nil && l.AmountTWD == nil && l.AsOfDate == "", "never updated line %+v", l)
	testdb.Require(t, !before.Incomplete, "no snapshot is not incomplete")

	// 事後補登 10/15 的快照：過去的淨值隨之改變，不需重算任何儲存的快照。
	f.snapshot("2026-10-15", bank, "48000")
	after := f.netWorth("2026-10-31")
	deq(t, "NetWorth after", after.NetWorth, "48000")
	l = findLine(t, after.Assets, bank)
	testdb.Require(t, l.AsOfDate == "2026-10-15", "AsOfDate %q", l.AsOfDate)
	deq(t, "NetWorth 11-18", f.netWorth("2026-11-18").NetWorth, "52300")
}

// Review Focus #1：從未有價格的標的不以 0 計入，淨值標記 incomplete。
func TestNetWorth_IncompleteWhenPriceMissing(t *testing.T) {
	f := setup(t)
	c := f.scenarioC(true)
	never := f.inst("00679B", "TW", "bond")
	f.confirmLines("general", "2026-05-01", tradeLines(c.broker, never, "10", "30", "0"))
	nw := f.netWorth("2026-11-18")
	testdb.Require(t, nw.Incomplete && slices.Contains(nw.Missing, "00679B"), "nw incomplete %v missing %v", nw.Incomplete, nw.Missing)
	br := findLine(t, nw.Assets, c.broker)
	testdb.Require(t, br.Amount == nil && br.AmountTWD == nil, "broker line %+v", br)
	deq(t, "TotalAssets", nw.TotalAssets, "383800")
	deq(t, "NetWorth", nw.NetWorth, "168800")
}

func TestNetWorth_MissingFxMarksIncomplete(t *testing.T) {
	f := setup(t)
	c := f.scenarioC(false)
	nw := f.netWorth("2026-11-18")
	usd := findLine(t, nw.Assets, c.cashUSD)
	deqp(t, "USD Amount", usd.Amount, "1000")
	testdb.Require(t, usd.AmountTWD == nil && usd.AsOfDate == "2026-11-01", "usd %+v", usd)
	testdb.Require(t, nw.Incomplete && nw.Fx == nil && slices.Equal(nw.Missing, []string{"USDTWD"}), "nw %v %v %v", nw.Incomplete, nw.Fx, nw.Missing)
	deq(t, "TotalAssets", nw.TotalAssets, "376300")
	deq(t, "NetWorth", nw.NetWorth, "161300")
}

func TestNetWorth_DraftsExcludedAndClosedIncluded(t *testing.T) {
	f := setup(t)
	c := f.scenarioC(true)
	closed := "closed"
	_, err := (&accounts.Service{Pool: f.pool}).Update(f.ctx, f.uid, c.policy, nil, nil, &closed)
	testdb.Require(t, err == nil, "close: %v", err)
	f.draftLines("2026-11-10", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"99999"}]}`, c.cashTWD))
	list, err := (&investments.Service{Pool: f.pool}).List(f.ctx, f.uid)
	testdb.Require(t, err == nil && len(list) == 1, "list %v %v", err, list)
	f.draftLines("2026-11-11", tradeLines(c.broker, list[0].ID, "50", "118", "20"))
	f.draftLines("2026-11-30", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"1"}]}`, c.cashTWD)) // as_of 之後：不列入
	nw := f.netWorth("2026-11-18")
	deq(t, "NetWorth", nw.NetWorth, "192800")
	testdb.Require(t, nw.Excluded.DraftCount == 2, "DraftCount = %d", nw.Excluded.DraftCount)
	deqp(t, "closed policy", findLine(t, nw.Assets, c.policy).AmountTWD, "300000")
}

func TestNetWorth_InvalidAsOf(t *testing.T) {
	f := setup(t)
	for _, v := range []string{"", "2026-02-30", "20261118"} {
		_, err := f.rep.NetWorth(f.ctx, f.uid, v)
		wantInvalid(t, err, "as_of")
		_, err = f.rep.Unallocated(f.ctx, f.uid, v)
		wantInvalid(t, err, "as_of")
	}
}

func TestNetWorthSeries_MonthEnds(t *testing.T) {
	f := setup(t)
	f.scenarioC(true)
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-09-15", "2026-11-18", "")
	testdb.Require(t, err == nil, "series: %v", err)
	pts := res.Points
	testdb.Require(t, len(pts) == 3 && pts[0].Date == "2026-09-30" && pts[1].Date == "2026-10-31" && pts[2].Date == "2026-11-18", "points %+v", pts)
	deq(t, "last", pts[2].NetWorth, "192800")
	testdb.Require(t, !pts[2].Incomplete, "last incomplete")
	// 09-30、10-31 時 006208 尚無價格：標記 incomplete，不以 0 計入。
	testdb.Require(t, pts[0].Incomplete && pts[1].Incomplete, "early points %+v", pts)
	deq(t, "09-30", pts[0].NetWorth, "0")

	res, err = f.rep.NetWorthSeries(f.ctx, f.uid, "2026-11-02", "2026-11-18", "")
	pts = res.Points
	testdb.Require(t, err == nil && len(pts) == 1 && pts[0].Date == "2026-11-18", "same month %v %+v", err, pts)
	res, err = f.rep.NetWorthSeries(f.ctx, f.uid, "2025-12-31", "2026-02-01", "")
	pts = res.Points
	testdb.Require(t, err == nil && len(pts) == 3 && pts[0].Date == "2025-12-31" && pts[1].Date == "2026-01-31" && pts[2].Date == "2026-02-01", "year boundary %v %+v", err, pts)

	_, err = f.rep.NetWorthSeries(f.ctx, f.uid, "bad", "2026-11-18", "")
	wantInvalid(t, err, "from")
	_, err = f.rep.NetWorthSeries(f.ctx, f.uid, "2026-09-15", "", "")
	wantInvalid(t, err, "to")
	_, err = f.rep.NetWorthSeries(f.ctx, f.uid, "2026-11-19", "2026-11-18", "")
	wantInvalid(t, err, "from")
}

func TestUnallocated(t *testing.T) {
	f := setup(t)
	c := f.scenarioC(true)
	u, err := f.rep.Unallocated(f.ctx, f.uid, "2026-11-18")
	testdb.Require(t, err == nil, "unallocated: %v", err)
	testdb.Require(t, u.AsOf == "2026-11-18" && !u.Incomplete, "u %+v", u)
	deq(t, "CashTWD", u.CashTWD, "83800")
	deq(t, "CreditCardTWD", u.CreditCardTWD, "15000")
	deq(t, "BudgetTotal", u.BudgetTotal, "60000")
	deq(t, "Amount", u.Amount, "8800")
	testdb.Require(t, len(u.Accounts) == 3, "accounts %+v", u.Accounts)
	card := findLine(t, u.Accounts, c.card)
	testdb.Require(t, card.AsOfDate == "2026-11-01" && card.Type == "credit_card", "card %+v", card)
	findLine(t, u.Accounts, c.cashTWD)
	findLine(t, u.Accounts, c.cashUSD)
}

func TestUnallocated_MissingFxIncomplete(t *testing.T) {
	f := setup(t)
	f.scenarioC(false)
	u, err := f.rep.Unallocated(f.ctx, f.uid, "2026-11-18")
	testdb.Require(t, err == nil, "unallocated: %v", err)
	testdb.Require(t, u.Incomplete, "u %+v", u)
	deq(t, "CashTWD", u.CashTWD, "52300")
	deq(t, "Amount", u.Amount, "-22700")
}

func TestNetWorth_Handlers(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, auth.DevVerifier{})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer dev:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, p := range []string{
		"/v1/reports/net-worth", "/v1/reports/net-worth?as_of=2026-02-30",
		"/v1/reports/net-worth/series?from=2026-11-19&to=2026-11-18", "/v1/reports/net-worth/series?to=2026-11-18&interval=day",
		"/v1/reports/unallocated?as_of=x",
	} {
		rec := get(p)
		testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"invalid"`), "%s = %d %s", p, rec.Code, rec.Body)
	}
	rec := get("/v1/reports/net-worth?as_of=2026-11-18")
	testdb.Require(t, rec.Code == http.StatusOK, "net-worth = %d %s", rec.Code, rec.Body)
	var body map[string]json.RawMessage
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &body) == nil, "decode %s", rec.Body)
	for _, k := range []string{"as_of", "assets", "liabilities", "net_worth", "incomplete", "missing", "excluded"} {
		_, ok := body[k]
		testdb.Require(t, ok, "missing key %s in %s", k, rec.Body)
	}
	testdb.Require(t, string(body["assets"]) == "[]" && string(body["missing"]) == "[]", "empty arrays %s", rec.Body)

	rec = get("/v1/reports/net-worth/series?from=2026-09-15&to=2026-11-18")
	testdb.Require(t, rec.Code == http.StatusOK, "series = %d %s", rec.Code, rec.Body)
	var series struct {
		Points   []map[string]any `json:"points"`
		Excluded *struct {
			DraftCount *int `json:"draft_count"`
		} `json:"excluded"`
	}
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &series) == nil && len(series.Points) == 3 && series.Points[2]["date"] == "2026-11-18" &&
		series.Excluded != nil && series.Excluded.DraftCount != nil, "series %s", rec.Body)
	rec = get("/v1/reports/net-worth/series?from=1976-01-01&to=2026-01-01")
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"invalid"`), "series too long = %d %s", rec.Code, rec.Body)

	rec = get("/v1/reports/unallocated?as_of=2026-11-18")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"budget_total"`) &&
		strings.Contains(rec.Body.String(), `"excluded":{"draft_count":0}`), "unallocated = %d %s", rec.Code, rec.Body)
}

func (f *fixture) netWorthChange(from, to string) reports.NetWorthChange {
	f.t.Helper()
	c, err := f.rep.NetWorthChange(f.ctx, f.uid, from, to)
	testdb.Require(f.t, err == nil, "net worth change: %v", err)
	return c
}

func TestNetWorthChange_SplitsInvestment(t *testing.T) {
	f := setup(t)
	f.scenarioC(true)
	f.price("TW", "006208", "2026-10-31", "115")
	c := f.netWorthChange("2026-10-31", "2026-11-18")
	testdb.Require(t, c.From == "2026-10-31" && c.To == "2026-11-18" && !c.Incomplete, "change %+v", c)
	deq(t, "InvestmentChange", c.InvestmentChange, "1000") // 200 股 × 5
	deq(t, "Start", c.Start, f.netWorth("2026-10-31").NetWorth.String())
	deq(t, "End", c.End, "192800")
	deq(t, "Change", c.Change, c.End.Sub(c.Start).String())
	deq(t, "Other", c.Other, c.Change.Sub(decimal.RequireFromString("1000")).String())
}

func TestNetWorthChange_FlowsAreNotGains(t *testing.T) {
	f := setup(t)
	c := f.scenarioC(true)
	f.price("TW", "006208", "2026-10-31", "115")
	list, err := (&investments.Service{Pool: f.pool}).List(f.ctx, f.uid)
	testdb.Require(t, err == nil && len(list) == 1, "list %v %v", err, list)
	f.confirmLines("general", "2026-11-05", tradeLines(c.broker, list[0].ID, "100", "118", "20")) // 流入 100 × 118 + 手續費 20 = 11,820
	ch := f.netWorthChange("2026-10-31", "2026-11-18")
	testdb.Require(t, !ch.Incomplete, "change %+v", ch)
	// 期末 300 股 × 120 = 36,000、期初 23,000：新投入的本金不算收益。
	deq(t, "InvestmentChange", ch.InvestmentChange, "1180")
	deq(t, "Change", ch.Change, ch.End.Sub(ch.Start).String())
	deq(t, "Other", ch.Other, ch.Change.Sub(ch.InvestmentChange).String())
}

func TestNetWorthChange_IncompleteWhenPriceMissing(t *testing.T) {
	f := setup(t)
	f.scenarioC(true)
	// 10-31 時 006208 尚無價格：期初總值為 nil，不以 0 計入。
	ch := f.netWorthChange("2026-10-31", "2026-11-18")
	testdb.Require(t, ch.Incomplete, "change %+v", ch)
	deq(t, "InvestmentChange", ch.InvestmentChange, "0")
}

func TestNetWorthChange_InvalidDates(t *testing.T) {
	f := setup(t)
	_, err := f.rep.NetWorthChange(f.ctx, f.uid, "bad", "2026-11-18")
	wantInvalid(t, err, "from")
	_, err = f.rep.NetWorthChange(f.ctx, f.uid, "2026-10-31", "2026-02-30")
	wantInvalid(t, err, "to")
	_, err = f.rep.NetWorthChange(f.ctx, f.uid, "2026-11-19", "2026-11-18")
	wantInvalid(t, err, "from")
}

func TestNetWorthChange_Handler(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, auth.DevVerifier{})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer dev:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := get("/v1/reports/net-worth-change?from=2026-11-19&to=2026-11-18")
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"invalid"`), "invalid = %d %s", rec.Code, rec.Body)
	rec = get("/v1/reports/net-worth-change?from=2026-10-31&to=2026-11-18")
	testdb.Require(t, rec.Code == http.StatusOK, "change = %d %s", rec.Code, rec.Body)
	var body map[string]json.RawMessage
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &body) == nil, "decode %s", rec.Body)
	for _, k := range []string{"from", "to", "start", "end", "change", "investment_change", "other", "incomplete", "excluded"} {
		_, ok := body[k]
		testdb.Require(t, ok, "missing key %s in %s", k, rec.Body)
	}
}

func TestNetWorthChange_FromBoundaryAndDividend(t *testing.T) {
	f := setup(t)
	f.scenarioC(true)
	f.price("TW", "006208", "2026-04-10", "110")
	// 04-10 的買進落在 from 當天：不算期間流入；07-20 配息 600 為流出。
	// 期初 200 × 110 = 22,000、期末 24,000、淨流入 −600 → 2,600。
	ch := f.netWorthChange("2026-04-10", "2026-11-18")
	deq(t, "InvestmentChange", ch.InvestmentChange, "2600")
}

func TestNetWorthSeries_RangeLimit(t *testing.T) {
	f := setup(t)
	// 1976-01 到 2026-01：600 個月底加上 to 當天共 601 點，超過上限。
	_, err := f.rep.NetWorthSeries(f.ctx, f.uid, "1976-01-01", "2026-01-01", "")
	wantInvalid(t, err, "from")
	// 剛好 600 點仍可計算。
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "1976-02-01", "2026-01-01", "")
	testdb.Require(t, err == nil && len(res.Points) == 600, "600 points %v %d", err, len(res.Points))
}

// 報表回應附上被排除的草稿筆數：未分配的錢、淨值變化與淨值趨勢。
func TestNetWorthReports_ExcludedDrafts(t *testing.T) {
	f := setup(t)
	c := f.scenarioC(true)
	f.price("TW", "006208", "2026-10-31", "115")
	f.draftLines("2026-11-10", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"99999"}]}`, c.cashTWD))
	f.draft("2026-11-12", f.food, "500")
	f.draftLines("2026-11-30", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"1"}]}`, c.cashTWD)) // to 之後：不列入

	u, err := f.rep.Unallocated(f.ctx, f.uid, "2026-11-18")
	testdb.Require(t, err == nil, "unallocated: %v", err)
	// 淨值草稿 1（餘額快照）+ 預算草稿 1（支出）。
	testdb.Require(t, u.Excluded.DraftCount == 2, "unallocated excluded %+v", u.Excluded)

	ch := f.netWorthChange("2026-10-31", "2026-11-18")
	testdb.Require(t, ch.Excluded.DraftCount == 1, "change excluded %+v", ch.Excluded)

	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-10-01", "2026-11-18", "")
	testdb.Require(t, err == nil && len(res.Points) == 2, "series %v %+v", err, res)
	testdb.Require(t, res.Excluded.DraftCount == 1, "series excluded %+v", res.Excluded)
}

func (f *fixture) usdAccountBasket() uuid.UUID {
	f.t.Helper()
	mode := accounts.BasketAccount
	a, err := (&accounts.Service{Pool: f.pool}).Create(f.ctx, f.uid, accounts.Account{Name: "Firstrade", Type: accounts.TypeBrokerage, Currency: "USD", BasketMode: &mode})
	testdb.Require(f.t, err == nil, "create account: %v", err)
	return a.ID
}

// USD 籃子期初與期末匯率不同：匯率造成的台幣變動屬於投資市值變動，不落在其餘變化。
func TestNetWorthChange_USDBasketFxEffect(t *testing.T) {
	f := setup(t)
	bank := f.acct("台幣活存", "TWD", accounts.TypeCash)
	ft := f.usdAccountBasket()
	f.confirmLines("general", "2026-10-01", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"160000","amount_to":"5000","fx_rate":"32"}]}`, bank, ft))
	f.snapshot("2026-10-31", bank, "100000")
	f.snapshot("2026-10-31", ft, "5000")
	f.rate("2026-10-31", "32")
	f.confirmLines("general", "2026-11-05", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"31500","amount_to":"1000","fx_rate":"31.5"}]}`, bank, ft))
	f.snapshot("2026-11-18", bank, "68500")
	f.snapshot("2026-11-18", ft, "6200")
	f.rate("2026-11-18", "31.5")

	ch := f.netWorthChange("2026-10-31", "2026-11-18")
	testdb.Require(t, !ch.Incomplete, "change %+v", ch)
	deq(t, "Start", ch.Start, "260000") // 100,000 + 5,000 × 32
	deq(t, "End", ch.End, "263800")     // 68,500 + 6,200 × 31.5
	// 6,200 × 31.5 − 5,000 × 32 − 1,000 × 31.5 = 3,800（含 5,000 × (31.5 − 32) = −2,500 的匯率影響）。
	deq(t, "InvestmentChange", ch.InvestmentChange, "3800")
	deq(t, "Other", ch.Other, "0")
}

// USD 籃子期初有價值但期初無匯率：不計入投資市值變動，標記 incomplete。
func TestNetWorthChange_USDBasketMissingStartFx(t *testing.T) {
	f := setup(t)
	ft := f.usdAccountBasket()
	f.snapshot("2026-10-31", ft, "5000")
	f.snapshot("2026-11-18", ft, "6200")
	f.rate("2026-11-18", "31.5")
	ch := f.netWorthChange("2026-10-31", "2026-11-18")
	testdb.Require(t, ch.Incomplete, "change %+v", ch)
	deq(t, "InvestmentChange", ch.InvestmentChange, "0")
}

func TestNetWorth_UsesManualFx(t *testing.T) {
	f := setup(t)
	c := f.scenarioC(false)
	_, err := (&prices.Service{Pool: f.pool}).Create(f.ctx, f.uid, prices.CreateInput{Kind: "fx", Symbol: "USDTWD", Date: "2026-11-18", Value: "32"})
	testdb.Require(t, err == nil, "manual fx: %v", err)
	nw := f.netWorth("2026-11-18")
	testdb.Require(t, nw.Fx != nil && nw.Fx.Source == "manual", "fx %+v", nw.Fx)
	usd := findLine(t, nw.Assets, c.cashUSD)
	deqp(t, "USD AmountTWD", usd.AmountTWD, "32000")
	testdb.Require(t, !nw.Incomplete, "incomplete %v", nw.Missing)
}

func TestNetWorth_UsesManualPrice(t *testing.T) {
	f := setup(t)
	f.scenarioC(true)
	base := f.netWorth("2026-11-18").NetWorth
	tw := "TW"
	_, err := (&prices.Service{Pool: f.pool}).Create(f.ctx, f.uid, prices.CreateInput{Kind: "price", Market: &tw, Symbol: "006208", Date: "2026-11-18", Value: "130"})
	testdb.Require(f.t, err == nil, "manual price: %v", err)
	nw := f.netWorth("2026-11-18")
	deq(t, "NetWorth", nw.NetWorth, base.Add(decimal.NewFromInt(2000)).String())
}

func TestSeries_DayInterval(t *testing.T) {
	f := setup(t)
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-11-09", "2026-11-18", "day")
	testdb.Require(t, err == nil && len(res.Points) == 10, "10 days %v %d", err, len(res.Points))
	testdb.Require(t, res.Points[0].Date == "2026-11-09" && res.Points[9].Date == "2026-11-18", "ends %+v", res.Points)
	res, err = f.rep.NetWorthSeries(f.ctx, f.uid, "2026-11-18", "2026-11-18", "day")
	testdb.Require(t, err == nil && len(res.Points) == 1, "single day %v %+v", err, res.Points)
}

func TestSeries_WeekInterval(t *testing.T) {
	f := setup(t)
	// 2026-11-18 為週三；11-01、11-08、11-15 為週日。
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-10-28", "2026-11-18", "week")
	testdb.Require(t, err == nil, "week: %v", err)
	var got []string
	for _, p := range res.Points {
		got = append(got, p.Date)
	}
	want := []string{"2026-11-01", "2026-11-08", "2026-11-15", "2026-11-18"}
	testdb.Require(t, slices.Equal(got, want), "week points %v", got)
	// to 本身是週日時不重複。
	res, err = f.rep.NetWorthSeries(f.ctx, f.uid, "2026-11-02", "2026-11-15", "week")
	testdb.Require(t, err == nil && len(res.Points) == 2 && res.Points[0].Date == "2026-11-08" && res.Points[1].Date == "2026-11-15", "sunday to %v %+v", err, res.Points)
}

func TestSeries_DayLimit(t *testing.T) {
	f := setup(t)
	// 2026-01-01 到 2027-02-05 共 401 天。
	_, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-01-01", "2027-02-05", "day")
	wantInvalid(t, err, "from")
	res, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-01-02", "2027-02-05", "day")
	testdb.Require(t, err == nil && len(res.Points) == 400, "400 days %v %d", err, len(res.Points))
}

func TestSeries_WeekLimit(t *testing.T) {
	f := setup(t)
	_, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2010-01-01", "2026-01-01", "week")
	wantInvalid(t, err, "from")
}

func TestSeries_BadInterval(t *testing.T) {
	f := setup(t)
	_, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-10-01", "2026-11-18", "year")
	wantInvalid(t, err, "interval")
}

func TestSeries_DefaultMonthUnchanged(t *testing.T) {
	f := setup(t)
	a, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-09-15", "2026-11-18", "")
	testdb.Require(t, err == nil, "default: %v", err)
	b, err := f.rep.NetWorthSeries(f.ctx, f.uid, "2026-09-15", "2026-11-18", "month")
	testdb.Require(t, err == nil && len(a.Points) == 3 && len(b.Points) == 3, "month %v", err)
	for i := range a.Points {
		testdb.Require(t, a.Points[i].Date == b.Points[i].Date, "point %d", i)
	}
	testdb.Require(t, a.Points[0].Date == "2026-09-30" && a.Points[2].Date == "2026-11-18", "dates %+v", a.Points)
}
