package reports

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// BudgetRef 是信封明細的預算摘要；Currency 為預算幣別（異動金額皆以此幣別計），
// Balance 為截至今日的累計餘額，不受 from/to 影響。
type BudgetRef struct {
	ID       uuid.UUID       `json:"id"`
	Name     string          `json:"name"`
	Currency string          `json:"currency"`
	Balance  decimal.Decimal `json:"balance"`
}

// BudgetEntryExpense 是自動扣款所對應支出的摘要。
type BudgetEntryExpense struct {
	Item         string `json:"item"`
	Merchant     string `json:"merchant"`
	CategoryName string `json:"category_name"`
}

// BudgetEntryItem 是信封內的一筆異動；Expense 僅自動扣款列有值。
type BudgetEntryItem struct {
	EntryID      uuid.UUID           `json:"entry_id"`
	EventID      uuid.UUID           `json:"event_id"`
	Date         string              `json:"date"`
	Kind         string              `json:"kind"`
	Amount       decimal.Decimal     `json:"amount"`
	BalanceAfter decimal.Decimal     `json:"balance_after"`
	Note         string              `json:"note"`
	SourceType   string              `json:"source_type"`
	Expense      *BudgetEntryExpense `json:"expense"`
}

// BudgetEntriesResult 是單一預算的信封明細；Opening 為 from 前一天的累計。
type BudgetEntriesResult struct {
	Budget  BudgetRef         `json:"budget"`
	Opening decimal.Decimal   `json:"opening"`
	Items   []BudgetEntryItem `json:"items"`
}

func optionalDate(field, v string) error {
	if v == "" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return apperr.Invalid(field, "日期格式必須是 YYYY-MM-DD")
	}
	return nil
}

// BudgetEntries 回傳預算在 [from, to]（皆可省略）內的已入帳異動，由新到舊，
// 並附每列之後的累計餘額。被合併的子預算異動一併計入。
func (s *Service) BudgetEntries(ctx context.Context, uid, budgetID uuid.UUID, from, to string) (BudgetEntriesResult, error) {
	if err := optionalDate("from", from); err != nil {
		return BudgetEntriesResult{}, err
	}
	if err := optionalDate("to", to); err != nil {
		return BudgetEntriesResult{}, err
	}
	out := BudgetEntriesResult{Items: []BudgetEntryItem{}}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
SELECT c.id, c.name, coalesce(c.currency, 'TWD') FROM finance.categories c
WHERE c.id = finance.resolve_category($1) AND c.kind = 'budget'`, budgetID).Scan(&out.Budget.ID, &out.Budget.Name, &out.Budget.Currency)
		if err == pgx.ErrNoRows {
			return apperr.NotFound("找不到此預算")
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
SELECT coalesce(sum(amount), 0) FROM finance.posted_budget_entries
WHERE finance.resolve_category(budget_id) = $1`, out.Budget.ID).Scan(&out.Budget.Balance); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
SELECT coalesce(sum(amount), 0) FROM finance.posted_budget_entries
WHERE finance.resolve_category(budget_id) = $1 AND $2::date IS NOT NULL AND occurred_on < $2::date`, out.Budget.ID, nullDate(from)).Scan(&out.Opening); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
SELECT be.id, be.event_id, to_char(be.occurred_on, 'YYYY-MM-DD'), be.kind, be.amount, be.note,
       x.id IS NOT NULL, coalesce(x.item, ''), coalesce(x.merchant, ''), coalesce(ec.name, ''), coalesce(ev.source_type, '')
FROM finance.posted_budget_entries be
JOIN core.events ev ON ev.id = be.event_id
LEFT JOIN finance.expense_lines x ON x.id = be.expense_line_id
LEFT JOIN finance.categories ec ON ec.id = finance.resolve_category(x.category_id)
WHERE finance.resolve_category(be.budget_id) = $1
  AND ($2::date IS NULL OR be.occurred_on >= $2::date) AND ($3::date IS NULL OR be.occurred_on <= $3::date)
ORDER BY be.occurred_on, be.id`, out.Budget.ID, nullDate(from), nullDate(to))
		if err != nil {
			return err
		}
		defer rows.Close()
		running := out.Opening
		for rows.Next() {
			var it BudgetEntryItem
			var hasExp bool
			var exp BudgetEntryExpense
			if err := rows.Scan(&it.EntryID, &it.EventID, &it.Date, &it.Kind, &it.Amount, &it.Note,
				&hasExp, &exp.Item, &exp.Merchant, &exp.CategoryName, &it.SourceType); err != nil {
				return err
			}
			running = running.Add(it.Amount)
			it.BalanceAfter = running
			if hasExp {
				it.Expense = &exp
			}
			out.Items = append(out.Items, it)
		}
		return rows.Err()
	})
	if err != nil {
		return BudgetEntriesResult{}, err
	}
	slices.Reverse(out.Items)
	return out, nil
}

// nullDate 把空字串轉成 SQL NULL，供 $n::date 可省略的篩選使用。
func nullDate(v string) any {
	if v == "" {
		return nil
	}
	return v
}
