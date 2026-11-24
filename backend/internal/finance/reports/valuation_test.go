package reports_test

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/finance/reports"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

// inTx 在使用者的 RLS 交易內執行 fn。
func (f *fixture) inTx(fn func(tx pgx.Tx) error) {
	f.t.Helper()
	testdb.Require(f.t, db.WithUserTx(f.ctx, f.pool, f.uid, fn) == nil, "tx failed")
}

func (f *fixture) valuationStart() string {
	f.t.Helper()
	var got string
	f.inTx(func(tx pgx.Tx) error {
		var err error
		got, err = f.rep.ValuationStart(f.ctx, tx)
		return err
	})
	return got
}

func TestValuationStart_EmptyWhenNoBalances(t *testing.T) {
	f := setup(t)
	testdb.Require(t, f.valuationStart() == "", "start = %q", f.valuationStart())
}

func TestValuationStart_IgnoresDraftsAndVoided(t *testing.T) {
	f := setup(t)
	cash := f.acct("活存", "TWD", accounts.TypeCash)
	f.draftLines("2026-01-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"1"}]}`, cash))
	voided := f.confirmLines("general", "2026-02-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"2"}]}`, cash))
	f.inTx(func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE finance.balance_snapshots SET voided_at = now() WHERE event_id = $1`, voided.ID)
		return err
	})
	f.snapshot("2026-03-05", cash, "3")
	got := f.valuationStart()
	testdb.Require(t, got == "2026-03-05", "start = %q", got)
}

func TestComputeNetWorth_SourceLive(t *testing.T) {
	f := setup(t)
	cash := f.acct("活存", "TWD", accounts.TypeCash)
	f.snapshot("2026-11-01", cash, "500")
	var nw reports.NetWorth
	f.inTx(func(tx pgx.Tx) error {
		var err error
		nw, err = f.rep.ComputeNetWorth(f.ctx, tx, "2026-11-18")
		return err
	})
	testdb.Require(t, reports.SourceLive == "live" && nw.Source == reports.SourceLive, "source = %q", nw.Source)
	deq(t, "NetWorth", nw.NetWorth, "500")
}

// investmentChange 以兩端即時計算的匯率呼叫 InvestmentChange。
func (f *fixture) investmentChange(from, to string) (decimal.Decimal, bool) {
	f.t.Helper()
	var got decimal.Decimal
	var inc bool
	f.inTx(func(tx pgx.Tx) error {
		start, err := f.rep.ComputeNetWorth(f.ctx, tx, from)
		if err != nil {
			return err
		}
		end, err := f.rep.ComputeNetWorth(f.ctx, tx, to)
		if err != nil {
			return err
		}
		got, inc, err = f.rep.InvestmentChange(f.ctx, tx, from, to, start.Fx, end.Fx)
		return err
	})
	return got, inc
}

func TestInvestmentChange_SplitsBasketMovement(t *testing.T) {
	f := setup(t)
	f.scenarioC(true)
	f.price("TW", "006208", "2026-10-31", "115")
	got, inc := f.investmentChange("2026-10-31", "2026-11-18")
	testdb.Require(t, !inc, "incomplete")
	deq(t, "InvestmentChange", got, "1000") // 200 股 × 5
}

func TestInvestmentChange_IncompleteWhenPriceMissing(t *testing.T) {
	f := setup(t)
	f.scenarioC(true)
	got, inc := f.investmentChange("2026-10-31", "2026-11-18")
	testdb.Require(t, inc, "want incomplete")
	deq(t, "InvestmentChange", got, "0")
}

func TestInvestmentChange_USDBasketFxEffect(t *testing.T) {
	f := setup(t)
	bank := f.acct("台幣活存", "TWD", accounts.TypeCash)
	ft := f.usdAccountBasket()
	f.confirmLines("general", "2026-10-01", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"160000","amount_to":"5000","fx_rate":"32"}]}`, bank, ft))
	f.snapshot("2026-10-31", ft, "5000")
	f.rate("2026-10-31", "32")
	f.confirmLines("general", "2026-11-05", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"31500","amount_to":"1000","fx_rate":"31.5"}]}`, bank, ft))
	f.snapshot("2026-11-18", ft, "6200")
	f.rate("2026-11-18", "31.5")
	got, inc := f.investmentChange("2026-10-31", "2026-11-18")
	testdb.Require(t, !inc, "incomplete")
	deq(t, "InvestmentChange", got, "3800")
}
