package finance

import (
	"encoding/json"

	"github.com/google/uuid"

	"keel/internal/core/events"
	"keel/internal/platform/apperr"
)

var _ events.TemplatePayloader = Module{}

// TemplatePayload 把草稿讀回的明細轉成可存成週期性範本的輸入：清掉唯讀欄位
// （各明細的 ID、扣款快照的預覽欄位、預算異動的 Currency、交易的 InstrumentID 與 NewInstrument）。
// 扣款快照必須搭配支出；一般餘額快照、修改提案與沒有明細的內容不能存成範本，回 invalid。
func (Module) TemplatePayload(payload json.RawMessage) (json.RawMessage, error) {
	l, err := DecodeLines(payload)
	if err != nil {
		return nil, err
	}
	if len(l.Balances) > 0 {
		if len(l.Expenses) == 0 {
			return nil, apperr.Invalid("payload.finance.balances", "扣款快照必須搭配支出才能存成範本")
		}
		for i := range l.Balances {
			if l.Balances[i].Delta == nil {
				return nil, apperr.Invalid("payload.finance.balances", "含有一般餘額快照的草稿不能存成範本")
			}
			clearBalanceReadOnly(&l.Balances[i])
		}
	}
	if len(l.Amendments) > 0 {
		return nil, apperr.Invalid("payload.finance.amendments", "修改提案不能存成範本")
	}
	if l.count() == 0 {
		return nil, apperr.Invalid("payload.finance", "沒有明細的草稿不能存成範本")
	}
	for i := range l.Expenses {
		l.Expenses[i].ID = nil
	}
	for i := range l.Incomes {
		l.Incomes[i].ID = nil
	}
	for i := range l.BudgetEntries {
		l.BudgetEntries[i].ID = nil
		l.BudgetEntries[i].Currency = ""
	}
	for i := range l.Transfers {
		l.Transfers[i].ID = nil
	}
	for i := range l.Trades {
		l.Trades[i].ID = nil
		l.Trades[i].InstrumentID = uuid.Nil
		l.Trades[i].NewInstrument = false
	}
	return json.Marshal(l)
}
