package reports_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"keel/internal/finance/accounts"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
	"keel/internal/platform/testdb"
)

func todayTaipei() string { return clock.TodayTaipei(time.Now()) }

// deduct 確認一筆「支出 + 扣款」事件；扣款快照的生效日是確認當天。
func (f *fixture) deduct(eventOn, merchant, amount string, acct uuid.UUID) {
	f.t.Helper()
	f.confirmLines("general", eventOn, fmt.Sprintf(
		`{"expenses":[{"amount":"%s","merchant":"%s","category_id":"%s"}],"balances":[{"account_id":"%s","delta":"-%s"}]}`,
		amount, merchant, f.food, acct, amount))
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	ae, ok := err.(*apperr.Error)
	testdb.Require(t, ok && ae.Code == code, "want %s, got %v", code, err)
}

func TestAccountSnapshots_OrderAndChange(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	f.snapshot("2026-11-01", bank, "1000")
	f.snapshot("2026-11-20", bank, "1500")
	f.deduct("2026-11-25", "全聯", "200", bank)

	got, err := f.rep.AccountSnapshots(f.ctx, f.uid, bank, 0, "")
	testdb.Require(t, err == nil, "snapshots: %v", err)
	testdb.Require(t, len(got.Snapshots) == 3 && got.Next == nil, "got %+v", got)
	s := got.Snapshots
	testdb.Require(t, s[0].Amount.String() == "1300" && s[0].Change != nil && s[0].Change.String() == "-200" &&
		s[0].Delta != nil && s[0].Delta.String() == "-200" && s[0].Date == todayTaipei(), "s0 %+v", s[0])
	testdb.Require(t, s[1].Amount.String() == "1500" && s[1].Change != nil && s[1].Change.String() == "500" && s[1].Delta == nil, "s1 %+v", s[1])
	testdb.Require(t, s[2].Amount.String() == "1000" && s[2].Change == nil, "s2 %+v", s[2])
	testdb.Require(t, got.Account.Balance != nil && got.Account.Balance.String() == "1300" &&
		got.Account.AsOf != nil && *got.Account.AsOf == todayTaipei() && got.Account.Name == "銀行" && got.Account.Currency == "TWD", "account %+v", got.Account)
}

func TestAccountSnapshots_NoSnapshotsHasNilBalance(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	got, err := f.rep.AccountSnapshots(f.ctx, f.uid, bank, 0, "")
	testdb.Require(t, err == nil && len(got.Snapshots) == 0 && got.Account.Balance == nil && got.Account.AsOf == nil && got.Next == nil, "got %+v err %v", got, err)
}

func TestAccountSnapshots_BackfilledSnapshotInsertedByDate(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	f.snapshot("2026-11-01", bank, "1000")
	f.snapshot("2026-11-20", bank, "1500")
	f.snapshot("2026-11-10", bank, "1200") // 補登：較晚確認但日期居中

	got, err := f.rep.AccountSnapshots(f.ctx, f.uid, bank, 0, "")
	testdb.Require(t, err == nil && len(got.Snapshots) == 3, "got %+v err %v", got, err)
	s := got.Snapshots
	testdb.Require(t, s[0].Date == "2026-11-20" && s[0].Change != nil && s[0].Change.String() == "300", "s0 %+v", s[0])
	testdb.Require(t, s[1].Date == "2026-11-10" && s[1].Change != nil && s[1].Change.String() == "200", "s1 %+v", s[1])
	testdb.Require(t, s[2].Date == "2026-11-01" && s[2].Change == nil, "s2 %+v", s[2])
	testdb.Require(t, got.Account.Balance.String() == "1500" && *got.Account.AsOf == "2026-11-20", "account %+v", got.Account)
}

func TestAccountSnapshots_ExpenseSummary(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	f.snapshot("2026-11-01", bank, "1000")
	f.deduct("2026-11-20", "全聯", "200", bank)

	got, err := f.rep.AccountSnapshots(f.ctx, f.uid, bank, 0, "")
	testdb.Require(t, err == nil && len(got.Snapshots) == 2, "got %+v err %v", got, err)
	e := got.Snapshots[0].Expense
	testdb.Require(t, e != nil && e.Merchant == "全聯" && e.Item == "" && e.OccurredOn == "2026-11-20", "expense %+v", e)
	testdb.Require(t, got.Snapshots[1].Expense == nil, "general snapshot has expense %+v", got.Snapshots[1].Expense)
}

func TestAccountSnapshots_ExcludesDraftAndVoided(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	f.snapshot("2026-11-01", bank, "1000")
	f.draftLines("2026-11-05", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"9999"}]}`, bank))
	su := testdb.Superuser(t, f.pool)
	f.snapshot("2026-11-10", bank, "7777")
	_, err := su.Exec(f.ctx, `UPDATE finance.balance_snapshots SET voided_at = now() WHERE amount = 7777`)
	testdb.Require(t, err == nil, "void: %v", err)

	got, err := f.rep.AccountSnapshots(f.ctx, f.uid, bank, 0, "")
	testdb.Require(t, err == nil && len(got.Snapshots) == 1 && got.Snapshots[0].Amount.String() == "1000", "got %+v err %v", got, err)
	testdb.Require(t, got.Account.Balance.String() == "1000", "balance %s", got.Account.Balance)
}

func TestAccountSnapshots_Paging(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	for i, a := range []string{"100", "130", "170", "220", "280"} {
		f.snapshot(fmt.Sprintf("2026-11-0%d", i+1), bank, a)
	}
	p1, err := f.rep.AccountSnapshots(f.ctx, f.uid, bank, 2, "")
	testdb.Require(t, err == nil && len(p1.Snapshots) == 2 && p1.Next != nil, "p1 %+v err %v", p1, err)
	testdb.Require(t, *p1.Next == p1.Snapshots[1].ID.String(), "next %s", *p1.Next)
	p2, err := f.rep.AccountSnapshots(f.ctx, f.uid, bank, 2, *p1.Next)
	testdb.Require(t, err == nil && len(p2.Snapshots) == 2 && p2.Next != nil, "p2 %+v err %v", p2, err)
	testdb.Require(t, p2.Snapshots[0].Amount.String() == "170" && p2.Snapshots[0].Change.String() == "40", "p2[0] %+v", p2.Snapshots[0])
	p3, err := f.rep.AccountSnapshots(f.ctx, f.uid, bank, 2, *p2.Next)
	testdb.Require(t, err == nil && len(p3.Snapshots) == 1 && p3.Next == nil, "p3 %+v err %v", p3, err)
	testdb.Require(t, p3.Snapshots[0].Amount.String() == "100" && p3.Snapshots[0].Change == nil, "p3[0] %+v", p3.Snapshots[0])
	// 摘要不受分頁影響
	testdb.Require(t, p3.Account.Balance.String() == "280", "balance %s", p3.Account.Balance)
}

func TestAccountSnapshots_InvalidParams(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	other := f.account("另一個", accounts.TypeCash)
	f.snapshot("2026-11-01", other, "1")
	otherSnap, err := f.rep.AccountSnapshots(f.ctx, f.uid, other, 0, "")
	testdb.Require(t, err == nil && len(otherSnap.Snapshots) == 1, "other %+v err %v", otherSnap, err)

	_, err = f.rep.AccountSnapshots(f.ctx, f.uid, bank, -1, "")
	wantCode(t, err, "invalid")
	_, err = f.rep.AccountSnapshots(f.ctx, f.uid, bank, 201, "")
	wantCode(t, err, "invalid")
	_, err = f.rep.AccountSnapshots(f.ctx, f.uid, bank, 0, "not-a-uuid")
	wantCode(t, err, "invalid")
	_, err = f.rep.AccountSnapshots(f.ctx, f.uid, bank, 0, uuid.NewString())
	wantCode(t, err, "invalid")
	_, err = f.rep.AccountSnapshots(f.ctx, f.uid, bank, 0, otherSnap.Snapshots[0].ID.String()) // 他帳戶的快照
	wantCode(t, err, "invalid")
}

func (f *fixture) accountBasketBroker(name string) uuid.UUID {
	f.t.Helper()
	m := accounts.BasketAccount
	a, err := (&accounts.Service{Pool: f.ev.Pool}).Create(f.ctx, f.uid, accounts.Account{Name: name, Type: accounts.TypeBrokerage, Currency: "TWD", BasketMode: &m})
	testdb.Require(f.t, err == nil, "create broker: %v", err)
	return a.ID
}

func TestAccountSnapshots_NotFound(t *testing.T) {
	f := setup(t)
	holdings := f.account("持股券商", accounts.TypeBrokerage)
	basketAcct := f.accountBasketBroker("帳戶券商")
	bank := f.account("銀行", accounts.TypeCash)
	_, err := f.rep.AccountSnapshots(f.ctx, f.uid, holdings, 0, "")
	wantCode(t, err, "not_found")
	_, err = f.rep.AccountSnapshots(f.ctx, f.uid, uuid.New(), 0, "")
	wantCode(t, err, "not_found")
	_, err = f.rep.AccountSnapshots(f.ctx, f.uid, basketAcct, 0, "")
	testdb.Require(t, err == nil, "account-mode broker: %v", err)

	// 他人帳戶
	stranger := testdb.NewUser(t, f.pool)
	_, err = f.rep.AccountSnapshots(f.ctx, stranger, bank, 0, "")
	wantCode(t, err, "not_found")
}

func TestAccountTransfers_SignAndScope(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	broker := f.accountBasketBroker("券商")
	f.confirmLines("general", "2026-11-05", fmt.Sprintf(
		`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"1000","amount_to":"1000","note":"入金"}]}`, bank, broker))
	f.confirmLines("general", "2026-11-10", fmt.Sprintf(
		`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"300","amount_to":"300"}]}`, broker, bank))

	got, err := f.rep.AccountTransfers(f.ctx, f.uid, broker, 0, "")
	testdb.Require(t, err == nil && len(got.Transfers) == 2 && got.Next == nil, "got %+v err %v", got, err)
	a, b := got.Transfers[0], got.Transfers[1]
	testdb.Require(t, a.Date == "2026-11-10" && a.Amount.String() == "-300" && a.CounterpartyName == "銀行", "a %+v", a)
	testdb.Require(t, b.Date == "2026-11-05" && b.Amount.String() == "1000" && b.CounterpartyName == "銀行" && b.Note == "入金", "b %+v", b)

	// 分頁
	p1, err := f.rep.AccountTransfers(f.ctx, f.uid, broker, 1, "")
	testdb.Require(t, err == nil && len(p1.Transfers) == 1 && p1.Next != nil, "p1 %+v err %v", p1, err)
	p2, err := f.rep.AccountTransfers(f.ctx, f.uid, broker, 1, *p1.Next)
	testdb.Require(t, err == nil && len(p2.Transfers) == 1 && p2.Next == nil && p2.Transfers[0].Amount.String() == "1000", "p2 %+v err %v", p2, err)
	_, err = f.rep.AccountTransfers(f.ctx, f.uid, broker, 1, uuid.NewString())
	wantCode(t, err, "invalid")

	_, err = f.rep.AccountTransfers(f.ctx, f.uid, bank, 0, "")
	wantCode(t, err, "not_found")
	holdings := f.account("持股券商", accounts.TypeBrokerage)
	_, err = f.rep.AccountTransfers(f.ctx, f.uid, holdings, 0, "")
	wantCode(t, err, "not_found")
}

func TestAccountTransfers_FxUsesOwnSideAmount(t *testing.T) {
	f := setup(t)
	broker := f.accountBasketBroker("券商")
	usd, err := (&accounts.Service{Pool: f.ev.Pool}).Create(f.ctx, f.uid, accounts.Account{Name: "美元帳戶", Type: accounts.TypeCash, Currency: "USD"})
	testdb.Require(t, err == nil, "create usd: %v", err)
	// 美元帳戶 → 券商：投入 320（台幣），扣 10 美元
	f.confirmLines("general", "2026-11-05", fmt.Sprintf(
		`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"10","amount_to":"320","fx_rate":"32"}]}`, usd.ID, broker))
	// 券商 → 美元帳戶：提出 640（台幣），入 20 美元
	f.confirmLines("general", "2026-11-10", fmt.Sprintf(
		`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"640","amount_to":"20","fx_rate":"32"}]}`, broker, usd.ID))
	got, err := f.rep.AccountTransfers(f.ctx, f.uid, broker, 0, "")
	testdb.Require(t, err == nil && len(got.Transfers) == 2, "got %+v err %v", got, err)
	testdb.Require(t, got.Transfers[0].Amount.String() == "-640" && got.Transfers[0].CounterpartyName == "美元帳戶", "out %+v", got.Transfers[0])
	testdb.Require(t, got.Transfers[1].Amount.String() == "320" && got.Transfers[1].CounterpartyName == "美元帳戶", "in %+v", got.Transfers[1])
}

func TestAccountTransfers_CursorOfOtherAccountInvalid(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	b1 := f.accountBasketBroker("券商一")
	b2 := f.accountBasketBroker("券商二")
	f.confirmLines("general", "2026-11-05", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"1","amount_to":"1"}]}`, bank, b1))
	f.confirmLines("general", "2026-11-06", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"2","amount_to":"2"}]}`, bank, b2))
	other, err := f.rep.AccountTransfers(f.ctx, f.uid, b2, 0, "")
	testdb.Require(t, err == nil && len(other.Transfers) == 1, "other %+v err %v", other, err)
	_, err = f.rep.AccountTransfers(f.ctx, f.uid, b1, 0, other.Transfers[0].ID.String())
	wantCode(t, err, "invalid")
}

func TestAccountSnapshots_ExpenseSummaryUsesFirstLine(t *testing.T) {
	f := setup(t)
	bank := f.account("銀行", accounts.TypeCash)
	f.snapshot("2026-11-01", bank, "1000")
	f.confirmLines("general", "2026-11-20", fmt.Sprintf(
		`{"expenses":[{"amount":"100","merchant":"全聯","category_id":"%s"},{"amount":"200","merchant":"家樂福","category_id":"%s"}],"balances":[{"account_id":"%s","delta":"-300"}]}`,
		f.food, f.food, bank))
	// 讓 position 最前的列擁有較大的 id，才能區分「依 position」與「依 id」排序
	su := testdb.Superuser(t, f.pool)
	_, err := su.Exec(f.ctx, `UPDATE finance.expense_lines SET id = CASE merchant
		WHEN '全聯' THEN 'ffffffff-ffff-ffff-ffff-ffffffffffff'::uuid ELSE '00000000-0000-0000-0000-000000000001'::uuid END
		WHERE merchant IN ('全聯', '家樂福')`)
	testdb.Require(t, err == nil, "set ids: %v", err)
	got, err := f.rep.AccountSnapshots(f.ctx, f.uid, bank, 0, "")
	testdb.Require(t, err == nil && len(got.Snapshots) == 2, "got %+v err %v", got, err)
	e := got.Snapshots[0].Expense
	testdb.Require(t, e != nil && e.Merchant == "全聯", "expense %+v", e)
}
