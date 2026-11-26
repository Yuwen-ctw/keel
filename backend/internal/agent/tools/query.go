package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/metrics"
	"keel/internal/analytics/networth"
	"keel/internal/analytics/pivot"
	"keel/internal/core/events"
	"keel/internal/finance/accounts"
	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/finance/investments"
	"keel/internal/finance/prices"
	"keel/internal/finance/reports"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
)

// 工具參數只用字串、數字、布林等 JSON 基本型別（ID 與金額都是字串），
// 讓 ADK 推導出的 JSON Schema 與模型實際送出的值一致。jsonschema tag 為給模型看的欄位說明。

// NoArgs 是不需要參數的工具的參數。
type NoArgs struct{}

type AsOfArgs struct {
	AsOf string `json:"as_of" jsonschema:"截止日期，格式 YYYY-MM-DD"`
}

type RangeArgs struct {
	From string `json:"from" jsonschema:"起始日期，格式 YYYY-MM-DD"`
	To   string `json:"to" jsonschema:"結束日期，格式 YYYY-MM-DD"`
}

type ListCategoriesArgs struct {
	Kind string `json:"kind,omitempty" jsonschema:"分類種類：expense（支出）、income（收入）、budget（預算）、tag（標籤）；省略為全部"`
}

type ListCategoriesResult struct {
	Categories []categories.Category `json:"categories"`
}

var categoryKinds = []categories.Kind{categories.KindExpense, categories.KindIncome, categories.KindBudget, categories.KindTag}

// ListCategories 列出分類（含上層、狀態與合併目標）。
func (tb *Toolbox) ListCategories(ctx context.Context, args ListCategoriesArgs) (ListCategoriesResult, error) {
	kinds := categoryKinds
	if args.Kind != "" {
		kinds = nil
		for _, k := range categoryKinds {
			if string(k) == args.Kind {
				kinds = []categories.Kind{k}
			}
		}
		if kinds == nil {
			return ListCategoriesResult{}, apperr.Invalid("kind", "分類種類必須是 expense、income、budget 或 tag")
		}
	}
	out := ListCategoriesResult{Categories: []categories.Category{}}
	for _, k := range kinds {
		cs, err := tb.Categories.List(ctx, tb.UserID, k)
		if err != nil {
			return ListCategoriesResult{}, appErr(err)
		}
		out.Categories = append(out.Categories, cs...)
	}
	return out, nil
}

type ListAccountsResult struct {
	Accounts []accounts.Account `json:"accounts"`
}

func (tb *Toolbox) ListAccounts(ctx context.Context, _ NoArgs) (ListAccountsResult, error) {
	as, err := tb.Accounts.List(ctx, tb.UserID)
	return ListAccountsResult{Accounts: as}, appErr(err)
}

type ListInstrumentsResult struct {
	Instruments []investments.Instrument `json:"instruments"`
}

func (tb *Toolbox) ListInstruments(ctx context.Context, _ NoArgs) (ListInstrumentsResult, error) {
	is, err := tb.Investments.List(ctx, tb.UserID)
	return ListInstrumentsResult{Instruments: is}, appErr(err)
}

type ListBudgetRulesResult struct {
	Rules []budgetrules.Rule `json:"rules"`
}

func (tb *Toolbox) ListBudgetRules(ctx context.Context, _ NoArgs) (ListBudgetRulesResult, error) {
	rs, err := tb.BudgetRules.List(ctx, tb.UserID)
	return ListBudgetRulesResult{Rules: rs}, appErr(err)
}

type ListEventsArgs struct {
	Status string `json:"status,omitempty" jsonschema:"事件狀態：draft（草稿）、confirmed（已確認）、discarded（已捨棄）；省略為全部"`
	Kind   string `json:"kind,omitempty" jsonschema:"事件類型：general（一般）、salary（薪資）、amendment（修改提案）；省略為全部"`
	Limit  int    `json:"limit,omitempty" jsonschema:"最多幾筆，預設 50、上限 200"`
}

type ListEventsResult struct {
	Events []events.Event `json:"events"` // 不含明細
}

// ListEvents 依建立時間由新到舊列出事件摘要（不含明細）。
func (tb *Toolbox) ListEvents(ctx context.Context, args ListEventsArgs) (ListEventsResult, error) {
	evs, err := tb.Events.List(ctx, tb.UserID, events.ListFilter{Status: args.Status, Kind: args.Kind, Limit: args.Limit})
	return ListEventsResult{Events: evs}, appErr(err)
}

type GetEventArgs struct {
	ID string `json:"id" jsonschema:"事件 ID（UUID）"`
}

type GetEventResult struct {
	Event events.Event `json:"event"`
}

// GetEvent 回傳事件與明細；明細的 id 為唯讀，可作為修改提案的目標。
func (tb *Toolbox) GetEvent(ctx context.Context, args GetEventArgs) (GetEventResult, error) {
	id, err := parseID("id", args.ID)
	if err != nil {
		return GetEventResult{}, err
	}
	ev, err := tb.Events.Get(ctx, tb.UserID, id)
	if err != nil {
		return GetEventResult{}, appErr(err)
	}
	return GetEventResult{Event: ev}, nil
}

type SearchRecordsArgs struct {
	From          string   `json:"from" jsonschema:"起始日期，格式 YYYY-MM-DD"`
	To            string   `json:"to" jsonschema:"結束日期，格式 YYYY-MM-DD；與起始日期含頭尾最多 366 天"`
	MinAmount     string   `json:"min_amount,omitempty" jsonschema:"金額下限（含），十進位字串，例如 \"200\""`
	MaxAmount     string   `json:"max_amount,omitempty" jsonschema:"金額上限（含），十進位字串"`
	Keyword       string   `json:"keyword,omitempty" jsonschema:"比對店家、品項、備註的關鍵字（部分符合、不分大小寫，最多 50 字）"`
	Types         []string `json:"types,omitempty" jsonschema:"明細類型：expense、income、transfer；省略為全部"`
	IncludeDrafts bool     `json:"include_drafts,omitempty" jsonschema:"是否一併列出草稿中的明細"`
	Limit         int      `json:"limit,omitempty" jsonschema:"最多幾筆，預設 20、上限 100"`
}

type SearchRecordsResult struct {
	Hits []reports.SearchHit `json:"hits"`
	// Totals 是所有符合條件明細的合計（不受 limit 影響）；Truncated 表示 Hits 沒有列出全部。
	Totals    []reports.SearchTotal `json:"totals"`
	Truncated bool                  `json:"truncated"`
}

func parseAmount(field, v string) (*decimal.Decimal, error) {
	if v == "" {
		return nil, nil
	}
	d, err := decimal.NewFromString(v)
	if err != nil {
		return nil, apperr.Invalid(field, "金額格式不正確，請用十進位數字字串")
	}
	return &d, nil
}

// SearchRecords 搜尋既有的支出、收入與轉帳明細，用來比對是否已經記過。
func (tb *Toolbox) SearchRecords(ctx context.Context, args SearchRecordsArgs) (SearchRecordsResult, error) {
	minA, err := parseAmount("min_amount", args.MinAmount)
	if err != nil {
		return SearchRecordsResult{}, err
	}
	maxA, err := parseAmount("max_amount", args.MaxAmount)
	if err != nil {
		return SearchRecordsResult{}, err
	}
	q := reports.SearchQuery{
		From: args.From, To: args.To, MinAmount: minA, MaxAmount: maxA, Keyword: args.Keyword,
		Types: args.Types, IncludeDrafts: args.IncludeDrafts, Limit: args.Limit,
	}
	hits, err := tb.Reports.Search(ctx, tb.UserID, q)
	if err != nil {
		return SearchRecordsResult{}, appErr(err)
	}
	totals, err := tb.Reports.SearchTotals(ctx, tb.UserID, q)
	if err != nil {
		return SearchRecordsResult{}, appErr(err)
	}
	n := 0
	for _, t := range totals {
		n += t.Count
	}
	return SearchRecordsResult{Hits: hits, Totals: totals, Truncated: n > len(hits)}, nil
}

type PivotArgs struct {
	From        string   `json:"from" jsonschema:"起始日期，格式 YYYY-MM-DD"`
	To          string   `json:"to" jsonschema:"結束日期，格式 YYYY-MM-DD"`
	Rows        []string `json:"rows,omitempty" jsonschema:"列維度：year、month、category、subcategory、budget；列與欄合計最多 3 個且不得重複"`
	Cols        []string `json:"cols,omitempty" jsonschema:"欄維度，可用值同 rows"`
	CategoryIDs []string `json:"category_ids,omitempty" jsonschema:"只計入這些支出分類（含子分類）的 ID"`
	TagIDs      []string `json:"tag_ids,omitempty" jsonschema:"只計入帶有這些標籤的支出的標籤 ID"`
	BudgetIDs   []string `json:"budget_ids,omitempty" jsonschema:"只計入對應到這些預算的支出的預算 ID"`
	Keyword     string   `json:"keyword,omitempty" jsonschema:"只計入店家、品項或備註含此關鍵字的支出（部分符合、不分大小寫，最多 50 字）"`
	Measure     string   `json:"measure,omitempty" jsonschema:"sum（金額合計，預設）或 count（筆數）"`
}

func dims(vs []string) []pivot.Dim {
	out := make([]pivot.Dim, 0, len(vs))
	for _, v := range vs {
		out = append(out, pivot.Dim(v))
	}
	return out
}

// Pivot 依維度彙總已入帳支出；草稿另列於 excluded。
func (tb *Toolbox) Pivot(ctx context.Context, args PivotArgs) (pivot.PivotResult, error) {
	q := pivot.PivotQuery{From: args.From, To: args.To, Rows: dims(args.Rows), Cols: dims(args.Cols), Keyword: args.Keyword, Measure: args.Measure}
	var err error
	if q.CategoryIDs, err = parseIDs("category_ids", args.CategoryIDs); err != nil {
		return pivot.PivotResult{}, err
	}
	if q.TagIDs, err = parseIDs("tag_ids", args.TagIDs); err != nil {
		return pivot.PivotResult{}, err
	}
	if q.BudgetIDs, err = parseIDs("budget_ids", args.BudgetIDs); err != nil {
		return pivot.PivotResult{}, err
	}
	res, err := tb.PivotSvc.Pivot(ctx, tb.UserID, q)
	return res, appErr(err)
}

func (tb *Toolbox) BudgetBalances(ctx context.Context, args AsOfArgs) (reports.BudgetBalancesResult, error) {
	res, err := tb.Reports.BudgetBalances(ctx, tb.UserID, args.AsOf)
	return res, appErr(err)
}

func (tb *Toolbox) AccountBalances(ctx context.Context, _ NoArgs) (reports.AccountBalancesResult, error) {
	res, err := tb.Reports.LatestAccountBalances(ctx, tb.UserID)
	return res, appErr(err)
}

func (tb *Toolbox) InvestmentsSummary(ctx context.Context, args AsOfArgs) (investments.Summary, error) {
	res, err := tb.Investments.Summary(ctx, tb.UserID, args.AsOf)
	return res, appErr(err)
}

func (tb *Toolbox) NetWorth(ctx context.Context, args AsOfArgs) (networth.Value, error) {
	res, err := tb.NetWorthSvc.At(ctx, tb.UserID, args.AsOf)
	return res, appErr(err)
}

func (tb *Toolbox) NetWorthChange(ctx context.Context, args RangeArgs) (networth.Change, error) {
	res, err := tb.NetWorthSvc.Change(ctx, tb.UserID, args.From, args.To)
	return res, appErr(err)
}

func (tb *Toolbox) Unallocated(ctx context.Context, args AsOfArgs) (reports.Unallocated, error) {
	res, err := tb.Reports.Unallocated(ctx, tb.UserID, args.AsOf)
	return res, appErr(err)
}

type ListMetricsResult struct {
	Metrics []metrics.Definition `json:"metrics"`
}

func (tb *Toolbox) ListMetrics(ctx context.Context, _ NoArgs) (ListMetricsResult, error) {
	ds, err := tb.Metrics.List(ctx, tb.UserID)
	return ListMetricsResult{Metrics: ds}, appErr(err)
}

type EvaluateMetricArgs struct {
	ID     string `json:"id" jsonschema:"指標定義 ID（UUID），由 list_metrics 取得"`
	From   string `json:"from,omitempty" jsonschema:"起始日期，格式 YYYY-MM-DD；與 to 都省略時，有年度的報表取該年度，其餘取全部歷史"`
	To     string `json:"to,omitempty" jsonschema:"結束日期，格式 YYYY-MM-DD"`
	Period string `json:"period,omitempty" jsonschema:"分組：month、year 或 total（預設）"`
}

func (tb *Toolbox) EvaluateMetric(ctx context.Context, args EvaluateMetricArgs) (metrics.EvalResult, error) {
	id, err := parseID("id", args.ID)
	if err != nil {
		return metrics.EvalResult{}, err
	}
	res, err := tb.Metrics.Evaluate(ctx, tb.UserID, id, metrics.EvalQuery{From: args.From, To: args.To, Period: args.Period})
	return res, appErr(err)
}

type FxRateArgs struct {
	Currency string `json:"currency" jsonschema:"外幣幣別，目前只支援 USD；不可為 TWD"`
	AsOf     string `json:"as_of,omitempty" jsonschema:"查詢日期，格式 YYYY-MM-DD；省略為今天"`
}

type FxRateResult struct {
	Pair   string          `json:"pair"`
	Rate   decimal.Decimal `json:"rate"`
	Date   string          `json:"date"`
	Source string          `json:"source"`
}

// FxRate 查詢外幣對台幣在 as_of 當天或之前最近一筆匯率（自動與手動匯率合併後）。
func (tb *Toolbox) FxRate(ctx context.Context, args FxRateArgs) (FxRateResult, error) {
	// 只接受支援的外幣（目前只有 USD）；不分大小寫、忽略前後空白
	cur := strings.ToUpper(strings.TrimSpace(args.Currency))
	if cur != "USD" {
		return FxRateResult{}, apperr.Invalid("currency", "currency 必須是支援的外幣，目前只有 USD；台幣不需要匯率")
	}
	date := args.AsOf
	if date == "" {
		date = clock.TodayTaipei(time.Now())
	} else if _, err := time.Parse(time.DateOnly, date); err != nil {
		return FxRateResult{}, apperr.Invalid("as_of", "as_of 格式須為 YYYY-MM-DD")
	}
	pair := cur + "TWD"
	var res FxRateResult
	err := db.WithUserTx(ctx, tb.Pool, tb.UserID, func(tx pgx.Tx) error {
		q, ok, err := prices.RateAsOf(ctx, tx, pair, date)
		if err != nil {
			return err
		}
		if !ok {
			return apperr.NotFound(fmt.Sprintf("%s 在 %s 或之前沒有匯率資料", pair, date))
		}
		res = FxRateResult{Pair: pair, Rate: q.Value, Date: q.Date, Source: q.Source}
		return nil
	})
	return res, appErr(err)
}
