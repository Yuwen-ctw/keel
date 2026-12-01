// Package incomes 提供已入帳收入明細的查詢（篩選、搜尋、分頁與合計）。
package incomes

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
	"keel/internal/platform/upcoming"
)

const (
	dateLayout = "2006-01-02"
	defLimit   = 100
	maxLimit   = 500
)

// Service 提供收入紀錄查詢。
type Service struct {
	Pool *pgxpool.Pool
	// Now 回傳目前時間，用來決定預排列的起始日（台北時間的明天）；nil 時使用 time.Now。
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Query 是收入紀錄的篩選條件。
type Query struct {
	From        string      // YYYY-MM-DD，選填，含
	To          string      // YYYY-MM-DD，選填，含
	CategoryIDs []uuid.UUID // 選填；含子分類與合併進來的舊分類
	Q           string      // 選填；比對備註，不分大小寫
	Limit       int         // 預設 100、上限 500
	Before      *Cursor     // 上一頁最後一筆的游標
	// Upcoming 為預排列（明天起的已確認與草稿明細）的納入方式；From、To 不作用在預排列，Q 與分類照常作用。
	// 只在第一頁查詢。Only 時不查一般列表與合計，也完全忽略 From、To（不驗證）。
	Upcoming upcoming.Params
}

// Cursor 標示 (occurred_on DESC, line id DESC) 排序中的位置；下一頁取排在它之後的明細。
type Cursor struct {
	Date time.Time
	ID   uuid.UUID
}

// String 輸出 <YYYY-MM-DD>,<uuid>。
func (c Cursor) String() string { return c.Date.Format(dateLayout) + "," + c.ID.String() }

// ParseCursor 解析 String 輸出的游標；格式不正確回 invalid（field=before）。
func ParseCursor(s string) (*Cursor, error) {
	bad := apperr.Invalid("before", "before 游標格式不正確")
	ds, id, ok := strings.Cut(s, ",")
	if !ok {
		return nil, bad
	}
	d, err := time.Parse(dateLayout, ds)
	if err != nil {
		return nil, bad
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return nil, bad
	}
	return &Cursor{Date: d, ID: u}, nil
}

// Item 是一筆收入明細；分類為解析合併後的分類。帳戶名稱沒有時為空字串：
// AccountName 是入帳帳戶，BasketAccountName 是配息來自的證券帳戶。
type Item struct {
	LineID            uuid.UUID       `json:"line_id"`
	EventID           uuid.UUID       `json:"event_id"`
	Date              string          `json:"date"`
	Amount            decimal.Decimal `json:"amount"`
	Currency          string          `json:"currency"`
	CategoryID        uuid.UUID       `json:"category_id"`
	CategoryName      string          `json:"category_name"`
	ParentName        string          `json:"parent_name"`
	AccountName       string          `json:"account_name"`
	BasketAccountName string          `json:"basket_account_name"`
	Note              string          `json:"note"`
	SourceType        string          `json:"source_type"`
	AccountID         *uuid.UUID      `json:"account_id"`        // 入帳帳戶；沒有時為 null
	BasketAccountID   *uuid.UUID      `json:"basket_account_id"` // 配息來源的證券帳戶；沒有時為 null
	Status            string          `json:"status"`            // 所屬事件狀態：一般列一律 confirmed，預排列為 confirmed 或 draft
}

// CurrencyAmount 是單一幣別的合計。
type CurrencyAmount struct {
	Currency string          `json:"currency"`
	Amount   decimal.Decimal `json:"amount"`
}

// Totals 是篩選結果的全部合計，不受 limit 影響；金額依幣別分列、不跨幣別相加，
// 台幣在前、其餘依代號排序，只列出現的幣別。
type Totals struct {
	Count      int              `json:"count"`
	ByCurrency []CurrencyAmount `json:"by_currency"`
}

// Result 是查詢結果；Next 為空代表沒有更多。
// Upcoming 為預排列（日期新到舊，最多 500 筆，不計入 Totals）；有查詢時一定非 nil（空時為 []），未查詢時省略。
type Result struct {
	Items    []Item  `json:"items"`
	Next     string  `json:"next"`
	Totals   Totals  `json:"totals"`
	Upcoming *[]Item `json:"upcoming,omitempty"`
}

func validDate(field, v string) error {
	if v == "" {
		return nil
	}
	if _, err := time.Parse(dateLayout, v); err != nil {
		return apperr.Invalid(field, "日期格式必須是 YYYY-MM-DD")
	}
	return nil
}

// likePattern 把關鍵字轉成 ILIKE 的部分比對樣式，% _ \ 視為一般字元。
func likePattern(kw string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(kw) + "%"
}

// 明細來源：一般列表用已入帳的 view；預排列含已確認與草稿（不含已捨棄、已作廢）。
// upcomingLines 的條件除了草稿以外，要與 posted_income_lines 這個 view 一致（最新定義在 migrations/0026_multi_currency.sql）。
const (
	postedLines   = `finance.posted_income_lines`
	upcomingLines = `(SELECT x.*, e.occurred_on, e.status FROM finance.income_lines x
     JOIN core.events e ON e.id = x.event_id
     WHERE e.status IN ('confirmed', 'draft') AND x.voided_at IS NULL)`
)

// baseSQLFrom 以 lines 為明細來源產生篩選 CTE。
// 分類比對與消費紀錄相同：解析合併後的分類等於所選，或其大類等於所選。
func baseSQLFrom(lines string) string {
	return `
WITH f AS (
    SELECT finance.resolve_category(x) AS id FROM unnest($3::uuid[]) x
), l AS (
    SELECT il.id, il.event_id, il.amount, il.currency, il.note, il.occurred_on, il.account_id, il.basket_account_id,
           finance.resolve_category(il.category_id) AS rc
    FROM ` + lines + ` il
    WHERE ($1::text = '' OR il.occurred_on >= $1::date)
      AND ($2::text = '' OR il.occurred_on <= $2::date)
      AND ($4::text = '' OR il.note ILIKE $4 ESCAPE '\')
), m AS (
    SELECT l.*, c.name AS category_name, p.name AS parent_name
    FROM l
    JOIN finance.categories c ON c.id = l.rc
    LEFT JOIN finance.categories p ON p.id = finance.resolve_category(c.parent_id)
    WHERE cardinality($3::uuid[]) = 0 OR l.rc IN (SELECT id FROM f) OR p.id IN (SELECT id FROM f)
)`
}

var baseSQL = baseSQLFrom(postedLines)

var totalsSQL = baseSQL + `
SELECT currency, count(*), sum(amount) FROM m
GROUP BY currency
ORDER BY currency <> 'TWD', currency`

// listCols 為列表欄位；狀態取自所屬事件。
const listCols = `
SELECT m.id, m.event_id, to_char(m.occurred_on, 'YYYY-MM-DD'), m.amount, m.currency, m.rc, m.category_name,
       coalesce(m.parent_name, ''), coalesce(a.name, ''), coalesce(b.name, ''), m.note, coalesce(e.source_type, ''),
       m.account_id, m.basket_account_id, e.status
FROM m
JOIN core.events e ON e.id = m.event_id
LEFT JOIN finance.accounts a ON a.id = m.account_id
LEFT JOIN finance.accounts b ON b.id = m.basket_account_id`

const byDateOrder = `
ORDER BY m.occurred_on DESC, m.id DESC`

// listSQL：$5、$6 為游標的日期與 ID（沒有游標時為 NULL），$7 為筆數。
var listSQL = baseSQL + listCols + `
WHERE ($5::date IS NULL OR (m.occurred_on, m.id) < ($5::date, $6::uuid))` + byDateOrder + `
LIMIT $7`

// upcomingSQL：$1、$2 為預排的日期下限與上限（上限空字串為不設），排序同 listSQL，無游標，$5 為筆數。
var upcomingSQL = baseSQLFrom(upcomingLines) + listCols + byDateOrder + `
LIMIT $5`

// List 依條件列出已入帳且未作廢的收入明細（日期由新到舊），並回傳符合條件的全部合計。
func (s *Service) List(ctx context.Context, uid uuid.UUID, q Query) (Result, error) {
	if q.Upcoming.Mode == upcoming.Only {
		// 只查預排列，From、To 完全不作用
		q.From, q.To = "", ""
	}
	if err := validDate("from", q.From); err != nil {
		return Result{}, err
	}
	if err := validDate("to", q.To); err != nil {
		return Result{}, err
	}
	if q.From != "" && q.To != "" && q.From > q.To {
		return Result{}, apperr.Invalid("from", "起始日期不得晚於結束日期")
	}
	switch {
	case q.Limit == 0:
		q.Limit = defLimit
	case q.Limit < 0 || q.Limit > maxLimit:
		return Result{}, apperr.Invalid("limit", "limit 必須介於 1 到 500")
	}
	cats := q.CategoryIDs
	if cats == nil {
		cats = []uuid.UUID{}
	}
	pattern := ""
	if kw := strings.TrimSpace(q.Q); kw != "" {
		pattern = likePattern(kw)
	}
	var bDate *time.Time
	var bID uuid.UUID
	if q.Before != nil {
		bDate, bID = &q.Before.Date, q.Before.ID
	}
	res := Result{Items: []Item{}, Totals: Totals{ByCurrency: []CurrencyAmount{}}}
	// 預排列只在第一頁附上
	withUpcoming := q.Upcoming.Mode != upcoming.Off && q.Before == nil
	upFrom, upTo, upEmpty := q.Upcoming.Bounds(clock.TodayTaipei(s.now()))
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if q.Upcoming.Mode != upcoming.Only {
			if err := scanTotals(ctx, tx, &res.Totals, q.From, q.To, cats, pattern); err != nil {
				return err
			}
			if err := scanItems(ctx, tx, &res.Items, listSQL, q.From, q.To, cats, pattern, bDate, bID, q.Limit+1); err != nil {
				return err
			}
		}
		if !withUpcoming {
			return nil
		}
		up := []Item{}
		res.Upcoming = &up
		if upEmpty {
			return nil
		}
		return scanItems(ctx, tx, res.Upcoming, upcomingSQL, upFrom, upTo, cats, pattern, maxLimit)
	})
	if err != nil {
		return Result{}, err
	}
	if len(res.Items) > q.Limit {
		res.Items = res.Items[:q.Limit]
		last := res.Items[q.Limit-1]
		d, _ := time.Parse(dateLayout, last.Date)
		res.Next = Cursor{Date: d, ID: last.LineID}.String()
	}
	return res, nil
}

// scanItems 執行列表查詢（欄位依 listCols）並把結果附加到 items。
func scanItems(ctx context.Context, tx pgx.Tx, items *[]Item, sql string, args ...any) error {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.LineID, &it.EventID, &it.Date, &it.Amount, &it.Currency, &it.CategoryID, &it.CategoryName,
			&it.ParentName, &it.AccountName, &it.BasketAccountName, &it.Note, &it.SourceType, &it.AccountID, &it.BasketAccountID, &it.Status); err != nil {
			return err
		}
		*items = append(*items, it)
	}
	return rows.Err()
}

// scanTotals 讀取依幣別分列的合計，筆數為各幣別筆數之和。
func scanTotals(ctx context.Context, tx pgx.Tx, t *Totals, args ...any) error {
	rows, err := tx.Query(ctx, totalsSQL, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ca CurrencyAmount
		var n int
		if err := rows.Scan(&ca.Currency, &n, &ca.Amount); err != nil {
			return err
		}
		t.Count += n
		t.ByCurrency = append(t.ByCurrency, ca)
	}
	return rows.Err()
}
