// Package reports 提供交易層的財務查詢：預算餘額、帳戶餘額、估值、未分配的錢與紀錄搜尋。
package reports

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

// Service 提供財務查詢。
type Service struct{ Pool *pgxpool.Pool }

// CurrencyAmount 是單一幣別的金額。
type CurrencyAmount struct {
	Currency string          `json:"currency"`
	Amount   decimal.Decimal `json:"amount"`
}

// Excluded 是未計入預算餘額的草稿筆數，以及依幣別分列的金額影響。
type Excluded struct {
	DraftCount   int              `json:"draft_count"`
	DraftAmounts []CurrencyAmount `json:"draft_amounts"`
}
