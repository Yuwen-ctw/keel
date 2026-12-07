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

// BatchFilter 是批次修改候選的篩選條件（目前只有已入帳支出）。條件皆選填、至少一項；日期區間不設上限。
type BatchFilter struct {
	CategoryIDs     []uuid.UUID      // 消費類型，任一符合
	IncludeChildren bool             // 為 true 時消費類型也比對子分類；預設只比對指定的分類本身
	TagIDs          []uuid.UUID      // 標籤，任一符合
	From, To        string           // YYYY-MM-DD，可只給一端
	Keyword         string           // 比對店家、品項、備註（同 search_records）
	MinAmount       *decimal.Decimal // 與金額（含正負號）比較，含端點
	MaxAmount       *decimal.Decimal
}

func validateBatchFilter(q BatchFilter) (BatchFilter, error) {
	q.Keyword = strings.TrimSpace(q.Keyword)
	if len(q.CategoryIDs) == 0 && len(q.TagIDs) == 0 && q.From == "" && q.To == "" && q.Keyword == "" &&
		q.MinAmount == nil && q.MaxAmount == nil {
		return q, apperr.Invalid("", "請至少指定一項條件（消費類型、標籤、日期、關鍵字或金額）")
	}
	if q.From != "" {
		if _, err := validDate("from", q.From); err != nil {
			return q, err
		}
	}
	if q.To != "" {
		if _, err := validDate("to", q.To); err != nil {
			return q, err
		}
	}
	if q.From != "" && q.To != "" && q.From > q.To {
		return q, apperr.Invalid("from", "起始日期不得晚於結束日期")
	}
	if q.MinAmount != nil && q.MaxAmount != nil && q.MinAmount.GreaterThan(*q.MaxAmount) {
		return q, apperr.Invalid("min_amount", "金額下限不得大於上限")
	}
	if utf8.RuneCountInString(q.Keyword) > searchMaxKeyword {
		return q, apperr.Invalid("keyword", fmt.Sprintf("關鍵字最多 %d 字", searchMaxKeyword))
	}
	return q, nil
}

// batchCandidatesSQL 列出符合條件的已入帳支出（未作廢、所屬事件已確認），發生日由新到舊、同日依明細 ID；
// 每列附上符合的總筆數，最多回傳清單成員上限加一列（只用來判斷是否超過）。分類與標籤都以合併後的分類比對。
const batchCandidatesSQL = `
WITH f AS (SELECT finance.resolve_category(x) AS id FROM unnest($1::uuid[]) x),
ft AS (SELECT finance.resolve_category(x) AS id FROM unnest($3::uuid[]) x)
SELECT l.id, count(*) OVER ()
FROM finance.posted_expense_lines l
JOIN finance.categories c ON c.id = finance.resolve_category(l.category_id)
WHERE (cardinality($1::uuid[]) = 0 OR c.id IN (SELECT id FROM f)
       OR ($2::bool AND finance.resolve_category(c.parent_id) IN (SELECT id FROM f)))
  AND (cardinality($3::uuid[]) = 0 OR EXISTS (
        SELECT 1 FROM finance.posted_expense_line_tags t
        WHERE t.expense_line_id = l.id AND finance.resolve_category(t.tag_id) IN (SELECT id FROM ft)))
  AND ($4::date IS NULL OR l.occurred_on >= $4::date)
  AND ($5::date IS NULL OR l.occurred_on <= $5::date)
  AND ($6::text = '' OR l.merchant ILIKE $6 ESCAPE '\' OR l.item ILIKE $6 ESCAPE '\' OR l.note ILIKE $6 ESCAPE '\')
  AND ($7::numeric IS NULL OR l.amount >= $7::numeric)
  AND ($8::numeric IS NULL OR l.amount <= $8::numeric)
ORDER BY l.occurred_on DESC, l.id
LIMIT $9`

// BatchCandidates 在呼叫端的交易中查出符合條件的已入帳支出 ID 與總筆數；
// 總筆數超過清單成員上限（limits.ListMembers）時 ids 為 nil，只回總筆數。
func BatchCandidates(ctx context.Context, tx pgx.Tx, q BatchFilter) (ids []uuid.UUID, total int, err error) {
	q, err = validateBatchFilter(q)
	if err != nil {
		return nil, 0, err
	}
	rows, err := tx.Query(ctx, batchCandidatesSQL, idsOrEmpty(q.CategoryIDs), q.IncludeChildren, idsOrEmpty(q.TagIDs),
		dateOrNull(q.From), dateOrNull(q.To), db.LikeContains(q.Keyword), q.MinAmount, q.MaxAmount, limits.ListMembers+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id, &total); err != nil {
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if total > limits.ListMembers {
		return nil, total, nil
	}
	return ids, total, nil
}

// ExpenseDetail 是批次修改候選表格的一列：明細目前的內容；分類為「上層/子分類」，標籤依順序列出名稱。
type ExpenseDetail struct {
	ID         uuid.UUID
	OccurredOn string
	Merchant   string
	Item       string
	Note       string
	Amount     decimal.Decimal
	Currency   string
	Category   string
	Tags       []string
}

const expenseDetailsSQL = `
SELECT l.id, to_char(e.occurred_on, 'YYYY-MM-DD'), l.merchant, l.item, l.note, l.amount, l.currency,
       coalesce(p.name || '/', '') || coalesce(c.name, ''),
       coalesce((SELECT array_agg(tc.name ORDER BY t.position, t.tag_id) FROM finance.expense_line_tags t
                 JOIN finance.categories tc ON tc.id = finance.resolve_category(t.tag_id)
                 WHERE t.expense_line_id = l.id AND t.voided_at IS NULL), '{}')
FROM finance.expense_lines l
JOIN core.events e ON e.id = l.event_id
LEFT JOIN finance.categories c ON c.id = finance.resolve_category(l.category_id)
LEFT JOIN finance.categories p ON p.id = finance.resolve_category(c.parent_id)
WHERE l.id = ANY($1)`

// ExpenseDetails 在呼叫端的交易中讀出多筆支出目前的內容；找不到的（已刪除）不在結果中。
func ExpenseDetails(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]ExpenseDetail, error) {
	rows, err := tx.Query(ctx, expenseDetailsSQL, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := make(map[uuid.UUID]ExpenseDetail, len(ids))
	for rows.Next() {
		var d ExpenseDetail
		if err := rows.Scan(&d.ID, &d.OccurredOn, &d.Merchant, &d.Item, &d.Note, &d.Amount, &d.Currency, &d.Category, &d.Tags); err != nil {
			return nil, err
		}
		byID[d.ID] = d
	}
	return byID, rows.Err()
}

// idsOrEmpty 讓 nil 以空陣列傳給 cardinality（nil 會成為 SQL NULL）。
func idsOrEmpty(ids []uuid.UUID) []uuid.UUID {
	if ids == nil {
		return []uuid.UUID{}
	}
	return ids
}

// dateOrNull 讓空字串以 SQL NULL 傳入（不限制該端）。
func dateOrNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
