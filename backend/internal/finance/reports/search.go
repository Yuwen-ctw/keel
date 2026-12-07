package reports

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/limits"
)

const (
	searchMaxDays    = 366
	searchMaxKeyword = 50
	searchDefLimit   = 20
	searchMaxLimit   = limits.SearchRecords
)

var searchTypes = map[string]bool{"expense": true, "income": true, "transfer": true}

// SearchQuery 是既有紀錄的搜尋條件；用來比對某筆帳是否已經記過。
type SearchQuery struct {
	From      string           `json:"from"` // 必填，含頭尾最多 366 天
	To        string           `json:"to"`
	MinAmount *decimal.Decimal `json:"min_amount"` // 與金額（含正負號）比較
	MaxAmount *decimal.Decimal `json:"max_amount"`
	Keyword   string           `json:"keyword"` // 比對店家、品項、備註（不分大小寫，最多 50 字）
	Types     []string         `json:"types"`   // expense|income|transfer，空為全部
	// IncludeDrafts 為 true 時另列出草稿中的明細（Status 為 draft）。
	IncludeDrafts bool `json:"include_drafts"`
	Limit         int  `json:"limit"` // 預設 20、上限見 limits.SearchRecords
}

// SearchHit 是一筆符合條件的明細。轉帳的 Amount、Currency 為轉出端，AccountName 為「轉出 → 轉入」。
type SearchHit struct {
	EventID      uuid.UUID       `json:"event_id"`
	LineID       uuid.UUID       `json:"line_id"`
	Type         string          `json:"type"`   // expense|income|transfer
	Status       string          `json:"status"` // confirmed|draft
	OccurredOn   string          `json:"occurred_on"`
	Amount       decimal.Decimal `json:"amount"`
	Currency     string          `json:"currency"`
	Merchant     string          `json:"merchant"`
	Item         string          `json:"item"`
	Note         string          `json:"note"`
	CategoryName string          `json:"category_name"`
	AccountName  string          `json:"account_name"`
}

func validateSearch(q SearchQuery) (SearchQuery, error) {
	from, err := validDate("from", q.From)
	if err != nil {
		return q, err
	}
	to, err := validDate("to", q.To)
	if err != nil {
		return q, err
	}
	if from.After(to) {
		return q, apperr.Invalid("from", "起始日期不得晚於結束日期")
	}
	if int(to.Sub(from).Hours()/24)+1 > searchMaxDays {
		return q, apperr.Invalid("to", fmt.Sprintf("搜尋期間最多 %d 天", searchMaxDays))
	}
	if q.MinAmount != nil && q.MaxAmount != nil && q.MinAmount.GreaterThan(*q.MaxAmount) {
		return q, apperr.Invalid("min_amount", "金額下限不得大於上限")
	}
	q.Keyword = strings.TrimSpace(q.Keyword)
	if utf8.RuneCountInString(q.Keyword) > searchMaxKeyword {
		return q, apperr.Invalid("keyword", fmt.Sprintf("關鍵字最多 %d 字", searchMaxKeyword))
	}
	for _, t := range q.Types {
		if !searchTypes[t] {
			return q, apperr.Invalid("types", fmt.Sprintf("不支援的類型「%s」，只能是 expense、income 或 transfer", t))
		}
	}
	if len(q.Types) == 0 {
		q.Types = []string{"expense", "income", "transfer"}
	}
	switch {
	case q.Limit == 0:
		q.Limit = searchDefLimit
	case q.Limit < 0 || q.Limit > searchMaxLimit:
		return q, apperr.Invalid("limit", fmt.Sprintf("筆數必須介於 1 到 %d", searchMaxLimit))
	}
	return q, nil
}

// 已入帳明細走 finance.posted_* view；$3 為 true 時另併入草稿事件中未作廢的明細。
// 支出與收入帶各自的幣別；金額範圍以原幣比對，不換算。
// 分類名稱取合併後的分類。matched 為符合所有條件的明細，明細清單與合計共用。
const searchMatchedSQL = `
WITH ex AS (
    SELECT x.id, x.event_id, x.amount, x.currency, x.merchant, x.item, x.note, x.category_id, x.occurred_on, x.created_at, 'confirmed' AS status
    FROM finance.posted_expense_lines x
    UNION ALL
    SELECT x.id, x.event_id, x.amount, x.currency, x.merchant, x.item, x.note, x.category_id, e.occurred_on, x.created_at, 'draft'
    FROM finance.expense_lines x JOIN core.events e ON e.id = x.event_id
    WHERE $3::bool AND e.status = 'draft' AND x.voided_at IS NULL
), inc AS (
    SELECT x.id, x.event_id, x.amount, x.currency, x.note, x.category_id, x.account_id, x.occurred_on, x.created_at, 'confirmed' AS status
    FROM finance.posted_income_lines x
    UNION ALL
    SELECT x.id, x.event_id, x.amount, x.currency, x.note, x.category_id, x.account_id, e.occurred_on, x.created_at, 'draft'
    FROM finance.income_lines x JOIN core.events e ON e.id = x.event_id
    WHERE $3::bool AND e.status = 'draft' AND x.voided_at IS NULL
), tr AS (
    SELECT x.id, x.event_id, x.amount_from, x.note, x.from_account_id, x.to_account_id, x.occurred_on, x.created_at, 'confirmed' AS status
    FROM finance.posted_transfers x
    UNION ALL
    SELECT x.id, x.event_id, x.amount_from, x.note, x.from_account_id, x.to_account_id, e.occurred_on, x.created_at, 'draft'
    FROM finance.transfers x JOIN core.events e ON e.id = x.event_id
    WHERE $3::bool AND e.status = 'draft' AND x.voided_at IS NULL
), hits AS (
    SELECT l.event_id, l.id AS line_id, 'expense' AS type, l.status, l.occurred_on, l.amount, l.currency,
           l.merchant, l.item, l.note, coalesce(c.name, '') AS category_name, '' AS account_name, l.created_at
    FROM ex l
    LEFT JOIN finance.categories c ON c.id = finance.resolve_category(l.category_id)
    WHERE 'expense' = ANY($4::text[]) AND l.occurred_on BETWEEN $1::date AND $2::date
    UNION ALL
    SELECT l.event_id, l.id, 'income', l.status, l.occurred_on, l.amount, l.currency,
           '', '', l.note, coalesce(c.name, ''), coalesce(a.name, ''), l.created_at
    FROM inc l
    LEFT JOIN finance.categories c ON c.id = finance.resolve_category(l.category_id)
    LEFT JOIN finance.accounts a ON a.id = l.account_id
    WHERE 'income' = ANY($4::text[]) AND l.occurred_on BETWEEN $1::date AND $2::date
    UNION ALL
    SELECT l.event_id, l.id, 'transfer', l.status, l.occurred_on, l.amount_from, fa.currency,
           '', '', l.note, '', fa.name || ' → ' || ta.name, l.created_at
    FROM tr l
    JOIN finance.accounts fa ON fa.id = l.from_account_id
    JOIN finance.accounts ta ON ta.id = l.to_account_id
    WHERE 'transfer' = ANY($4::text[]) AND l.occurred_on BETWEEN $1::date AND $2::date
), matched AS (
    SELECT * FROM hits
    WHERE ($5::numeric IS NULL OR amount >= $5::numeric)
      AND ($6::numeric IS NULL OR amount <= $6::numeric)
      AND ($7::text = '' OR merchant ILIKE $7 ESCAPE '\' OR item ILIKE $7 ESCAPE '\' OR note ILIKE $7 ESCAPE '\')
)`

const searchSQL = searchMatchedSQL + `
SELECT event_id, line_id, type, status, to_char(occurred_on, 'YYYY-MM-DD'), amount, currency,
       merchant, item, note, category_name, account_name
FROM matched
ORDER BY occurred_on DESC, created_at DESC, line_id DESC
LIMIT $8`

const searchTotalsSQL = searchMatchedSQL + `
SELECT type, status, currency, count(*), sum(amount)
FROM matched
GROUP BY type, status, currency
ORDER BY type, status, currency`

// Search 依日期區間、金額、關鍵字與類型搜尋支出、收入與轉帳明細，依日期由新到舊排列。
func (s *Service) Search(ctx context.Context, uid uuid.UUID, q SearchQuery) ([]SearchHit, error) {
	q, err := validateSearch(q)
	if err != nil {
		return nil, err
	}
	out := []SearchHit{}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, searchSQL, q.From, q.To, q.IncludeDrafts, q.Types,
			q.MinAmount, q.MaxAmount, db.LikeContains(q.Keyword), q.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h SearchHit
			if err := rows.Scan(&h.EventID, &h.LineID, &h.Type, &h.Status, &h.OccurredOn, &h.Amount, &h.Currency,
				&h.Merchant, &h.Item, &h.Note, &h.CategoryName, &h.AccountName); err != nil {
				return err
			}
			out = append(out, h)
		}
		return rows.Err()
	})
	return out, err
}

// SearchTotal 是符合搜尋條件的明細依類型、狀態、幣別分組的筆數與原幣金額合計。
type SearchTotal struct {
	Type     string          `json:"type"`
	Status   string          `json:"status"`
	Currency string          `json:"currency"`
	Count    int             `json:"count"`
	Amount   decimal.Decimal `json:"amount"`
}

// SearchTotals 以與 Search 相同的條件彙總所有符合的明細（不受 Limit 限制），依類型、狀態、幣別排序。
func (s *Service) SearchTotals(ctx context.Context, uid uuid.UUID, q SearchQuery) ([]SearchTotal, error) {
	q, err := validateSearch(q)
	if err != nil {
		return nil, err
	}
	out := []SearchTotal{}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, searchTotalsSQL, q.From, q.To, q.IncludeDrafts, q.Types,
			q.MinAmount, q.MaxAmount, db.LikeContains(q.Keyword))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t SearchTotal
			if err := rows.Scan(&t.Type, &t.Status, &t.Currency, &t.Count, &t.Amount); err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	return out, err
}
