// Package reports 提供交易層的財務查詢：預算餘額、帳戶餘額、估值、未分配的錢與紀錄搜尋。
package reports

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

// Service 提供財務查詢。
type Service struct{ Pool *pgxpool.Pool }

// Excluded 是未計入結果的草稿筆數與金額。
type Excluded struct {
	DraftCount  int             `json:"draft_count"`
	DraftAmount decimal.Decimal `json:"draft_amount"`
}
