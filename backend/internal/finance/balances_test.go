package finance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"keel/internal/core/events"
	"keel/internal/finance/accounts"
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
