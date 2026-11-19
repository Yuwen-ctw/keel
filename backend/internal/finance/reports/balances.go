package reports

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// BudgetBalance 是單一預算的餘額。
type BudgetBalance struct {
	BudgetID uuid.UUID       `json:"budget_id"`
	Name     string          `json:"name"`
	Balance  decimal.Decimal `json:"balance"`
}

// BudgetBalances 加總已確認、未作廢且 occurred_on <= asOf 的預算異動，依合併後的預算歸戶。
// 列出啟用中的預算，以及餘額不為 0 的已封存預算；已合併的預算併入其目標。
func (s *Service) BudgetBalances(ctx context.Context, uid uuid.UUID, asOf string) ([]BudgetBalance, error) {
	if _, err := time.Parse("2006-01-02", asOf); err != nil {
		return nil, apperr.Invalid("as_of", "截止日期格式必須是 YYYY-MM-DD")
	}
	out := []BudgetBalance{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
WITH s AS (
    SELECT finance.resolve_category(be.budget_id) AS id, sum(be.amount) AS total
    FROM finance.budget_entries be
    JOIN core.events e ON e.id = be.event_id
    WHERE be.voided_at IS NULL AND e.status = 'confirmed' AND e.occurred_on <= $1::date
    GROUP BY 1
)
SELECT c.id, c.name, coalesce(s.total, 0)
FROM finance.categories c
LEFT JOIN s ON s.id = c.id
WHERE c.kind = 'budget' AND c.merged_into IS NULL
  AND (c.status = 'active' OR coalesce(s.total, 0) <> 0)
ORDER BY c.name, c.id`, asOf)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b BudgetBalance
			if err := rows.Scan(&b.BudgetID, &b.Name, &b.Balance); err != nil {
				return err
			}
			out = append(out, b)
		}
		return rows.Err()
	})
	return out, err
}

// AccountBalance 是帳戶最新一筆已確認的餘額快照。
type AccountBalance struct {
	AccountID uuid.UUID       `json:"account_id"`
	Name      string          `json:"name"`
	Type      accounts.Type   `json:"type"`
	Currency  string          `json:"currency"`
	Amount    decimal.Decimal `json:"amount"`
	AsOf      string          `json:"as_of"` // 最後更新日期；從未更新為空字串
}

// LatestAccountBalances 回傳每個啟用中帳戶（不含證券帳戶）的最新餘額與最後更新日期。
// 最新以事件發生日由新到舊判定，同日取確認時間較晚者。
func (s *Service) LatestAccountBalances(ctx context.Context, uid uuid.UUID) ([]AccountBalance, error) {
	out := []AccountBalance{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
SELECT a.id, a.name, a.type, a.currency, coalesce(l.amount, 0), coalesce(to_char(l.occurred_on, 'YYYY-MM-DD'), '')
FROM finance.accounts a
LEFT JOIN LATERAL (
    SELECT bs.amount, e.occurred_on
    FROM finance.balance_snapshots bs
    JOIN core.events e ON e.id = bs.event_id
    WHERE bs.account_id = a.id AND bs.voided_at IS NULL AND e.status = 'confirmed'
    ORDER BY e.occurred_on DESC, e.confirmed_at DESC, bs.created_at DESC
    LIMIT 1
) l ON true
WHERE a.status = 'active' AND a.type <> 'brokerage'
ORDER BY a.name, a.id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b AccountBalance
			if err := rows.Scan(&b.AccountID, &b.Name, &b.Type, &b.Currency, &b.Amount, &b.AsOf); err != nil {
				return err
			}
			out = append(out, b)
		}
		return rows.Err()
	})
	return out, err
}
