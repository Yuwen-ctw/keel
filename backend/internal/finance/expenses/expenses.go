// Package expenses 提供已入帳消費明細的查詢（篩選、搜尋、分頁與合計）。
package expenses

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/analytics"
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

// Service 提供消費紀錄查詢。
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

// Query 是消費紀錄的篩選條件。
type Query struct {
	From        string      // YYYY-MM-DD，選填，含
	To          string      // YYYY-MM-DD，選填，含
	CategoryIDs []uuid.UUID // 選填；含子分類與合併進來的舊分類
	Direct      bool        // 為 true 時不含子分類：只列分類解析後就是所選分類本身的明細
	Q           string      // 選填；比對 item、merchant、note，不分大小寫
	Limit       int         // 預設 100、上限 500
	// Sort 為 "" 或 "date"（日期新到舊）、"amount"（台幣換算金額高到低，缺匯率的排最後）。
	Sort         string
	Before       *Cursor       // 日期排序：上一頁最後一筆的游標
	BeforeAmount *AmountCursor // 金額排序：上一頁最後一筆的游標
	// Upcoming 為預排列（明天起的已確認與草稿明細）的納入方式；From、To 不作用在預排列，Q 與分類照常作用。
	// 只在第一頁、依日期排序時查詢。Only 時不查一般列表與合計，也完全忽略 From、To（不驗證）。
	Upcoming upcoming.Params
}

// AmountCursor 標示 (台幣金額 DESC NULLS LAST, occurred_on DESC, line id DESC) 排序中的位置；TWD 為 nil 代表缺匯率那一段。
type AmountCursor struct {
	TWD  *decimal.Decimal
	Date time.Time
	ID   uuid.UUID
}

// String 輸出 <台幣金額或 ->,<YYYY-MM-DD>,<uuid>。
func (c AmountCursor) String() string {
	amt := "-"
	if c.TWD != nil {
		amt = c.TWD.String()
	}
	return amt + "," + c.Date.Format(dateLayout) + "," + c.ID.String()
}

// ParseAmountCursor 解析 AmountCursor.String 輸出的游標；格式不正確回 invalid（field=before）。
func ParseAmountCursor(s string) (*AmountCursor, error) {
	bad := apperr.Invalid("before", "before 游標格式不正確")
	parts := strings.Split(s, ",")
	if len(parts) != 3 {
		return nil, bad
	}
	c := &AmountCursor{}
	if parts[0] != "-" {
		d, err := decimal.NewFromString(parts[0])
		if err != nil {
			return nil, bad
		}
		c.TWD = &d
	}
	d, err := time.Parse(dateLayout, parts[1])
	if err != nil {
		return nil, bad
	}
	u, err := uuid.Parse(parts[2])
	if err != nil {
		return nil, bad
	}
	c.Date, c.ID = d, u
	return c, nil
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

// Item 是一筆消費明細；分類為解析合併後的分類，ParentName 為其大類名稱（沒有則空字串）。
type Item struct {
	LineID   uuid.UUID       `json:"line_id"`
	EventID  uuid.UUID       `json:"event_id"`
	Date     string          `json:"date"`
	Amount   decimal.Decimal `json:"amount"`
	Currency string          `json:"currency"`
	// AmountTWD 為以當天（或之前最近一天）匯率換算的台幣金額；外幣缺匯率時為 null。
	AmountTWD        *decimal.Decimal `json:"amount_twd"`
	CategoryID       uuid.UUID        `json:"category_id"`
	CategoryName     string           `json:"category_name"`
	ParentName       string           `json:"parent_name"`
	Item             string           `json:"item"`
	Merchant         string           `json:"merchant"`
	Note             string           `json:"note"`
	SourceType       string           `json:"source_type"`
	TagIDs           []uuid.UUID      `json:"tag_ids"`            // 沒有標籤時為空陣列
	BudgetOverrideID *uuid.UUID       `json:"budget_override_id"` // 指定扣款的預算；沒有時為 null
	Status           string           `json:"status"`             // 所屬事件狀態：一般列一律 confirmed，預排列為 confirmed 或 draft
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

// el 為支出明細的別名：fxJoin 查當天或之前最近的匯率、twdAmount 為換算成台幣的金額（缺匯率為 NULL）。
var fxJoin, twdAmount = analytics.TWDAmountSQL("el")

// 明細與標籤的來源：一般列表用已入帳的 view；預排列含已確認與草稿（不含已捨棄、已作廢）。
// upcomingLines、upcomingTags 的條件除了草稿以外，要與 posted_expense_lines、posted_expense_line_tags
// 這兩個 view 一致（最新定義在 migrations/0026_multi_currency.sql）。
const (
	postedLines   = `finance.posted_expense_lines`
	postedTags    = `finance.posted_expense_line_tags`
	upcomingLines = `(SELECT x.*, e.occurred_on, e.status FROM finance.expense_lines x
     JOIN core.events e ON e.id = x.event_id
     WHERE e.status IN ('confirmed', 'draft') AND x.voided_at IS NULL)`
	upcomingTags = `(SELECT * FROM finance.expense_line_tags WHERE voided_at IS NULL)`
)

// baseSQLFrom 以 lines 為明細來源產生篩選 CTE。
// 與報表樞紐相同的分類比對：解析合併後的分類等於所選，或其大類等於所選（Direct 時只比對本身）。
func baseSQLFrom(lines string) string {
	return `
WITH f AS (
    SELECT finance.resolve_category(x) AS id FROM unnest($3::uuid[]) x
), l AS (
    SELECT el.id, el.event_id, el.amount, el.currency, el.item, el.merchant, el.note, el.occurred_on, el.budget_override_id,
           finance.resolve_category(el.category_id) AS rc, ` + twdAmount + ` AS twd
    FROM ` + lines + ` el
    ` + fxJoin + `
    WHERE ($1::text = '' OR el.occurred_on >= $1::date)
      AND ($2::text = '' OR el.occurred_on <= $2::date)
      AND ($4::text = '' OR el.item ILIKE $4 ESCAPE '\' OR el.merchant ILIKE $4 ESCAPE '\' OR el.note ILIKE $4 ESCAPE '\')
), m AS (
    SELECT l.*, c.name AS category_name, p.name AS parent_name
    FROM l
    JOIN finance.categories c ON c.id = l.rc
    LEFT JOIN finance.categories p ON p.id = finance.resolve_category(c.parent_id)
    WHERE cardinality($3::uuid[]) = 0 OR l.rc IN (SELECT id FROM f) OR (NOT $5::bool AND p.id IN (SELECT id FROM f))
)`
}

// listColsFrom 以 tags 為標籤來源產生列表欄位；狀態取自所屬事件。
func listColsFrom(tags string) string {
	return `
SELECT m.id, m.event_id, to_char(m.occurred_on, 'YYYY-MM-DD'), m.amount, m.currency, m.twd, m.rc, m.category_name,
       coalesce(m.parent_name, ''), m.item, m.merchant, m.note, coalesce(e.source_type, ''),
       m.budget_override_id,
       coalesce((SELECT array_agg(t.tag_id ORDER BY t.position) FROM ` + tags + ` t WHERE t.expense_line_id = m.id), '{}'::uuid[]),
       e.status
FROM m
JOIN core.events e ON e.id = m.event_id`
}

var baseSQL = baseSQLFrom(postedLines)

var totalsSQL = baseSQL + `
SELECT currency, count(*), sum(amount) FROM m
GROUP BY currency
ORDER BY currency <> 'TWD', currency`

const byDateOrder = `
ORDER BY m.occurred_on DESC, m.id DESC`

// listByDateSQL：$6、$7 為游標的日期與 ID（沒有游標時為 NULL），$8 為筆數。
var listByDateSQL = baseSQL + listColsFrom(postedTags) + `
WHERE ($6::date IS NULL OR (m.occurred_on, m.id) < ($6::date, $7::uuid))` + byDateOrder + `
LIMIT $8`

// upcomingSQL：$1、$2 為預排的日期下限與上限（上限空字串為不設），排序同 listByDateSQL，無游標，$6 為筆數。
var upcomingSQL = baseSQLFrom(upcomingLines) + listColsFrom(upcomingTags) + byDateOrder + `
LIMIT $6`

// listByAmountSQL：$6、$7 為游標的日期與 ID，$9 為游標的台幣金額（NULL 代表游標在缺匯率那一段）。
// 游標有金額時，下一頁是金額較小（或同額但日期、ID 較小）以及所有缺匯率的明細；游標在缺匯率段時只往後取缺匯率的明細。
var listByAmountSQL = baseSQL + listColsFrom(postedTags) + `
WHERE $6::date IS NULL
   OR ($9::numeric IS NOT NULL AND (m.twd IS NULL OR (m.twd, m.occurred_on, m.id) < ($9::numeric, $6::date, $7::uuid)))
   OR ($9::numeric IS NULL AND m.twd IS NULL AND (m.occurred_on, m.id) < ($6::date, $7::uuid))
ORDER BY m.twd DESC NULLS LAST, m.occurred_on DESC, m.id DESC
LIMIT $8`

// List 依條件列出已入帳且未作廢的消費明細（依 Sort 排序），並回傳符合條件的全部合計。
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
	sql, args := listByDateSQL, []any{}
	switch q.Sort {
	case "", "date":
		if q.Before != nil {
			bDate, bID = &q.Before.Date, q.Before.ID
		}
	case "amount":
		sql = listByAmountSQL
		var bTWD *decimal.Decimal
		if q.BeforeAmount != nil {
			bDate, bID, bTWD = &q.BeforeAmount.Date, q.BeforeAmount.ID, q.BeforeAmount.TWD
		}
		args = append(args, bTWD)
	default:
		return Result{}, apperr.Invalid("sort", "sort 必須是 date 或 amount")
	}
	args = append([]any{q.From, q.To, cats, pattern, q.Direct, bDate, bID, q.Limit + 1}, args...)
	res := Result{Items: []Item{}, Totals: Totals{ByCurrency: []CurrencyAmount{}}}
	// 預排列只在第一頁、依日期排序時附上
	withUpcoming := q.Upcoming.Mode != upcoming.Off && q.Before == nil && q.Sort != "amount"
	upFrom, upTo, upEmpty := q.Upcoming.Bounds(clock.TodayTaipei(s.now()))
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if q.Upcoming.Mode != upcoming.Only {
			if err := scanTotals(ctx, tx, &res.Totals, q.From, q.To, cats, pattern, q.Direct); err != nil {
				return err
			}
			if err := scanItems(ctx, tx, &res.Items, sql, args...); err != nil {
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
		return scanItems(ctx, tx, res.Upcoming, upcomingSQL, upFrom, upTo, cats, pattern, q.Direct, maxLimit)
	})
	if err != nil {
		return Result{}, err
	}
	if len(res.Items) > q.Limit {
		res.Items = res.Items[:q.Limit]
		last := res.Items[q.Limit-1]
		d, _ := time.Parse(dateLayout, last.Date)
		if q.Sort == "amount" {
			res.Next = AmountCursor{TWD: last.AmountTWD, Date: d, ID: last.LineID}.String()
		} else {
			res.Next = Cursor{Date: d, ID: last.LineID}.String()
		}
	}
	return res, nil
}

// scanItems 執行列表查詢（欄位依 listColsFrom）並把結果附加到 items。
func scanItems(ctx context.Context, tx pgx.Tx, items *[]Item, sql string, args ...any) error {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.LineID, &it.EventID, &it.Date, &it.Amount, &it.Currency, &it.AmountTWD, &it.CategoryID, &it.CategoryName,
			&it.ParentName, &it.Item, &it.Merchant, &it.Note, &it.SourceType, &it.BudgetOverrideID, &it.TagIDs, &it.Status); err != nil {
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
