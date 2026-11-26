package metrics

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/analytics"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// EvalQuery 指定計算期間與分組方式；From/To 皆空白時，有 Year 的報表取該年度，其餘取全部歷史。
type EvalQuery struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Period string `json:"period"` // month | year | total（預設 total）
}

type RatioPoint struct {
	Period      string           `json:"period"`
	Numerator   decimal.Decimal  `json:"numerator"`
	Denominator decimal.Decimal  `json:"denominator"`
	Value       *decimal.Decimal `json:"value"` // 分母 <= 0 時為 nil；四捨五入到 4 位
}

type ItemPoint struct {
	Period string          `json:"period"`
	Item   string          `json:"item"`
	Amount decimal.Decimal `json:"amount"`
}

type UnmappedCategory struct {
	CategoryID uuid.UUID       `json:"category_id"`
	Kind       string          `json:"kind"`
	Name       string          `json:"name"`
	Amount     decimal.Decimal `json:"amount"`
}

type EvalResult struct {
	Definition Definition         `json:"definition"`
	Ratio      []RatioPoint       `json:"ratio"`    // kind=ratio
	Items      []ItemPoint        `json:"items"`    // kind=report
	Unmapped   []UnmappedCategory `json:"unmapped"` // kind=report
	Excluded   struct {
		DraftCount         int             `json:"draft_count"`
		DraftExpenseAmount decimal.Decimal `json:"draft_expense_amount"`
		DraftIncomeAmount  decimal.Decimal `json:"draft_income_amount"`
	} `json:"excluded"`
	// Incomplete 表示有外幣明細因缺匯率而未計入；Missing 列出缺少的匯率代號（例如 USDTWD）。
	Incomplete bool     `json:"incomplete"`
	Missing    []string `json:"missing"`
}

const (
	periodTotal = "total"
	minDate     = "0001-01-01"
	maxDate     = "9999-12-31"
)

// periodSQL 是各分組方式對應的固定 SQL 運算式（x 為已入帳明細 view）。
var periodSQL = map[string]string{
	"month":     `to_char(x.occurred_on, 'YYYY-MM')`,
	"year":      `to_char(x.occurred_on, 'YYYY')`,
	periodTotal: `'` + periodTotal + `'`,
}

// confirmedSQL 限定期間（x 為 finance.posted_* view，已確認、未作廢由 view 保證；$1/$2 為期間）。
const confirmedSQL = `x.occurred_on BETWEEN $1::date AND $2::date`

// 明細別名 x 換算台幣的片段：fxJoin 查當天或之前最近的匯率、twdAmount 為換算後金額、missingPairs 彙總缺匯率代號。
var (
	fxJoin, twdAmount = analytics.TWDAmountSQL("x")
	missingPairs      = analytics.MissingPairsSQL("x")
)

// 各資料來源的加總 SQL；%[1]s 為分組運算式、%[2]s 為 confirmedSQL。
// 每列回傳期間、換算成台幣的加總（缺匯率的外幣明細不計入）與缺匯率代號。
// 分類篩選：明細分類、其上層與篩選的分類都先 resolve，明細分類本身或其上層屬於篩選即計入。
var incomeSQL = `
WITH f AS (SELECT finance.resolve_category(id) AS id FROM unnest($3::uuid[]) id)
SELECT %[1]s, sum(` + twdAmount + `), ` + missingPairs + `
FROM finance.posted_income_lines x
JOIN finance.categories c ON c.id = finance.resolve_category(x.category_id)
` + fxJoin + `
WHERE %[2]s
  AND (cardinality($3::uuid[]) = 0 OR EXISTS (SELECT 1 FROM f WHERE f.id = c.id OR f.id = finance.resolve_category(c.parent_id)))
  AND (cardinality($4::uuid[]) = 0 OR x.account_id = ANY($4::uuid[]))
GROUP BY 1`

var expenseSQL = `
WITH f AS (SELECT finance.resolve_category(id) AS id FROM unnest($3::uuid[]) id),
ft AS (SELECT finance.resolve_category(id) AS id FROM unnest($4::uuid[]) id)
SELECT %[1]s, sum(` + twdAmount + `), ` + missingPairs + `
FROM finance.posted_expense_lines x
JOIN finance.categories c ON c.id = finance.resolve_category(x.category_id)
` + fxJoin + `
WHERE %[2]s
  AND (cardinality($3::uuid[]) = 0 OR EXISTS (SELECT 1 FROM f WHERE f.id = c.id OR f.id = finance.resolve_category(c.parent_id)))
  AND (cardinality($4::uuid[]) = 0 OR EXISTS (
        SELECT 1 FROM finance.posted_expense_line_tags t
        WHERE t.expense_line_id = x.id
          AND finance.resolve_category(t.tag_id) IN (SELECT id FROM ft)))
  AND (cardinality($5::text[]) = 0 OR finance.effective_nature(x.category_id) = ANY($5::text[]))
GROUP BY 1`

// 轉入：有一邊是台幣時取台幣那一邊的金額；兩邊都不是台幣時取 amount_to，依轉入帳戶幣別換算。
var transferInSQL = `
SELECT %[1]s, sum(` + twdAmount + `), ` + missingPairs + `
FROM (
    SELECT t.occurred_on,
           CASE WHEN ta.currency = 'TWD' THEN t.amount_to
                WHEN fa.currency = 'TWD' THEN t.amount_from
                ELSE t.amount_to END AS amount,
           CASE WHEN ta.currency = 'TWD' OR fa.currency = 'TWD' THEN 'TWD' ELSE ta.currency END AS currency
    FROM finance.posted_transfers t
    JOIN finance.accounts ta ON ta.id = t.to_account_id
    JOIN finance.accounts fa ON fa.id = t.from_account_id
    WHERE t.to_account_id = ANY($3::uuid[])
) x
` + fxJoin + `
WHERE %[2]s
GROUP BY 1`

// excludedSQL 統計期間內草稿的筆數與換算成台幣的支出、收入金額，並回傳缺匯率代號。
var excludedSQL = `
WITH x0 AS (
    SELECT 'expense' AS kind, x.amount, x.currency, x.occurred_on
    FROM finance.draft_expense_lines x WHERE ` + confirmedSQL + `
    UNION ALL
    SELECT 'income', x.amount, x.currency, x.occurred_on
    FROM finance.draft_income_lines x WHERE ` + confirmedSQL + `
)
SELECT count(*),
       coalesce(sum(` + twdAmount + `) FILTER (WHERE x.kind = 'expense'), 0),
       coalesce(sum(` + twdAmount + `) FILTER (WHERE x.kind = 'income'), 0),
       ` + missingPairs + `
FROM x0 x
` + fxJoin

// unmappedSQL 找出期間內有已確認明細、但本身與上層（皆 resolve 後）都不在 $3（resolve 後）的收入／支出分類；
// 金額換算成台幣，並回傳該分類的缺匯率代號。
var unmappedSQL = `
WITH f AS (SELECT finance.resolve_category(id) AS id FROM unnest($3::uuid[]) id),
l AS (
    SELECT finance.resolve_category(x.category_id) AS rc, x.amount, x.currency, x.occurred_on
    FROM finance.posted_income_lines x WHERE ` + confirmedSQL + `
    UNION ALL
    SELECT finance.resolve_category(x.category_id) AS rc, x.amount, x.currency, x.occurred_on
    FROM finance.posted_expense_lines x WHERE ` + confirmedSQL + `
)
SELECT c.id, c.kind, c.name, coalesce(sum(` + twdAmount + `), 0), ` + missingPairs + `
FROM l x
JOIN finance.categories c ON c.id = x.rc
` + fxJoin + `
WHERE NOT EXISTS (SELECT 1 FROM f WHERE f.id = c.id OR f.id = finance.resolve_category(c.parent_id))
GROUP BY c.id, c.kind, c.name
ORDER BY c.kind, c.name, c.id`

// resolveRange 回傳實際使用的期間與分組方式。
func resolveRange(d Definition, q EvalQuery) (from, to, period string, err error) {
	period = q.Period
	if period == "" {
		period = periodTotal
	}
	if _, ok := periodSQL[period]; !ok {
		return "", "", "", apperr.Invalid("period", "分組方式只能是 month、year 或 total")
	}
	switch {
	case q.From == "" && q.To == "":
		if d.Year != nil {
			return fmt.Sprintf("%04d-01-01", *d.Year), fmt.Sprintf("%04d-12-31", *d.Year), period, nil
		}
		return minDate, maxDate, period, nil
	case q.From == "" || q.To == "":
		return "", "", "", apperr.Invalid("from", "起始與結束日期必須同時提供或同時空白")
	}
	f, err := time.Parse("2006-01-02", q.From)
	if err != nil {
		return "", "", "", apperr.Invalid("from", "起始日期格式必須是 YYYY-MM-DD")
	}
	t, err := time.Parse("2006-01-02", q.To)
	if err != nil {
		return "", "", "", apperr.Invalid("to", "結束日期格式必須是 YYYY-MM-DD")
	}
	if f.After(t) {
		return "", "", "", apperr.Invalid("from", "起始日期不得晚於結束日期")
	}
	return q.From, q.To, period, nil
}

// sumTerm 執行一項的加總，回傳各期間換算成台幣的金額（已乘上 Sign）；缺匯率的代號加入 miss。
func sumTerm(ctx context.Context, tx pgx.Tx, t Term, from, to, period string, miss analytics.Missing) (map[string]decimal.Decimal, error) {
	f := normFilter(t.Filter)
	var sql string
	args := []any{from, to}
	switch t.Source {
	case SourceIncome:
		sql = incomeSQL
		args = append(args, f.CategoryIDs, f.AccountIDs)
	case SourceExpense:
		sql = expenseSQL
		args = append(args, f.CategoryIDs, f.TagIDs, f.Natures)
	case SourceTransferIn:
		sql = transferInSQL
		args = append(args, f.AccountIDs)
	default:
		return nil, fmt.Errorf("metrics: unknown source %q", t.Source)
	}
	rows, err := tx.Query(ctx, fmt.Sprintf(sql, periodSQL[period], confirmedSQL), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]decimal.Decimal{}
	sign := decimal.NewFromInt(int64(t.Sign))
	for rows.Next() {
		var p string
		var amt decimal.NullDecimal
		var pairs []string
		if err := rows.Scan(&p, &amt, &pairs); err != nil {
			return nil, err
		}
		miss.Add(pairs...)
		if amt.Valid {
			out[p] = amt.Decimal.Mul(sign)
		}
	}
	return out, rows.Err()
}

// sumTerms 把多項依期間合併。
func sumTerms(ctx context.Context, tx pgx.Tx, ts []Term, from, to, period string, miss analytics.Missing) (map[string]decimal.Decimal, error) {
	out := map[string]decimal.Decimal{}
	for _, t := range ts {
		m, err := sumTerm(ctx, tx, t, from, to, period, miss)
		if err != nil {
			return nil, err
		}
		for p, v := range m {
			out[p] = out[p].Add(v)
		}
	}
	return out, nil
}

// periods 回傳各 map 出現過的期間（排序）；total 一律只有一個期間。
func periods(period string, ms ...map[string]decimal.Decimal) []string {
	if period == periodTotal {
		return []string{periodTotal}
	}
	set := map[string]bool{}
	for _, m := range ms {
		for p := range m {
			set[p] = true
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Evaluate 依定義即時從明細計算數值；只計入已確認、未作廢的明細，同期間草稿另列於 Excluded。
// 金額一律以每筆明細當天（或之前最近一天）的匯率換算成台幣；缺匯率的明細不計入並標記 Incomplete。
// 已封存的定義仍可計算。
func (s *Service) Evaluate(ctx context.Context, uid, id uuid.UUID, q EvalQuery) (EvalResult, error) {
	var res EvalResult
	miss := analytics.Missing{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		d, err := load(ctx, tx, id, false)
		if err != nil {
			return err
		}
		res.Definition = d
		from, to, period, err := resolveRange(d, q)
		if err != nil {
			return err
		}
		switch d.Kind {
		case KindRatio:
			num, err := sumTerms(ctx, tx, d.Numerator, from, to, period, miss)
			if err != nil {
				return err
			}
			den, err := sumTerms(ctx, tx, d.Denominator, from, to, period, miss)
			if err != nil {
				return err
			}
			res.Ratio = []RatioPoint{}
			for _, p := range periods(period, num, den) {
				pt := RatioPoint{Period: p, Numerator: num[p], Denominator: den[p]}
				if pt.Denominator.IsPositive() {
					v := pt.Numerator.Div(pt.Denominator).Round(4)
					pt.Value = &v
				}
				res.Ratio = append(res.Ratio, pt)
			}
		case KindReport:
			sums := make([]map[string]decimal.Decimal, len(d.Items))
			var catIDs []uuid.UUID
			for i, it := range d.Items {
				if sums[i], err = sumTerms(ctx, tx, it.Terms, from, to, period, miss); err != nil {
					return err
				}
				for _, t := range it.Terms {
					if t.Source == SourceIncome || t.Source == SourceExpense {
						catIDs = append(catIDs, t.Filter.CategoryIDs...)
					}
				}
			}
			res.Items = []ItemPoint{}
			for _, p := range periods(period, sums...) {
				for i, it := range d.Items {
					res.Items = append(res.Items, ItemPoint{Period: p, Item: it.Name, Amount: sums[i][p]})
				}
			}
			if res.Unmapped, err = unmapped(ctx, tx, catIDs, from, to, miss); err != nil {
				return err
			}
		}
		var pairs []string
		if err := tx.QueryRow(ctx, excludedSQL, from, to).Scan(
			&res.Excluded.DraftCount, &res.Excluded.DraftExpenseAmount, &res.Excluded.DraftIncomeAmount, &pairs); err != nil {
			return err
		}
		miss.Add(pairs...)
		return nil
	})
	res.Missing = miss.List()
	res.Incomplete = len(res.Missing) > 0
	return res, err
}

func unmapped(ctx context.Context, tx pgx.Tx, catIDs []uuid.UUID, from, to string, miss analytics.Missing) ([]UnmappedCategory, error) {
	rows, err := tx.Query(ctx, unmappedSQL, from, to, nonNil(catIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UnmappedCategory{}
	for rows.Next() {
		var u UnmappedCategory
		var pairs []string
		if err := rows.Scan(&u.CategoryID, &u.Kind, &u.Name, &u.Amount, &pairs); err != nil {
			return nil, err
		}
		miss.Add(pairs...)
		out = append(out, u)
	}
	return out, rows.Err()
}
