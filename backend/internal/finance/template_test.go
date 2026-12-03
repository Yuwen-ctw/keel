package finance_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/finance"
	"keel/internal/platform/apperr"
)

func requireInvalid(t *testing.T, err error, field string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid" || ae.Field != field {
		t.Fatalf("期望 invalid/%s，實際 %v", field, err)
	}
}

func TestTemplatePayload_StripsReadOnly(t *testing.T) {
	id := uuid.New()
	cat := uuid.New()
	in := finance.Lines{
		Expenses:      []finance.ExpenseInput{{ID: &id, Amount: decimal.NewFromInt(100), Currency: "TWD", Merchant: "店", CategoryID: cat, TagIDs: []uuid.UUID{}}},
		Incomes:       []finance.IncomeInput{{ID: &id, Amount: decimal.NewFromInt(5), Currency: "TWD", CategoryID: cat}},
		BudgetEntries: []finance.BudgetEntryInput{{ID: &id, BudgetID: cat, Amount: decimal.NewFromInt(7), Kind: "allocation", Currency: "USD"}},
		Transfers:     []finance.TransferInput{{ID: &id, FromAccountID: uuid.New(), ToAccountID: uuid.New(), AmountFrom: decimal.NewFromInt(1), AmountTo: decimal.NewFromInt(1)}},
		Trades:        []finance.TradeInput{{ID: &id, AccountID: uuid.New(), InstrumentID: uuid.New(), NewInstrument: true, Symbol: "VT", Quantity: decimal.NewFromInt(2), Price: decimal.NewFromInt(3)}},
	}
	raw, _ := json.Marshal(in)
	out, err := finance.Module{}.TemplatePayload(raw)
	if err != nil {
		t.Fatal(err)
	}
	got, err := finance.DecodeLines(out)
	if err != nil {
		t.Fatal(err)
	}
	if got.Expenses[0].ID != nil || got.Incomes[0].ID != nil || got.BudgetEntries[0].ID != nil || got.Transfers[0].ID != nil || got.Trades[0].ID != nil {
		t.Fatal("ID 應被清掉")
	}
	if got.BudgetEntries[0].Currency != "" {
		t.Fatal("預算異動幣別應被清掉")
	}
	tr := got.Trades[0]
	if tr.InstrumentID != uuid.Nil || tr.NewInstrument || tr.Symbol != "VT" {
		t.Fatalf("交易欄位不正確：%+v", tr)
	}
	if !got.Expenses[0].Amount.Equal(in.Expenses[0].Amount) || got.Expenses[0].CategoryID != cat || got.Expenses[0].Merchant != "店" {
		t.Fatal("其他欄位應保持")
	}
	if got.Incomes[0].CategoryID != cat || !got.Incomes[0].Amount.Equal(in.Incomes[0].Amount) {
		t.Fatal("收入欄位應保持")
	}
	if got.Transfers[0].FromAccountID != in.Transfers[0].FromAccountID || got.Transfers[0].ToAccountID != in.Transfers[0].ToAccountID {
		t.Fatal("轉移帳戶應保持")
	}
	if tr.AccountID != in.Trades[0].AccountID {
		t.Fatal("交易帳戶應保持")
	}
	if !tr.Quantity.Equal(decimal.NewFromInt(2)) || got.BudgetEntries[0].Kind != "allocation" {
		t.Fatal("其他欄位應保持")
	}
}

func TestTemplatePayload_RejectsBalances(t *testing.T) {
	raw, _ := json.Marshal(finance.Lines{Balances: []finance.BalanceInput{{AccountID: uuid.New()}}})
	_, err := finance.Module{}.TemplatePayload(raw)
	requireInvalid(t, err, "payload.finance.balances")
}

func TestTemplatePayload_RejectsAmendments(t *testing.T) {
	raw, _ := json.Marshal(finance.Lines{Amendments: []finance.AmendmentInput{{Target: "expense_line", TargetID: uuid.New(), Action: "void"}}})
	_, err := finance.Module{}.TemplatePayload(raw)
	requireInvalid(t, err, "payload.finance.amendments")
}

func TestTemplatePayload_RejectsEmpty(t *testing.T) {
	for _, raw := range []string{`{}`, `{"expenses":[],"incomes":[],"budget_entries":[],"transfers":[],"balances":[],"trades":[],"amendments":[]}`} {
		_, err := finance.Module{}.TemplatePayload(json.RawMessage(raw))
		requireInvalid(t, err, "payload.finance")
	}
}

func TestTemplatePayload_DeductionAllowed(t *testing.T) {
	cash := uuid.New()
	raw := json.RawMessage(`{"expenses":[{"amount":"100","category_id":"` + uuid.New().String() + `"}],"balances":[{"account_id":"` + cash.String() + `","delta":"-100","amount":"9","before":"5","prev_amount":"4","balance_on":"2026-11-01"}]}`)
	out, err := finance.Module{}.TemplatePayload(raw)
	if err != nil {
		t.Fatal(err)
	}
	got, err := finance.DecodeLines(out)
	if err != nil {
		t.Fatal(err)
	}
	b := got.Balances[0]
	if b.AccountID != cash || b.Delta == nil || b.Delta.String() != "-100" || !b.Amount.IsZero() || b.Before != nil || b.PrevAmount != nil || b.BalanceOn != nil {
		t.Fatalf("扣款快照不正確：%+v", b)
	}
}

func TestTemplatePayload_GeneralSnapshotRejected(t *testing.T) {
	raw := json.RawMessage(`{"expenses":[{"amount":"100","category_id":"` + uuid.New().String() + `"}],"balances":[{"account_id":"` + uuid.New().String() + `","amount":"100"}]}`)
	_, err := finance.Module{}.TemplatePayload(raw)
	requireInvalid(t, err, "payload.finance.balances")
}

func TestTemplatePayload_DeductionWithoutExpenseRejected(t *testing.T) {
	raw := json.RawMessage(`{"balances":[{"account_id":"` + uuid.New().String() + `","delta":"-100"}]}`)
	_, err := finance.Module{}.TemplatePayload(raw)
	requireInvalid(t, err, "payload.finance.balances")
}
