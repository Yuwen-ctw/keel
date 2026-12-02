// Package pivot 提供分析層的通用樞紐查詢：依期間、維度彙總已入帳支出。
package pivot

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/analytics"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// Service 提供樞紐查詢。
type Service struct{ Pool *pgxpool.Pool }

// Dim 是樞紐分析可用的維度。
type Dim string

const (
	DimYear        Dim = "year"
	DimMonth       Dim = "month"
	DimDay         Dim = "day"
	DimCategory    Dim = "category"
	DimSubcategory Dim = "subcategory"
	DimBudget      Dim = "budget"
)

// UnspecifiedSub 是 subcategory 維度中直接記在大類（沒有子分類）的列名。
const UnspecifiedSub = "(未細分)"

const (
	unspecifiedBudget = "(未對應預算)"
	keySep            = "\x1f"
	maxKeyword        = 50
)

// 維度對應的 SQL 運算式；c 為 resolve 後的分類、p 為其上層（也經 resolve）、b 為 resolve 後的預算。
var dimSQL = map[Dim]string{
	DimYear:        `to_char(l.occurred_on, 'YYYY')`,
	DimMonth:       `to_char(l.occurred_on, 'YYYY-MM')`,
	DimDay:         `to_char(l.occurred_on, 'YYYY-MM-DD')`,
	DimCategory:    `coalesce(p.name, c.name)`,
	DimSubcategory: `CASE WHEN p.id IS NULL THEN '` + UnspecifiedSub + `' ELSE c.name END`,
	DimBudget:      `coalesce(b.name, '` + unspecifiedBudget + `')`,
}

// dimSortSQL 是分類維度的自訂順序（finance.categories.sort_order），依序比較，形成樹狀順序：
// sort_order 只在同層內有意義，因此子分類、子預算先依上層順序（同順序時依上層建立時間、ID，與預算總覽相同），
// 再依自身順序；未細分、未對應預算排在最後（NULL 在遞增排序中排最後）。
var dimSortSQL = map[Dim][]string{
	DimCategory: {
		`coalesce(p.sort_order, c.sort_order)`,
		`coalesce(p.created_at, c.created_at)`,
		`coalesce(p.id, c.id)::text`,
	},
	DimSubcategory: {
		`CASE WHEN p.id IS NULL THEN 2147483647 ELSE p.sort_order END`,
		`p.created_at`,
		`p.id::text`,
		`CASE WHEN p.id IS NULL THEN 2147483647 ELSE c.sort_order END`,
	},
	DimBudget: {
		`coalesce(bp.sort_order, b.sort_order, 2147483647)`,
		`coalesce(bp.created_at, b.created_at)`,
		`coalesce(bp.id, b.id)::text`,
		`CASE WHEN bp.id IS NULL THEN 0 ELSE 1 END`,
		`coalesce(b.sort_order, 2147483647)`,
	},
}

// dimIDSQL 是可附上分類 ID 的列維度：category 為（resolve 後的）大類，subcategory 為子分類；
// 未細分列的 c 就是大類本身，因此 ID 為大類。同名的列可能對應多個分類（例如合併後兩個上層各有同名子分類），
// 因此每列收集所有 ID。
var dimIDSQL = map[Dim]string{
	DimCategory:    `coalesce(p.id, c.id)`,
	DimSubcategory: `c.id`,
}

// l 為支出明細的別名：fxJoin 查當天或之前最近的匯率、twdAmount 為換算成台幣的金額。
var fxJoin, twdAmount = analytics.TWDAmountSQL("l")

type PivotQuery struct {
	From        string      `json:"from"`
	To          string      `json:"to"`
	Rows        []Dim       `json:"rows"`
	Cols        []Dim       `json:"cols"`
	CategoryIDs []uuid.UUID `json:"category_ids"`
	TagIDs      []uuid.UUID `json:"tag_ids"`
	BudgetIDs   []uuid.UUID `json:"budget_ids"`
	// Keyword 比對店家、品項、備註（部分符合、不分大小寫，最多 50 字）；空字串為不篩選。
	Keyword string `json:"keyword"`
	Measure string `json:"measure"`
}

type Cell struct {
	Row   []string        `json:"row"`
	Col   []string        `json:"col"`
	Value decimal.Decimal `json:"value"`
}

type Excluded struct {
	DraftCount  int             `json:"draft_count"`
	DraftAmount decimal.Decimal `json:"draft_amount"`
}

type Basis struct {
	LineCount int    `json:"line_count"`
	From      string `json:"from"`
	To        string `json:"to"`
}

type PivotResult struct {
	Cells     []Cell                     `json:"cells"`
	RowTotals map[string]decimal.Decimal `json:"row_totals"` // key 為 Row 值以 "\x1f" 串接
	ColTotals map[string]decimal.Decimal `json:"col_totals"`
	Total     decimal.Decimal            `json:"total"`
	Excluded  Excluded                   `json:"excluded"`
	Basis     Basis                      `json:"basis"`
	// Incomplete 表示有外幣明細因缺匯率而未計入；Missing 列出缺少的匯率代號（例如 USDTWD）。
	Incomplete bool     `json:"incomplete"`
	Missing    []string `json:"missing"`
	// RowMeta 只在列維度恰為單一 category 或 subcategory 時提供，key 與 RowTotals 相同。
	RowMeta map[string]RowMeta `json:"row_meta,omitempty"`
}

// RowMeta 是一列對應的分類：IDs 為這一列合計所含的分類 ID（同名合併時可能多個，依字串排序）；
// HasChildren 表示其中任一大類底下有未合併的子分類（subcategory 維度一律 false）。
type RowMeta struct {
	IDs         []uuid.UUID `json:"ids"`
	HasChildren bool        `json:"has_children"`
}

func validate(q PivotQuery) (PivotQuery, error) {
	from, err := time.Parse("2006-01-02", q.From)
	if err != nil {
		return q, apperr.Invalid("from", "起始日期格式必須是 YYYY-MM-DD")
	}
	to, err := time.Parse("2006-01-02", q.To)
	if err != nil {
		return q, apperr.Invalid("to", "結束日期格式必須是 YYYY-MM-DD")
	}
	if from.After(to) {
		return q, apperr.Invalid("from", "起始日期不得晚於結束日期")
	}
	seen := map[Dim]bool{}
	check := func(field string, ds []Dim) error {
		for _, d := range ds {
			if _, ok := dimSQL[d]; !ok {
				return apperr.Invalid(field, fmt.Sprintf("不支援的維度「%s」", d))
			}
			if seen[d] {
				return apperr.Invalid(field, fmt.Sprintf("維度「%s」不得重複", d))
			}
			seen[d] = true
		}
		return nil
	}
	if err := check("rows", q.Rows); err != nil {
		return q, err
	}
	if err := check("cols", q.Cols); err != nil {
		return q, err
	}
	if len(q.Rows)+len(q.Cols) > 3 {
		return q, apperr.Invalid("rows", "列與欄的維度合計最多 3 個")
	}
	q.Keyword = strings.TrimSpace(q.Keyword)
	if utf8.RuneCountInString(q.Keyword) > maxKeyword {
		return q, apperr.Invalid("keyword", fmt.Sprintf("關鍵字最多 %d 字", maxKeyword))
	}
	switch q.Measure {
	case "":
		q.Measure = "sum"
	case "sum", "count":
	default:
		return q, apperr.Invalid("measure", "計算方式必須是 sum 或 count")
	}
	return q, nil
}

func idsOrEmpty(ids []uuid.UUID) []uuid.UUID {
	if ids == nil {
		return []uuid.UUID{}
	}
	return ids
}

type group struct {
	vals    []string
	rowIDs  []string // withRowID 時第一個維度的分類 ID（同名可能多個）
	amount  decimal.Decimal
	count   int
	missing []string // 缺匯率的代號
}

// aggregate 依指定維度對支出明細分組：posted 為已入帳（finance.posted_* view），否則為草稿事件的支出。
// withRowID 為 true 時另取第一個維度的所有分類 ID（同名的列可能對應多個分類）。
func aggregate(ctx context.Context, tx pgx.Tx, q PivotQuery, posted bool, dims []Dim, withRowID bool) ([]group, error) {
	var sel, grp, ord []string
	for i, d := range dims {
		sel = append(sel, fmt.Sprintf("%s AS d%d", dimSQL[d], i+1))
		grp = append(grp, fmt.Sprintf("%d", i+1))
		// 分類維度先依自訂順序，同順序（或非分類維度）再依值排序
		for _, s := range dimSortSQL[d] {
			ord = append(ord, "min("+s+")")
		}
		ord = append(ord, fmt.Sprintf("%d", i+1))
	}
	sel = append(sel, "coalesce(sum("+twdAmount+"), 0)", "count(*)", analytics.MissingPairsSQL("l"))
	if withRowID {
		sel = append(sel, "array_agg(DISTINCT ("+dimIDSQL[dims[0]]+")::text)")
	}
	selSQL := strings.Join(sel, ", ")
	groupBy, orderBy := "", ""
	if len(grp) > 0 {
		groupBy = " GROUP BY " + strings.Join(grp, ", ")
		orderBy = " ORDER BY " + strings.Join(ord, ", ")
	}
	// 已入帳走 view；草稿事件的支出（不計入數字、只列於 Excluded）才直接查明細表。
	// 已入帳與草稿都走交易層公開的 view。
	lineSrc, tagSrc := "finance.posted_expense_lines", "finance.posted_expense_line_tags"
	if !posted {
		lineSrc, tagSrc = "finance.draft_expense_lines", "finance.draft_expense_line_tags"
	}
	sql := `
WITH f AS (
    SELECT finance.resolve_category(x) AS id FROM unnest($3::uuid[]) x
), fb AS (
    SELECT finance.resolve_category(x) AS id FROM unnest($5::uuid[]) x
), ft AS (
    SELECT finance.resolve_category(x) AS id FROM unnest($4::uuid[]) x
), l AS (
    SELECT el.id, el.amount, el.currency, el.occurred_on,
           finance.resolve_category(el.category_id) AS rc,
           (SELECT finance.resolve_category(be.budget_id) FROM finance.posted_budget_entries be
             WHERE be.expense_line_id = el.id AND be.kind = 'auto_deduction') AS rb
    FROM ` + lineSrc + ` el
    WHERE el.occurred_on BETWEEN $1::date AND $2::date
      AND ($6::text = '' OR el.merchant ILIKE $6 ESCAPE '\' OR el.item ILIKE $6 ESCAPE '\' OR el.note ILIKE $6 ESCAPE '\')
      AND (cardinality($4::uuid[]) = 0 OR EXISTS (
            SELECT 1 FROM ` + tagSrc + ` t
            WHERE t.expense_line_id = el.id
              AND finance.resolve_category(t.tag_id) IN (SELECT id FROM ft)))
)
SELECT ` + selSQL + `
FROM l
JOIN finance.categories c ON c.id = l.rc
LEFT JOIN finance.categories p ON p.id = finance.resolve_category(c.parent_id)
LEFT JOIN finance.categories b ON b.id = l.rb
LEFT JOIN finance.categories bp ON bp.id = finance.resolve_category(b.parent_id)
` + fxJoin + `
WHERE (cardinality($3::uuid[]) = 0 OR l.rc IN (SELECT id FROM f) OR p.id IN (SELECT id FROM f))
  AND (cardinality($5::uuid[]) = 0 OR l.rb IN (SELECT id FROM fb))` +
		groupBy + ` HAVING count(*) > 0` + orderBy
	rows, err := tx.Query(ctx, sql, q.From, q.To,
		idsOrEmpty(q.CategoryIDs), idsOrEmpty(q.TagIDs), idsOrEmpty(q.BudgetIDs), db.LikeContains(q.Keyword))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []group
	for rows.Next() {
		g := group{vals: make([]string, len(dims))}
		dest := make([]any, 0, len(dims)+3)
		for i := range g.vals {
			dest = append(dest, &g.vals[i])
		}
		dest = append(dest, &g.amount, &g.count, &g.missing)
		if withRowID {
			dest = append(dest, &g.rowIDs)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Pivot 依列、欄維度彙總已確認且未作廢的支出明細（退款以負數相加）；
// 金額一律以每筆明細當天（或之前最近一天）的匯率換算成台幣，缺匯率的明細不計入並標記 Incomplete；
// 同期間草稿事件中的支出另列於 Excluded，不計入數字。
func (s *Service) Pivot(ctx context.Context, uid uuid.UUID, q PivotQuery) (PivotResult, error) {
	q, err := validate(q)
	if err != nil {
		return PivotResult{}, err
	}
	res := PivotResult{
		Cells:     []Cell{},
		RowTotals: map[string]decimal.Decimal{},
		ColTotals: map[string]decimal.Decimal{},
		Basis:     Basis{From: q.From, To: q.To},
	}
	dims := append(append([]Dim{}, q.Rows...), q.Cols...)
	miss := analytics.Missing{}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		withRowID := len(q.Rows) == 1 && dimIDSQL[q.Rows[0]] != ""
		var rowIDs map[string]map[uuid.UUID]bool // 每列跨欄合併的分類 ID
		groups, err := aggregate(ctx, tx, q, true, dims, withRowID)
		if err != nil {
			return err
		}
		for _, g := range groups {
			v := g.amount
			if q.Measure == "count" {
				v = decimal.NewFromInt(int64(g.count))
			}
			c := Cell{Row: g.vals[:len(q.Rows)], Col: g.vals[len(q.Rows):], Value: v}
			res.Cells = append(res.Cells, c)
			rk, ck := strings.Join(c.Row, keySep), strings.Join(c.Col, keySep)
			res.RowTotals[rk] = res.RowTotals[rk].Add(v)
			res.ColTotals[ck] = res.ColTotals[ck].Add(v)
			res.Total = res.Total.Add(v)
			res.Basis.LineCount += g.count
			if q.Measure == "sum" {
				miss.Add(g.missing...)
			}
			if withRowID {
				if rowIDs == nil {
					rowIDs = map[string]map[uuid.UUID]bool{}
				}
				if rowIDs[rk] == nil {
					rowIDs[rk] = map[uuid.UUID]bool{}
				}
				for _, s := range g.rowIDs {
					id, err := uuid.Parse(s)
					if err != nil {
						return err
					}
					rowIDs[rk][id] = true
				}
			}
		}
		if rowIDs != nil {
			res.RowMeta = buildRowMeta(rowIDs)
			if q.Rows[0] == DimCategory {
				if err := markChildren(ctx, tx, res.RowMeta); err != nil {
					return err
				}
			}
		}
		drafts, err := aggregate(ctx, tx, q, false, nil, false)
		if err != nil {
			return err
		}
		for _, g := range drafts {
			res.Excluded.DraftCount += g.count
			res.Excluded.DraftAmount = res.Excluded.DraftAmount.Add(g.amount)
			miss.Add(g.missing...)
		}
		return nil
	})
	res.Missing = miss.List()
	res.Incomplete = len(res.Missing) > 0
	return res, err
}

// buildRowMeta 把每列收集到的分類 ID 排序後轉成 RowMeta。
func buildRowMeta(rowIDs map[string]map[uuid.UUID]bool) map[string]RowMeta {
	out := make(map[string]RowMeta, len(rowIDs))
	for k, set := range rowIDs {
		ids := make([]uuid.UUID, 0, len(set))
		for id := range set {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
		out[k] = RowMeta{IDs: ids}
	}
	return out
}

// markChildren 把底下有未合併子分類的大類標為 HasChildren（列中任一分類有子分類即算）；子分類的上層若已合併，算在合併目標名下。
func markChildren(ctx context.Context, tx pgx.Tx, meta map[string]RowMeta) error {
	ids := make([]uuid.UUID, 0, len(meta))
	for _, m := range meta {
		ids = append(ids, m.IDs...)
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT finance.resolve_category(parent_id) FROM finance.categories
		WHERE parent_id IS NOT NULL AND merged_into IS NULL AND finance.resolve_category(parent_id) = ANY($1)`, ids)
	if err != nil {
		return err
	}
	has := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		has[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for k, m := range meta {
		for _, id := range m.IDs {
			m.HasChildren = m.HasChildren || has[id]
		}
		meta[k] = m
	}
	return nil
}
