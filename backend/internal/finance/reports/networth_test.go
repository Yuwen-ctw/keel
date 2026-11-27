package reports_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/auth/authtest"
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
	instSymbols.Store(i.ID, i.Symbol)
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
	return fmt.Sprintf(`{"trades":[{"account_id":"%s","symbol":"%s","quantity":"%s","price":"%s","fee":"%s","tax":"0"}]}`, acct, symbolOf(inst), qty, price, fee)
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
	var nw reports.NetWorth
	f.inTx(func(tx pgx.Tx) error {
		var err error
		nw, err = f.rep.ComputeNetWorth(f.ctx, tx, asOf)
		return err
	})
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
		_, err := f.rep.Unallocated(f.ctx, f.uid, v)
		wantInvalid(t, err, "as_of")
	}
}

func findCur(t *testing.T, u reports.Unallocated, cur string) reports.UnallocatedCurrency {
	t.Helper()
	for _, c := range u.ByCurrency {
		if c.Currency == cur {
			return c
		}
	}
	t.Fatalf("currency %s not found in %+v", cur, u.ByCurrency)
	return reports.UnallocatedCurrency{}
}

// scenarioD：TWD 現金 100000、信用卡 5000、預算 60000；USD 現金 2000、預算 1500。
func (f *fixture) scenarioD() {
	f.t.Helper()
	f.snapshot("2026-11-01", f.acct("台幣活存", "TWD", accounts.TypeCash), "100000")
	f.snapshot("2026-11-01", f.acct("信用卡", "TWD", accounts.TypeCreditCard), "5000")
	f.snapshot("2026-11-01", f.acct("美元活存", "USD", accounts.TypeCash), "2000")
	living := f.category(categories.KindBudget, "生活伙食", nil)
	f.salary("2026-11-05", "60000", entry(living, "60000", "allocation"))
	usd := f.usdBudget("美金預算")
	f.confirmLines("general", "2026-11-05", fmt.Sprintf(`{"budget_entries":[%s]}`, entry(usd, "1500", "allocation")))
}

func TestUnallocated_ByCurrency(t *testing.T) {
	f := setup(t)
	f.scenarioD()
	f.rate("2026-11-18", "32")
	u, err := f.rep.Unallocated(f.ctx, f.uid, "2026-11-18")
	testdb.Require(t, err == nil, "unallocated: %v", err)
	testdb.Require(t, len(u.ByCurrency) == 2 && u.ByCurrency[0].Currency == "TWD" && u.ByCurrency[1].Currency == "USD" && !u.Incomplete, "u %+v", u)
	twd, usd := findCur(t, u, "TWD"), findCur(t, u, "USD")
	deq(t, "TWD cash", twd.Cash, "100000")
	deq(t, "TWD card", twd.CreditCard, "5000")
	deq(t, "TWD budget", twd.BudgetTotal, "60000")
	deq(t, "TWD amount", twd.Amount, "35000")
	deq(t, "USD cash", usd.Cash, "2000")
	deq(t, "USD budget", usd.BudgetTotal, "1500")
	deq(t, "USD amount", usd.Amount, "500")
	deq(t, "TotalTWD", u.TotalTWD, "51000")
	testdb.Require(t, u.Fx != nil && u.Fx.Value.Equal(decimal.NewFromInt(32)), "fx %+v", u.Fx)
	testdb.Require(t, len(u.Accounts) == 3, "accounts %+v", u.Accounts)
}

func TestUnallocated_OnlyTWD(t *testing.T) {
	f := setup(t)
	f.snapshot("2026-11-01", f.acct("台幣活存", "TWD", accounts.TypeCash), "1000")
	u, err := f.rep.Unallocated(f.ctx, f.uid, "2026-11-18")
	testdb.Require(t, err == nil, "unallocated: %v", err)
	testdb.Require(t, len(u.ByCurrency) == 1 && u.ByCurrency[0].Currency == "TWD" && u.Fx == nil && !u.Incomplete, "u %+v", u)
	deq(t, "TotalTWD", u.TotalTWD, "1000")
}

func TestUnallocated_MissingRate(t *testing.T) {
	f := setup(t)
	f.scenarioD()
	u, err := f.rep.Unallocated(f.ctx, f.uid, "2026-11-18")
	testdb.Require(t, err == nil, "unallocated: %v", err)
	testdb.Require(t, u.Incomplete && u.Fx == nil, "u %+v", u)
	testdb.Require(t, u.MissingFx, "missing_fx should be true")
	deq(t, "USD amount", findCur(t, u, "USD").Amount, "500")
	deq(t, "TotalTWD", u.TotalTWD, "35000")
}

func TestUnallocated_UsesManualRate(t *testing.T) {
	f := setup(t)
	f.scenarioD()
	f.rate("2026-11-18", "32")
	_, err := f.manualPrices().Set(f.ctx, f.uid, prices.SetInput{Kind: "fx", Symbol: "USDTWD", Value: "33"})
	testdb.Require(t, err == nil, "manual fx: %v", err)
	u, err := f.rep.Unallocated(f.ctx, f.uid, "2026-11-18")
	testdb.Require(t, err == nil, "unallocated: %v", err)
	deq(t, "TotalTWD", u.TotalTWD, "51500")
	testdb.Require(t, u.Fx != nil && u.Fx.Source == "manual", "fx %+v", u.Fx)
}

func TestUnallocated_Handler(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := get("/v1/reports/unallocated?as_of=x")
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"invalid"`), "bad = %d %s", rec.Code, rec.Body)
	rec = get("/v1/reports/unallocated?as_of=2026-11-18")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"by_currency"`) &&
		strings.Contains(rec.Body.String(), `"excluded":{"draft_count":0}`), "unallocated = %d %s", rec.Code, rec.Body)
}

// 未分配的錢附上被排除的草稿筆數。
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

}

func (f *fixture) usdAccountBasket() uuid.UUID {
	f.t.Helper()
	mode := accounts.BasketAccount
	a, err := (&accounts.Service{Pool: f.pool}).Create(f.ctx, f.uid, accounts.Account{Name: "Firstrade", Type: accounts.TypeBrokerage, Currency: "USD", BasketMode: &mode})
	testdb.Require(f.t, err == nil, "create account: %v", err)
	return a.ID
}

// manualPrices 的「今天」固定為 2026-11-18。
func (f *fixture) manualPrices() *prices.Service {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.FixedZone("Asia/Taipei", 8*3600))
	return &prices.Service{Pool: f.pool, Now: func() time.Time { return now }}
}

func TestNetWorth_UsesManualFx(t *testing.T) {
	f := setup(t)
	c := f.scenarioC(false)
	_, err := f.manualPrices().Set(f.ctx, f.uid, prices.SetInput{Kind: "fx", Symbol: "USDTWD", Value: "32"})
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
	_, err := f.manualPrices().Set(f.ctx, f.uid, prices.SetInput{Kind: "price", Market: &tw, Symbol: "006208", Value: "130"})
	testdb.Require(f.t, err == nil, "manual price: %v", err)
	nw := f.netWorth("2026-11-18")
	deq(t, "NetWorth", nw.NetWorth, base.Add(decimal.NewFromInt(2000)).String())
}

// instSymbols 記錄測試建立的標的代號；交易草稿以代號指定標的。
var instSymbols sync.Map

func symbolOf(id uuid.UUID) string {
	s, _ := instSymbols.Load(id)
	return s.(string)
}

// 外幣帳戶沒有餘額快照時，該幣別仍列出（金額以有快照的帳戶計算）並標記 incomplete。
func TestUnallocated_ForeignAccountWithoutSnapshot(t *testing.T) {
	f := setup(t)
	f.snapshot("2026-11-01", f.acct("台幣活存", "TWD", accounts.TypeCash), "1000")
	f.acct("美元活存", "USD", accounts.TypeCash)
	f.rate("2026-11-18", "32")
	u, err := f.rep.Unallocated(f.ctx, f.uid, "2026-11-18")
	testdb.Require(t, err == nil, "unallocated: %v", err)
	testdb.Require(t, len(u.ByCurrency) == 2 && u.Incomplete, "u %+v", u)
	testdb.Require(t, !u.MissingFx, "missing_fx should be false")
	deq(t, "USD amount", findCur(t, u, "USD").Amount, "0")
	deq(t, "TotalTWD", u.TotalTWD, "1000")
}

func TestUnallocated_TWDAccountWithoutSnapshot(t *testing.T) {
	f := setup(t)
	f.acct("台幣活存", "TWD", accounts.TypeCash)
	u, err := f.rep.Unallocated(f.ctx, f.uid, "2026-11-18")
	testdb.Require(t, err == nil, "unallocated: %v", err)
	testdb.Require(t, len(u.ByCurrency) == 1 && u.ByCurrency[0].Currency == "TWD" && u.Incomplete, "u %+v", u)
	testdb.Require(t, !u.MissingFx, "missing_fx should be false")
}

// 已關閉、截止日前沒有餘額的帳戶不影響未分配：不列出幣別、不標記 incomplete、不列在帳戶中。
func TestUnallocated_ClosedAccountWithoutSnapshotIgnored(t *testing.T) {
	f := setup(t)
	f.snapshot("2026-11-01", f.acct("台幣活存", "TWD", accounts.TypeCash), "1000")
	usd := f.acct("建錯的美元帳戶", "USD", accounts.TypeCash)
	closed := "closed"
	_, err := (&accounts.Service{Pool: f.pool}).Update(f.ctx, f.uid, usd, nil, nil, &closed)
	testdb.Require(t, err == nil, "close: %v", err)
	u, err := f.rep.Unallocated(f.ctx, f.uid, "2026-11-18")
	testdb.Require(t, err == nil, "unallocated: %v", err)
	testdb.Require(t, len(u.ByCurrency) == 1 && !u.Incomplete && len(u.Accounts) == 1, "u %+v", u)
}
