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
	BudgetID  uuid.UUID       `json:"budget_id"`
	Name      string          `json:"name"`
	Currency  string          `json:"currency"`
	Balance   decimal.Decimal `json:"balance"`
	PeriodIn  decimal.Decimal `json:"period_in"`  // 期間內已入帳 amount>0 合計
	PeriodOut decimal.Decimal `json:"period_out"` // 期間內 amount<0 的絕對值合計
}

// BudgetBalancesResult 是預算餘額報表；Excluded 列出截止日以前、未計入的草稿。
type BudgetBalancesResult struct {
	AsOf     string          `json:"as_of"`
	From     string          `json:"from"` // 期間首日
	To       string          `json:"to"`   // 期間末日；今年為 as_of 與年底較早者
	Budgets  []BudgetBalance `json:"budgets"`
	Excluded Excluded        `json:"excluded"`
}

// budgetDraftsSQL 統計 occurred_on <= $1 的草稿事件中、未作廢的預算異動與支出明細，依幣別分列。
// draft_count 為兩者的筆數合計；amount 為確認後對預算餘額的帶正負號影響合計：
// 預算異動取其 amount（幣別為該預算的幣別），支出取 -amount（幣別為支出幣別；支出確認後會從預算扣款，退款為負數，故加回）。
// 支出是否真的對應到某個預算要到確認時才依規則決定，此處一律視為會扣款。
const budgetDraftsSQL = `
WITH d AS (
    SELECT c.currency, be.amount AS effect
    FROM finance.budget_entries be
    JOIN core.events e ON e.id = be.event_id
    JOIN finance.categories c ON c.id = be.budget_id
    WHERE be.voided_at IS NULL AND e.status = 'draft' AND e.occurred_on <= $1::date
    UNION ALL
    SELECT x.currency, -x.amount
    FROM finance.expense_lines x JOIN core.events e ON e.id = x.event_id
    WHERE x.voided_at IS NULL AND e.status = 'draft' AND e.occurred_on <= $1::date
)
SELECT currency, count(*), sum(effect) FROM d GROUP BY currency
ORDER BY (currency <> 'TWD'), currency`

// BudgetBalances 加總已確認、未作廢且 occurred_on <= asOf 的預算異動，依合併後的預算歸戶。
// 列出啟用中的預算，以及餘額不為 0 的已封存預算；已合併的預算併入其目標。
func (s *Service) BudgetBalances(ctx context.Context, uid uuid.UUID, asOf string) (BudgetBalancesResult, error) {
	return s.BudgetBalancesPeriod(ctx, uid, asOf, "", "")
}

// BudgetBalancesPeriod 同 BudgetBalances，並附期間的收支：year（YYYY）為該年，month（YYYY-MM）為該月，
// 兩者皆空為 asOf 所在月；兩者同時給為錯誤。餘額一律為 asOf 當天。
func (s *Service) BudgetBalancesPeriod(ctx context.Context, uid uuid.UUID, asOf, month, year string) (BudgetBalancesResult, error) {
	if _, err := time.Parse("2006-01-02", asOf); err != nil {
		return BudgetBalancesResult{}, apperr.Invalid("as_of", "截止日期格式必須是 YYYY-MM-DD")
	}
	var from, to string
	var err error
	if year != "" {
		from, to, err = yearRange(asOf, month, year)
		if err != nil {
			return BudgetBalancesResult{}, err
		}
	} else {
		from, to, err = monthRange(asOf, month)
		if err != nil {
			return BudgetBalancesResult{}, err
		}
		// 實際計入的末日不超過截止日；月份晚於截止日時維持月底，避免 to 早於 from
		if from <= asOf && to > asOf {
			to = asOf
		}
	}
	var out BudgetBalancesResult
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		out, err = budgetBalances(ctx, tx, asOf, from, to)
		out.From, out.To = from, to
		return err
	})
	return out, err
}

// budgetBalances 在呼叫端的 RLS 交易內計算預算餘額；asOf 需已驗證。
func budgetBalances(ctx context.Context, tx pgx.Tx, asOf, monthFrom, monthTo string) (BudgetBalancesResult, error) {
	out := BudgetBalancesResult{AsOf: asOf, Budgets: []BudgetBalance{}}
	rows, err := tx.Query(ctx, `
WITH s AS (
    SELECT finance.resolve_category(be.budget_id) AS id, sum(be.amount) AS total
    FROM finance.posted_budget_entries be
    WHERE be.occurred_on <= $1::date
    GROUP BY 1
),
m AS (
    SELECT finance.resolve_category(be.budget_id) AS id,
           coalesce(sum(be.amount) FILTER (WHERE be.amount > 0), 0) AS m_in,
           coalesce(-sum(be.amount) FILTER (WHERE be.amount < 0), 0) AS m_out
    FROM finance.posted_budget_entries be
    WHERE be.occurred_on BETWEEN $2::date AND LEAST($3::date, $1::date)
    GROUP BY 1
)
SELECT c.id, c.name, c.currency, coalesce(s.total, 0), coalesce(m.m_in, 0), coalesce(m.m_out, 0)
FROM finance.categories c
LEFT JOIN s ON s.id = c.id
LEFT JOIN m ON m.id = c.id
LEFT JOIN finance.categories par ON par.id = c.parent_id
WHERE c.kind = 'budget' AND c.merged_into IS NULL
  AND (c.status = 'active' OR coalesce(s.total, 0) <> 0)
-- 依分類自訂順序的樹狀排列：上層依其順序，子預算緊接在上層之後
ORDER BY coalesce(par.sort_order, c.sort_order), coalesce(par.created_at, c.created_at), coalesce(par.id, c.id),
         c.parent_id IS NOT NULL, c.sort_order, c.created_at, c.id`, asOf, monthFrom, monthTo)
	if err != nil {
		return out, err
	}
	bs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (BudgetBalance, error) {
		var b BudgetBalance
		err := r.Scan(&b.BudgetID, &b.Name, &b.Currency, &b.Balance, &b.PeriodIn, &b.PeriodOut)
		return b, err
	})
	if err != nil {
		return out, err
	}
	out.Budgets = append(out.Budgets, bs...)
	out.Excluded.DraftAmounts = []CurrencyAmount{}
	drows, err := tx.Query(ctx, budgetDraftsSQL, asOf)
	if err != nil {
		return out, err
	}
	defer drows.Close()
	for drows.Next() {
		var ca CurrencyAmount
		var n int
		if err := drows.Scan(&ca.Currency, &n, &ca.Amount); err != nil {
			return out, err
		}
		out.Excluded.DraftCount += n
		out.Excluded.DraftAmounts = append(out.Excluded.DraftAmounts, ca)
	}
	return out, drows.Err()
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
ORDER BY `+accounts.OrderSQL("a"))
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

// monthRange 回傳 month（YYYY-MM；空字串取 asOf 所在月）的首尾日期。
func monthRange(asOf, month string) (from, to string, err error) {
	var start time.Time
	if month == "" {
		t, err := time.Parse("2006-01-02", asOf)
		if err != nil {
			return "", "", apperr.Invalid("as_of", "截止日期格式必須是 YYYY-MM-DD")
		}
		start = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	} else {
		t, err := time.Parse("2006-01", month)
		if err != nil {
			return "", "", apperr.Invalid("month", "月份格式必須是 YYYY-MM")
		}
		start = t
	}
	return start.Format("2006-01-02"), start.AddDate(0, 1, -1).Format("2006-01-02"), nil
}

// yearRange 回傳 year（YYYY）的首尾日期；今年（asOf 所在年）的末日為 asOf。
// year 不可與 month 並用，也不可晚於 asOf 所在年。
func yearRange(asOf, month, year string) (from, to string, err error) {
	if month != "" {
		return "", "", apperr.Invalid("year", "year 與 month 不能同時指定")
	}
	t, err := time.Parse("2006-01-02", asOf)
	if err != nil {
		return "", "", apperr.Invalid("as_of", "截止日期格式必須是 YYYY-MM-DD")
	}
	y, err := time.Parse("2006", year)
	if err != nil || y.Year() > t.Year() {
		return "", "", apperr.Invalid("year", "年份必須是不晚於截止日所在年的 YYYY")
	}
	to = time.Date(y.Year(), 12, 31, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	if y.Year() == t.Year() {
		to = asOf
	}
	return y.Format("2006-01-02"), to, nil
}
