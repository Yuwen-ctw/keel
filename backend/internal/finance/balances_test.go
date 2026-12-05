package finance_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/accounts"
	"keel/internal/finance/reports"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
	"keel/internal/platform/testdb"
)

// cashWithBase 建立現金帳戶，並先確認一筆 amount=52300 的一般快照當基準。
func cashWithBase(t *testing.T) (*fixture, uuid.UUID) {
	t.Helper()
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	f.confirmed("2026-11-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"52300"}]}`, cash))
	return f, cash
}

func tomorrowTaipei() string {
	today, _ := time.Parse("2006-01-02", clock.TodayTaipei(time.Now()))
	return today.AddDate(0, 0, 1).Format("2006-01-02")
}

func TestDraft_DeductionPreview(t *testing.T) {
	f, cash := cashWithBase(t)
	ev, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-2500"}]}`, cash))
	testdb.Require(t, err == nil, "draft: %v", err)
	b := readLines(t, ev).Balances[0]
	testdb.Require(t, b.Delta != nil && b.Delta.String() == "-2500", "delta %v", b.Delta)
	testdb.Require(t, b.Before != nil && b.Before.String() == "52300", "before %v", b.Before)
	testdb.Require(t, b.Amount.String() == "49800", "amount %s", b.Amount)
	testdb.Require(t, b.PrevAmount == nil && b.BalanceOn == nil, "readonly %v %v", b.PrevAmount, b.BalanceOn)
}

func TestDraft_DeductionPreviewIsLive(t *testing.T) {
	f, cash := cashWithBase(t)
	ev, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-2500"}]}`, cash))
	testdb.Require(t, err == nil, "draft: %v", err)
	f.confirmed(clock.TodayTaipei(time.Now()), fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"60000"}]}`, cash))
	got, err := f.ev.Get(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	b := readLines(t, got).Balances[0]
	testdb.Require(t, b.Before != nil && b.Before.String() == "60000" && b.Amount.String() == "57500", "before %v amount %s", b.Before, b.Amount)
}

func TestDraft_DeductionRoundTripKeepsDelta(t *testing.T) {
	f, cash := cashWithBase(t)
	ev, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-2500"}]}`, cash))
	testdb.Require(t, err == nil, "draft: %v", err)
	var raw struct {
		Balances json.RawMessage `json:"balances"`
	}
	testdb.Require(t, json.Unmarshal(ev.Payload["finance"], &raw) == nil, "decode")
	got, err := f.ev.ReplaceDraft(context.Background(), f.uid, ev.ID, events.CreateInput{
		Kind: "general", OccurredOn: "2026-11-01", Source: events.Source{Type: "manual"},
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(`{"balances":` + string(raw.Balances) + `}`)},
	})
	testdb.Require(t, err == nil, "replace: %v", err)
	b := readLines(t, got).Balances[0]
	testdb.Require(t, b.Delta != nil && b.Delta.String() == "-2500" && b.Amount.String() == "49800", "got %+v", b)
}

func TestDraft_DeductionNoSnapshotPreviewFromZero(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	ev, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-2500"}]}`, cash))
	testdb.Require(t, err == nil, "draft: %v", err)
	b := readLines(t, ev).Balances[0]
	testdb.Require(t, b.Before == nil && b.Amount.String() == "-2500", "got %+v", b)
}

func TestDraft_GeneralBeforeUsesEventDate(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	f.confirmed("2026-11-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"100"}]}`, cash))
	f.confirmed("2026-11-20", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"200"}]}`, cash))
	ev := f.draftOn("general", "2026-11-10", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"150"}]}`, cash))
	got, err := f.ev.Get(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	b := readLines(t, got).Balances[0]
	testdb.Require(t, b.Before != nil && b.Before.String() == "100" && b.Amount.String() == "150", "got %+v", b)
}

func TestDraft_DeltaRules(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	card := f.account("信用卡", "TWD", accounts.TypeCreditCard)
	_, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"0"}]}`, cash))
	wantApp(t, err, "invalid", "balances[0].delta")
	_, err = f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"1.23456"}]}`, cash))
	wantApp(t, err, "invalid", "balances[0].delta")
	_, err = f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-100"}]}`, card))
	wantApp(t, err, "invalid", "balances[0].delta")
	testdb.Require(t, strings.Contains(err.Error(), "現金帳戶"), "msg %v", err)
}

func TestDraft_CashBalanceNegativeRejected(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	card := f.account("信用卡", "TWD", accounts.TypeCreditCard)
	_, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"-1"}]}`, cash))
	wantApp(t, err, "invalid", "balances[0].amount")
	_, err = f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"-1"}]}`, card))
	wantApp(t, err, "invalid", "balances[0].amount")
}

func TestDraft_OneSnapshotPerAccount(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	_, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"100"},{"account_id":"%s","delta":"-5"}]}`, cash, cash))
	wantApp(t, err, "invalid", "balances[1].account_id")
}

func TestDraft_GeneralSnapshotFutureDateRejected(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	lines := fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"100"}]}`, cash)
	input := func(finance string) events.CreateInput {
		return events.CreateInput{Kind: "general", OccurredOn: tomorrowTaipei(), Source: events.Source{Type: "manual"},
			Payload: map[string]json.RawMessage{"finance": json.RawMessage(finance)}}
	}
	_, err := f.ev.CreateDraft(context.Background(), f.uid, input(lines))
	wantApp(t, err, "invalid", "occurred_on")

	ok := f.draftOn("general", "2026-11-01", lines)
	_, err = f.ev.ReplaceDraft(context.Background(), f.uid, ok.ID, input(lines))
	wantApp(t, err, "invalid", "occurred_on")

	mixed := fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s"}],"balances":[{"account_id":"%s","delta":"-100"}]}`, f.food, cash)
	_, err = f.ev.CreateDraft(context.Background(), f.uid, input(mixed))
	testdb.Require(t, err == nil, "deduction + expense on future date: %v", err)
}

func TestConfirm_GeneralSnapshotFutureDateRejected(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	ev := f.draftOn("general", "2026-11-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"100"}]}`, cash))
	_, err := testdb.Superuser(t, f.ev.Pool).Exec(context.Background(), `UPDATE core.events SET occurred_on=$2 WHERE id=$1`, ev.ID, tomorrowTaipei())
	testdb.Require(t, err == nil, "update: %v", err)
	_, err = f.ev.Confirm(context.Background(), f.uid, ev.ID)
	wantApp(t, err, "invalid", "occurred_on")
}

func TestDraft_DeductionPreviewOutOfRange(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	f.confirmed("2026-11-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"99999999999999"}]}`, cash))
	_, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"99999999999999"}]}`, cash))
	wantApp(t, err, "invalid", "balances[0].delta")
}

// latestOf 回傳報表中該帳戶的最新餘額與日期。
func (f *fixture) latestOf(acct uuid.UUID) reports.AccountBalance {
	f.t.Helper()
	res, err := (&reports.Service{Pool: f.ev.Pool}).LatestAccountBalances(context.Background(), f.uid)
	testdb.Require(f.t, err == nil, "latest balances: %v", err)
	for _, b := range res.Accounts {
		if b.AccountID == acct {
			return b
		}
	}
	f.t.Fatalf("account %s not in report", acct)
	return reports.AccountBalance{}
}

// lockAccounts 以另一個交易鎖住帳戶列，回傳該交易（呼叫端 Commit 後放開）。
func (f *fixture) lockAccounts(ids ...uuid.UUID) pgx.Tx {
	f.t.Helper()
	ctx := context.Background()
	blocker, err := f.ev.Pool.Begin(ctx)
	testdb.Require(f.t, err == nil, "begin blocker: %v", err)
	f.t.Cleanup(func() { _ = blocker.Rollback(ctx) })
	_, err = blocker.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, f.uid.String())
	testdb.Require(f.t, err == nil, "set user: %v", err)
	_, err = blocker.Exec(ctx, `SELECT 1 FROM finance.accounts WHERE id = ANY($1) FOR UPDATE`, ids)
	testdb.Require(f.t, err == nil, "lock accounts: %v", err)
	return blocker
}

// confirmAll 同時確認多份草稿：等全部卡在 blocker 的鎖上之後才放開，讓確認確實重疊。
func (f *fixture) confirmAll(blocker pgx.Tx, ids ...uuid.UUID) ([]events.Event, []error) {
	f.t.Helper()
	ctx := context.Background()
	evs, errs := make([]events.Event, len(ids)), make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id uuid.UUID) {
			defer wg.Done()
			evs[i], errs[i] = f.ev.Confirm(ctx, f.uid, id)
		}(i, id)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		// pg_stat_activity 在同一交易內是固定快照，所以用另一條連線查詢。
		err := f.ev.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
		testdb.Require(f.t, err == nil, "count waiters: %v", err)
		if waiting >= len(ids) {
			break
		}
		testdb.Require(f.t, time.Now().Before(deadline), "confirms never blocked on the accounts (waiting=%d)", waiting)
		time.Sleep(20 * time.Millisecond)
	}
	testdb.Require(f.t, blocker.Commit(ctx) == nil, "release blocker")
	wg.Wait()
	return evs, errs
}

func TestConfirm_Deduction(t *testing.T) {
	f, cash := cashWithBase(t)
	ev := f.draftOn("general", "2026-11-20", fmt.Sprintf(
		`{"expenses":[{"amount":"2500","category_id":"%s"}],"balances":[{"account_id":"%s","delta":"-2500"}]}`, f.food, cash))
	// 確認前後各取一次今天，跨過台北午夜時兩者都算對。
	before := clock.TodayTaipei(time.Now())
	got, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	after := clock.TodayTaipei(time.Now())
	isToday := func(d string) bool { return d == before || d == after }
	b := readLines(t, got).Balances[0]
	testdb.Require(t, b.Amount.String() == "49800", "amount %s", b.Amount)
	testdb.Require(t, b.PrevAmount != nil && b.PrevAmount.String() == "52300", "prev %v", b.PrevAmount)
	testdb.Require(t, b.BalanceOn != nil && isToday(*b.BalanceOn), "balance_on %v", b.BalanceOn)
	testdb.Require(t, b.Delta != nil && b.Delta.String() == "-2500" && b.Before == nil, "got %+v", b)
	l := f.latestOf(cash)
	testdb.Require(t, l.Amount.String() == "49800" && l.AsOf == *b.BalanceOn, "latest %+v", l)
}

func TestConfirm_DeductionNegativeRejected(t *testing.T) {
	f := setup(t)
	cash := f.account("錢包", "TWD", accounts.TypeCash)
	f.confirmed("2026-11-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"1000"}]}`, cash))
	ev, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-2500"}]}`, cash))
	testdb.Require(t, err == nil, "draft: %v", err)
	_, err = f.ev.Confirm(context.Background(), f.uid, ev.ID)
	wantApp(t, err, "invalid", "balances[0].delta")
	for _, s := range []string{"錢包", "1,000", "-1,500"} {
		testdb.Require(t, strings.Contains(err.Error(), s), "msg %q missing %q", err, s)
	}
	got, err := f.ev.Get(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil && got.Status == "draft", "status %s err %v", got.Status, err)
}

func TestConfirm_DeductionNoSnapshotRejected(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	ev, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-2500"}]}`, cash))
	testdb.Require(t, err == nil, "draft: %v", err)
	_, err = f.ev.Confirm(context.Background(), f.uid, ev.ID)
	wantApp(t, err, "invalid", "balances[0].delta")

	ev, err = f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"3000"}]}`, cash))
	testdb.Require(t, err == nil, "draft: %v", err)
	got, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	b := readLines(t, got).Balances[0]
	testdb.Require(t, b.Amount.String() == "3000" && b.PrevAmount == nil, "got %+v", b)
}

func TestConfirm_DeductionAfterSameDayGeneral(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	today := clock.TodayTaipei(time.Now())
	f.confirmed(today, fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"70000"}]}`, cash))
	ev := f.draftOn("general", today, fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-500"}]}`, cash))
	got, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	b := readLines(t, got).Balances[0]
	testdb.Require(t, b.PrevAmount != nil && b.PrevAmount.String() == "70000" && b.Amount.String() == "69500", "got %+v", b)
	testdb.Require(t, f.latestOf(cash).Amount.String() == "69500", "latest %+v", f.latestOf(cash))
}

func TestConfirm_DeductionClosedAccountRejected(t *testing.T) {
	f, cash := cashWithBase(t)
	ev, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-100"}]}`, cash))
	testdb.Require(t, err == nil, "draft: %v", err)
	closed := "closed"
	_, err = f.acc.Update(context.Background(), f.uid, cash, nil, nil, &closed)
	testdb.Require(t, err == nil, "close account: %v", err)
	_, err = f.ev.Confirm(context.Background(), f.uid, ev.ID)
	wantApp(t, err, "invalid", "balances[0].account_id")
}

func TestConfirm_DeductionResultOutOfRange(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	f.confirmed("2026-11-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"0"}]}`, cash))
	ev, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"99999999999999"}]}`, cash))
	testdb.Require(t, err == nil, "draft: %v", err)
	// 草稿建立後餘額變動，確認時算出的結果超出範圍。
	f.confirmed(clock.TodayTaipei(time.Now()), fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"1"}]}`, cash))
	_, err = f.ev.Confirm(context.Background(), f.uid, ev.ID)
	wantApp(t, err, "invalid", "balances[0].delta")
}

func TestConfirm_TwoDeductionsConcurrently(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	f.confirmed("2026-11-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"10000"}]}`, cash))
	lines := fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-1000"}]}`, cash)
	ids := []uuid.UUID{f.draftOn("general", "2026-11-20", lines).ID, f.draftOn("general", "2026-11-20", lines).ID}

	evs, errs := f.confirmAll(f.lockAccounts(cash), ids...)
	testdb.Require(t, errs[0] == nil && errs[1] == nil, "errs %v", errs)
	testdb.Require(t, f.latestOf(cash).Amount.String() == "8000", "latest %+v", f.latestOf(cash))

	first, second := evs[0], evs[1]
	if second.ConfirmedAt.Before(*first.ConfirmedAt) {
		first, second = second, first
	}
	p1, p2 := readLines(t, first).Balances[0], readLines(t, second).Balances[0]
	testdb.Require(t, p1.PrevAmount != nil && p1.PrevAmount.String() == "10000" && p1.Amount.String() == "9000", "first %+v", p1)
	testdb.Require(t, p2.PrevAmount != nil && p2.PrevAmount.String() == "9000" && p2.Amount.String() == "8000", "second %+v", p2)
	testdb.Require(t, second.ConfirmedAt.After(*first.ConfirmedAt), "confirmed_at %v %v", first.ConfirmedAt, second.ConfirmedAt)
}

func TestConfirm_GeneralSnapshotAndDeductionConcurrently(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	today := clock.TodayTaipei(time.Now())
	f.confirmed("2026-11-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"10000"}]}`, cash))
	general := f.draftOn("general", today, fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"5000"}]}`, cash))
	deduct := f.draftOn("general", today, fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-1000"}]}`, cash))

	evs, errs := f.confirmAll(f.lockAccounts(cash), general.ID, deduct.ID)
	testdb.Require(t, errs[0] == nil && errs[1] == nil, "errs %v", errs)
	g, d := readLines(t, evs[0]).Balances[0], readLines(t, evs[1]).Balances[0]
	if evs[0].ConfirmedAt.Before(*evs[1].ConfirmedAt) {
		// 一般快照先確認：扣款以 5000 為原本值
		testdb.Require(t, g.PrevAmount != nil && g.PrevAmount.String() == "10000" && g.Amount.String() == "5000", "general %+v", g)
		testdb.Require(t, d.PrevAmount != nil && d.PrevAmount.String() == "5000" && d.Amount.String() == "4000", "deduct %+v", d)
		testdb.Require(t, f.latestOf(cash).Amount.String() == "4000", "latest %+v", f.latestOf(cash))
	} else {
		// 扣款先確認：一般快照的原本值為扣款後的 9000
		testdb.Require(t, d.PrevAmount != nil && d.PrevAmount.String() == "10000" && d.Amount.String() == "9000", "deduct %+v", d)
		testdb.Require(t, g.PrevAmount != nil && g.PrevAmount.String() == "9000" && g.Amount.String() == "5000", "general %+v", g)
		testdb.Require(t, f.latestOf(cash).Amount.String() == "5000", "latest %+v", f.latestOf(cash))
	}
}

func TestConfirm_DeductionLocksInAccountOrder(t *testing.T) {
	f := setup(t)
	a := f.account("現金A", "TWD", accounts.TypeCash)
	b := f.account("現金B", "TWD", accounts.TypeCash)
	f.confirmed("2026-11-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"1000"},{"account_id":"%s","amount":"1000"}]}`, a, b))
	pair := `{"balances":[{"account_id":"%s","delta":"-100"},{"account_id":"%s","delta":"-100"}]}`
	ids := []uuid.UUID{
		f.draftOn("general", "2026-11-20", fmt.Sprintf(pair, a, b)).ID,
		f.draftOn("general", "2026-11-20", fmt.Sprintf(pair, b, a)).ID,
	}
	// 兩個帳戶都先被鎖住；若確認依明細順序上鎖，放開後兩者會互相等待而死結。
	_, errs := f.confirmAll(f.lockAccounts(a, b), ids...)
	testdb.Require(t, errs[0] == nil && errs[1] == nil, "errs %v", errs)
	testdb.Require(t, f.latestOf(a).Amount.String() == "800" && f.latestOf(b).Amount.String() == "800",
		"a %+v b %+v", f.latestOf(a), f.latestOf(b))
}

func TestConfirm_GeneralSnapshotRecordsPrev(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	f.confirmed("2026-11-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"100"}]}`, cash))
	f.confirmed("2026-11-20", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"200"}]}`, cash))
	got := f.confirmed("2026-11-10", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"150"}]}`, cash))
	b := readLines(t, got).Balances[0]
	testdb.Require(t, b.PrevAmount != nil && b.PrevAmount.String() == "100" && b.Amount.String() == "150", "got %+v", b)
	testdb.Require(t, b.BalanceOn == nil && b.Delta == nil, "got %+v", b)
}

func TestConfirm_DeductionIndependentOfExpense(t *testing.T) {
	f, cash := cashWithBase(t)
	ctx := context.Background()
	ev := f.confirmed("2026-11-20", fmt.Sprintf(
		`{"expenses":[{"amount":"2500","category_id":"%s"}],"balances":[{"account_id":"%s","delta":"-2500"}]}`, f.food, cash))
	am := f.mustAmendDraft("2026-11-21", one("expense_line", f.lineID("expense_lines", ev.ID, ""), "void", ""))
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "void expense: %v", err)
	testdb.Require(t, f.latestOf(cash).Amount.String() == "49800", "latest after voiding expense %+v", f.latestOf(cash))

	ev2 := f.confirmed("2026-11-20", fmt.Sprintf(
		`{"expenses":[{"amount":"300","category_id":"%s"}],"balances":[{"account_id":"%s","delta":"-300"}]}`, f.food, cash))
	testdb.Require(t, f.latestOf(cash).Amount.String() == "49500", "latest %+v", f.latestOf(cash))
	exp2 := f.lineID("expense_lines", ev2.ID, "")
	am = f.mustAmendDraft("2026-11-21", one("balance_snapshot", f.lineID("balance_snapshots", ev2.ID, ""), "void", ""))
	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "void snapshot: %v", err)
	amt, voided := f.expenseAmount(exp2)
	testdb.Require(t, !voided && amt.String() == "300", "expense %s voided %v", amt, voided)
	testdb.Require(t, f.latestOf(cash).Amount.String() == "49800", "latest after voiding snapshot %+v", f.latestOf(cash))
}

func manualPayload(f *fixture, amount, cash, delta string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"expenses":[{"amount":%q,"category_id":"%s"}],"balances":[{"account_id":"%s","delta":%q}]}`,
		amount, f.food, cash, delta))
}

func TestCheckManual_ExpenseWithDeduction(t *testing.T) {
	f := setup(t)
	cash := uuid.New()
	m := finance.Module{}
	testdb.Require(t, m.CheckManual(context.Background(), nil, "general", "2026-11-02", manualPayload(f, "2500", cash.String(), "-2500")) == nil, "支出加扣款應通過")
	testdb.Require(t, m.CheckManual(context.Background(), nil, "general", "2026-11-02", manualPayload(f, "-300", cash.String(), "300")) == nil, "退款加扣款應通過")
	wantApp(t, m.CheckManual(context.Background(), nil, "general", "2026-11-02", manualPayload(f, "2500", cash.String(), "-2400")), "invalid", "balances[0].delta")
	general := json.RawMessage(fmt.Sprintf(`{"expenses":[{"amount":"2500","category_id":"%s"}],"balances":[{"account_id":"%s","amount":"100"}]}`, f.food, cash))
	wantApp(t, m.CheckManual(context.Background(), nil, "general", "2026-11-02", general), "invalid", "balances[0].delta")
	two := json.RawMessage(fmt.Sprintf(`{"expenses":[{"amount":"2500","category_id":"%s"}],"balances":[{"account_id":"%s","delta":"-1"},{"account_id":"%s","delta":"-2"}]}`, f.food, cash, uuid.New()))
	wantApp(t, m.CheckManual(context.Background(), nil, "general", "2026-11-02", two), "invalid", "payload")
	withIncome := json.RawMessage(fmt.Sprintf(`{"expenses":[{"amount":"1","category_id":"%s"}],"incomes":[{"amount":"1","category_id":"%s"}],"balances":[{"account_id":"%s","delta":"-1"}]}`, f.food, f.pay, cash))
	wantApp(t, m.CheckManual(context.Background(), nil, "general", "2026-11-02", withIncome), "invalid", "payload")
}

func TestCreateConfirmed_ExpenseWithDeduction(t *testing.T) {
	f, cash := cashWithBase(t)
	id := uuid.New()
	in := events.CreateInput{Kind: "general", OccurredOn: "2026-11-02",
		Payload: map[string]json.RawMessage{"finance": manualPayload(f, "2500", cash.String(), "-2500")}}
	ev, created, err := f.ev.CreateConfirmed(context.Background(), f.uid, id, in)
	testdb.Require(t, err == nil && created && ev.Status == "confirmed", "create: %v %v", created, err)
	testdb.Require(t, f.latestOf(cash).Amount.String() == "49800", "balance %s", f.latestOf(cash).Amount)
	_, created, err = f.ev.CreateConfirmed(context.Background(), f.uid, id, in)
	testdb.Require(t, err == nil && !created, "resend: %v %v", created, err)
	testdb.Require(t, f.latestOf(cash).Amount.String() == "49800", "balance after resend %s", f.latestOf(cash).Amount)
}

func TestDraft_DeductionCurrencyMustMatchExpense(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	_, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"10","currency":"USD","category_id":"%s"}],"balances":[{"account_id":"%s","delta":"-10"}]}`, f.food, cash))
	wantApp(t, err, "invalid", "balances[0].account_id")
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && strings.Contains(ae.Message, "TWD") && strings.Contains(ae.Message, "USD"), "msg %v", err)
	_, err = f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-10"}]}`, cash))
	testdb.Require(t, err == nil, "pure deduction: %v", err)
}

// manualRejected 以手動新增送出支出加扣款，期望被拒絕，且事件未建立、現金餘額不變。
func manualRejected(t *testing.T, f *fixture, cash, acct uuid.UUID, currency, field string) {
	t.Helper()
	id := uuid.New()
	p := fmt.Sprintf(`{"expenses":[{"amount":"100","currency":%q,"category_id":"%s"}],"balances":[{"account_id":"%s","delta":"-100"}]}`, currency, f.food, acct)
	_, created, err := f.ev.CreateConfirmed(context.Background(), f.uid, id, events.CreateInput{Kind: "general", OccurredOn: "2026-11-02",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(p)}})
	testdb.Require(t, !created, "不應建立")
	wantApp(t, err, "invalid", field)
	_, err = f.ev.Get(context.Background(), f.uid, id)
	wantApp(t, err, "not_found", "")
	var n int
	err = testdb.Superuser(t, f.ev.Pool).QueryRow(context.Background(), `SELECT count(*) FROM finance.balance_snapshots WHERE account_id = $1`, cash).Scan(&n)
	testdb.Require(t, err == nil && n == 1, "快照筆數 %d（應只有基準 1 筆）%v", n, err)
}

func TestCreateConfirmed_DeductionCreditCardRejected(t *testing.T) {
	f, cash := cashWithBase(t)
	card := f.account("信用卡", "TWD", accounts.TypeCreditCard)
	manualRejected(t, f, cash, card, "TWD", "balances[0].delta")
}

func TestCreateConfirmed_DeductionClosedAccountRejected(t *testing.T) {
	f, cash := cashWithBase(t)
	closed := "closed"
	_, err := f.acc.Update(context.Background(), f.uid, cash, nil, nil, &closed)
	testdb.Require(t, err == nil, "close: %v", err)
	manualRejected(t, f, cash, cash, "TWD", "balances[0].account_id")
}

func TestCreateConfirmed_DeductionCurrencyMismatchRejected(t *testing.T) {
	f, cash := cashWithBase(t)
	manualRejected(t, f, cash, cash, "USD", "balances[0].account_id")
}

// 預排（未來日期）的支出加扣款：允許，扣款在確認當下發生，日期為今天而不是支出的日期。
func TestConfirm_FutureExpenseDeductionAtConfirmTime(t *testing.T) {
	f, cash := cashWithBase(t)
	ev := f.draftOn("general", tomorrowTaipei(), fmt.Sprintf(
		`{"expenses":[{"amount":"2500","category_id":"%s"}],"balances":[{"account_id":"%s","delta":"-2500"}]}`, f.food, cash))
	before := clock.TodayTaipei(time.Now())
	got, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	after := clock.TodayTaipei(time.Now())
	b := readLines(t, got).Balances[0]
	testdb.Require(t, b.Amount.String() == "49800" && b.BalanceOn != nil && (*b.BalanceOn == before || *b.BalanceOn == after),
		"balance %+v", b)
	testdb.Require(t, f.latestOf(cash).Amount.String() == "49800", "latest %+v", f.latestOf(cash))
}

// 扣款快照的修改提案只改金額：delta、balance_on、prev_amount 不變，最新餘額依新金額。
func TestAmend_DeductionAmountKeepsDeltaFields(t *testing.T) {
	f, cash := cashWithBase(t)
	ev := f.confirmed("2026-11-20", fmt.Sprintf(`{"balances":[{"account_id":"%s","delta":"-2500"}]}`, cash))
	orig := readLines(t, ev).Balances[0]
	am := f.mustAmendDraft("2026-11-21", one("balance_snapshot", f.lineID("balance_snapshots", ev.ID, ""), "update", `{"amount":"49000"}`))
	_, err := f.ev.Confirm(context.Background(), f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm amendment: %v", err)
	got, err := f.ev.Get(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	b := readLines(t, got).Balances[0]
	testdb.Require(t, b.Amount.String() == "49000" && b.Delta != nil && b.Delta.Equal(*orig.Delta) &&
		b.PrevAmount != nil && b.PrevAmount.Equal(*orig.PrevAmount) && b.BalanceOn != nil && *b.BalanceOn == *orig.BalanceOn,
		"orig %+v got %+v", orig, b)
	testdb.Require(t, f.latestOf(cash).Amount.String() == "49000", "latest %+v", f.latestOf(cash))
}

func manualTransfer(from, to uuid.UUID, amount, dFrom, dTo string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":%q,"amount_to":%q}],"balances":[{"account_id":"%s","delta":%q},{"account_id":"%s","delta":%q}]}`,
		from, to, amount, amount, from, dFrom, to, dTo))
}

func TestCheckManual_Transfer(t *testing.T) {
	f := setup(t)
	a, b := uuid.New(), uuid.New()
	m := finance.Module{}
	ok := m.CheckManual(context.Background(), nil, "general", "2026-11-02", manualTransfer(a, b, "10000", "-10000", "10000"))
	testdb.Require(t, ok == nil, "轉移加兩筆扣款應通過: %v", ok)
	// 快照順序相反也通過
	rev := json.RawMessage(fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"5","amount_to":"5"}],"balances":[{"account_id":"%s","delta":"5"},{"account_id":"%s","delta":"-5"}]}`, a, b, b, a))
	testdb.Require(t, m.CheckManual(context.Background(), nil, "general", "2026-11-02", rev) == nil, "順序相反應通過")
	tr := func(amtFrom, amtTo string) string {
		return fmt.Sprintf(`"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":%q,"amount_to":%q}]`, a, b, amtFrom, amtTo)
	}
	bad := map[string]json.RawMessage{
		"轉出金額不符":   manualTransfer(a, b, "10000", "-9000", "10000"),
		"轉入金額不符":   manualTransfer(a, b, "10000", "-10000", "9000"),
		"正負號相反":    manualTransfer(a, b, "10000", "10000", "-10000"),
		"快照帳戶不是兩端": json.RawMessage(fmt.Sprintf(`{%s,"balances":[{"account_id":"%s","delta":"-1"},{"account_id":"%s","delta":"1"}]}`, tr("1", "1"), a, uuid.New())),
		"少一筆快照":    json.RawMessage(fmt.Sprintf(`{%s,"balances":[{"account_id":"%s","delta":"-1"}]}`, tr("1", "1"), a)),
		"轉出轉入金額不同": json.RawMessage(fmt.Sprintf(`{%s,"balances":[{"account_id":"%s","delta":"-1"},{"account_id":"%s","delta":"2"}]}`, tr("1", "2"), a, b)),
		"一般快照":     json.RawMessage(fmt.Sprintf(`{%s,"balances":[{"account_id":"%s","amount":"0"},{"account_id":"%s","delta":"1"}]}`, tr("1", "1"), a, b)),
		"帶支出":      json.RawMessage(fmt.Sprintf(`{"expenses":[{"amount":"1","category_id":"%s"}],%s,"balances":[{"account_id":"%s","delta":"-1"},{"account_id":"%s","delta":"1"}]}`, f.food, tr("1", "1"), a, b)),
		"只有轉移":     json.RawMessage(fmt.Sprintf(`{%s}`, tr("1", "1"))),
		"兩筆轉移":     json.RawMessage(fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"1","amount_to":"1"},{"from_account_id":"%s","to_account_id":"%s","amount_from":"1","amount_to":"1"}],"balances":[{"account_id":"%s","delta":"-1"},{"account_id":"%s","delta":"1"}]}`, a, b, a, b, a, b)),
	}
	for name, p := range bad {
		err := m.CheckManual(context.Background(), nil, "general", "2026-11-02", p)
		var ae *apperr.Error
		testdb.Require(t, errors.As(err, &ae) && ae.Code == "invalid" && ae.Field == "payload", "%s: %v", name, err)
	}
}

func TestCreateConfirmed_ManualTransfer(t *testing.T) {
	f, cash := cashWithBase(t) // cash 基準 52300
	other := f.account("薪轉", "TWD", accounts.TypeCash)
	id := uuid.New()
	in := events.CreateInput{Kind: "general", OccurredOn: "2026-11-02",
		Payload: map[string]json.RawMessage{"finance": manualTransfer(cash, other, "10000", "-10000", "10000")}}
	_, created, err := f.ev.CreateConfirmed(context.Background(), f.uid, id, in)
	testdb.Require(t, err == nil && created, "create: %v %v", created, err)
	testdb.Require(t, f.latestOf(cash).Amount.String() == "42300", "轉出 %s", f.latestOf(cash).Amount)
	testdb.Require(t, f.latestOf(other).Amount.String() == "10000", "轉入 %s", f.latestOf(other).Amount)
	_, created, err = f.ev.CreateConfirmed(context.Background(), f.uid, id, in)
	testdb.Require(t, err == nil && !created, "resend: %v %v", created, err)
	testdb.Require(t, f.latestOf(cash).Amount.String() == "42300", "重送後轉出 %s", f.latestOf(cash).Amount)
	testdb.Require(t, f.latestOf(other).Amount.String() == "10000", "重送後轉入 %s", f.latestOf(other).Amount)
}

func TestCreateConfirmed_TransferInsufficientRejected(t *testing.T) {
	f, cash := cashWithBase(t)
	other := f.account("薪轉", "TWD", accounts.TypeCash)
	id := uuid.New()
	_, created, err := f.ev.CreateConfirmed(context.Background(), f.uid, id, events.CreateInput{Kind: "general", OccurredOn: "2026-11-02",
		Payload: map[string]json.RawMessage{"finance": manualTransfer(cash, other, "60000", "-60000", "60000")}})
	testdb.Require(t, !created, "不應建立")
	wantApp(t, err, "invalid", "balances[0].delta")
	testdb.Require(t, f.latestOf(cash).Amount.String() == "52300", "轉出不變 %s", f.latestOf(cash).Amount)
	var n int
	su := testdb.Superuser(t, f.ev.Pool)
	err = su.QueryRow(context.Background(), `SELECT count(*) FROM finance.balance_snapshots WHERE account_id = $1`, other).Scan(&n)
	testdb.Require(t, err == nil && n == 0, "轉入帳戶不應有快照，實際 %d %v", n, err)
	err = su.QueryRow(context.Background(), `SELECT count(*) FROM finance.transfers WHERE event_id = $1`, id).Scan(&n)
	testdb.Require(t, err == nil && n == 0, "不應有轉移，實際 %d %v", n, err)
	err = su.QueryRow(context.Background(), `SELECT count(*) FROM core.events WHERE id = $1`, id).Scan(&n)
	testdb.Require(t, err == nil && n == 0, "不應有事件，實際 %d %v", n, err)
}

func TestCreateConfirmed_TransferCrossCurrencyRejected(t *testing.T) {
	f, cash := cashWithBase(t)
	usd := f.account("美元活存", "USD", accounts.TypeCash)
	_, created, err := f.ev.CreateConfirmed(context.Background(), f.uid, uuid.New(), events.CreateInput{Kind: "general", OccurredOn: "2026-11-02",
		Payload: map[string]json.RawMessage{"finance": manualTransfer(cash, usd, "100", "-100", "100")}})
	testdb.Require(t, !created, "不應建立")
	wantApp(t, err, "invalid", "transfers[0].fx_rate")
}
