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

// BudgetBalancesResult 是預算餘額報表；Excluded 列出截止日以前、未計入的草稿。
type BudgetBalancesResult struct {
	AsOf     string          `json:"as_of"`
	Budgets  []BudgetBalance `json:"budgets"`
	Excluded Excluded        `json:"excluded"`
}

// budgetDraftsSQL 統計 occurred_on <= $1 的草稿事件中、未作廢的預算異動與支出明細。
// draft_count 為兩者的筆數合計；draft_amount 為確認後對預算餘額的帶正負號影響合計：
// 預算異動取其 amount，支出取 -amount（支出確認後會從預算扣款；退款為負數，故加回）。
// 支出是否真的對應到某個預算要到確認時才依規則決定，此處一律視為會扣款。
const budgetDraftsSQL = `
WITH d AS (
    SELECT be.amount AS effect
    FROM finance.budget_entries be JOIN core.events e ON e.id = be.event_id
    WHERE be.voided_at IS NULL AND e.status = 'draft' AND e.occurred_on <= $1::date
    UNION ALL
    SELECT -x.amount
    FROM finance.expense_lines x JOIN core.events e ON e.id = x.event_id
    WHERE x.voided_at IS NULL AND e.status = 'draft' AND e.occurred_on <= $1::date
)
SELECT count(*), coalesce(sum(effect), 0) FROM d`

// BudgetBalances 加總已確認、未作廢且 occurred_on <= asOf 的預算異動，依合併後的預算歸戶。
// 列出啟用中的預算，以及餘額不為 0 的已封存預算；已合併的預算併入其目標。
func (s *Service) BudgetBalances(ctx context.Context, uid uuid.UUID, asOf string) (BudgetBalancesResult, error) {
	if _, err := time.Parse("2006-01-02", asOf); err != nil {
		return BudgetBalancesResult{}, apperr.Invalid("as_of", "截止日期格式必須是 YYYY-MM-DD")
	}
	var out BudgetBalancesResult
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		out, err = budgetBalances(ctx, tx, asOf)
		return err
	})
	return out, err
}

// budgetBalances 在呼叫端的 RLS 交易內計算預算餘額；asOf 需已驗證。
func budgetBalances(ctx context.Context, tx pgx.Tx, asOf string) (BudgetBalancesResult, error) {
	out := BudgetBalancesResult{AsOf: asOf, Budgets: []BudgetBalance{}}
	rows, err := tx.Query(ctx, `
WITH s AS (
    SELECT finance.resolve_category(be.budget_id) AS id, sum(be.amount) AS total
    FROM finance.posted_budget_entries be
    WHERE be.occurred_on <= $1::date
    GROUP BY 1
)
SELECT c.id, c.name, coalesce(s.total, 0)
FROM finance.categories c
LEFT JOIN s ON s.id = c.id
WHERE c.kind = 'budget' AND c.merged_into IS NULL
  AND (c.status = 'active' OR coalesce(s.total, 0) <> 0)
ORDER BY c.name, c.id`, asOf)
	if err != nil {
		return out, err
	}
	bs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (BudgetBalance, error) {
		var b BudgetBalance
		err := r.Scan(&b.BudgetID, &b.Name, &b.Balance)
		return b, err
	})
	if err != nil {
		return out, err
	}
	out.Budgets = append(out.Budgets, bs...)
	err = tx.QueryRow(ctx, budgetDraftsSQL, asOf).Scan(&out.Excluded.DraftCount, &out.Excluded.DraftAmount)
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

// AccountBalancesResult 是帳戶最新餘額報表；Excluded 為未計入的草稿餘額快照筆數。
type AccountBalancesResult struct {
	Accounts []AccountBalance `json:"accounts"`
	Excluded struct {
		DraftCount int `json:"draft_count"`
	} `json:"excluded"`
}

// LatestAccountBalances 回傳每個啟用中帳戶（不含證券帳戶）的最新餘額與最後更新日期。
// 最新以事件發生日由新到舊判定，同日取確認時間較晚者。
func (s *Service) LatestAccountBalances(ctx context.Context, uid uuid.UUID) (AccountBalancesResult, error) {
	out := AccountBalancesResult{Accounts: []AccountBalance{}}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
SELECT a.id, a.name, a.type, a.currency, coalesce(l.amount, 0), coalesce(to_char(l.occurred_on, 'YYYY-MM-DD'), '')
FROM finance.accounts a
LEFT JOIN LATERAL (
    SELECT bs.amount, bs.occurred_on
    FROM finance.posted_balance_snapshots bs
    WHERE bs.account_id = a.id
    ORDER BY bs.occurred_on DESC, bs.confirmed_at DESC, bs.created_at DESC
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
			out.Accounts = append(out.Accounts, b)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
SELECT count(*) FROM finance.balance_snapshots bs JOIN core.events e ON e.id = bs.event_id
WHERE bs.voided_at IS NULL AND e.status = 'draft'`).Scan(&out.Excluded.DraftCount)
	})
	return out, err
}
