package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/networth"
	"keel/internal/analytics/pivot"
	"keel/internal/core/events"
	"keel/internal/finance"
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
	ID string `json:"id" ref:"e" jsonschema:"事件代號，例如 e7"`
}

type GetEventResult struct {
	Event events.Event `json:"event"`
	// Batch 只有批次修改會填：此時 Event 不帶內容（形狀同 propose_batch_edit 的結果，見 summarizeBatch）。
	Batch *BatchSummary `json:"batch,omitempty"`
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
	if ev.Kind == finance.BatchKind {
		// 不能套用的列以明細 UUID 表示，由輸出編碼換成代號。
		ev, sum, err := tb.summarizeBatch(ctx, ev, func(_ int, id uuid.UUID) string { return id.String() })
		return GetEventResult{Event: ev, Batch: sum}, err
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
	Limit         int      `json:"limit,omitempty" jsonschema:"最多幾筆，預設 20"`
}

type SearchRecordsResult struct {
	// 給模型看的 JSON 由 MarshalJSON 產生（columns/rows），Hits 的 json tag 不會用到。
	Hits []reports.SearchHit `json:"hits"`
	// Totals 是所有符合條件明細的合計（不受 limit 影響）；Truncated 表示 rows 沒有列出全部。
	Totals    []reports.SearchTotal `json:"totals"`
	Truncated bool                  `json:"truncated"`
}

// searchColumns 是 search_records 表格輸出的欄位順序。
var searchColumns = []string{"line_id", "event_id", "type", "occurred_on", "amount", "currency", "merchant", "item", "note", "category", "account", "status"}

// MarshalJSON 把 Hits 輸出成 columns + rows 的表格形式，省去每列重複的欄位名稱；
// 每列的值都是字串，順序同 columns。
func (r SearchRecordsResult) MarshalJSON() ([]byte, error) {
	rows := make([][]string, 0, len(r.Hits))
	for _, h := range r.Hits {
		rows = append(rows, []string{
			h.LineID.String(), h.EventID.String(), h.Type, h.OccurredOn, h.Amount.String(), h.Currency,
			h.Merchant, h.Item, h.Note, h.CategoryName, h.AccountName, h.Status,
		})
	}
	return json.Marshal(struct {
		Columns   []string              `json:"columns"`
		Rows      [][]string            `json:"rows"`
		Totals    []reports.SearchTotal `json:"totals"`
		Truncated bool                  `json:"truncated"`
	}{searchColumns, rows, r.Totals, r.Truncated})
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
	Rows        []string `json:"rows,omitempty" jsonschema:"列維度：year、month、day、category、subcategory、budget；列與欄合計最多 3 個且不得重複"`
	Cols        []string `json:"cols,omitempty" jsonschema:"欄維度，可用值同 rows"`
	CategoryIDs []string `json:"category_ids,omitempty" ref:"c" jsonschema:"只計入這些支出分類（含子分類）的代號，例如 c3"`
	TagIDs      []string `json:"tag_ids,omitempty" ref:"c" jsonschema:"只計入帶有這些標籤的支出的標籤代號，例如 c8"`
	BudgetIDs   []string `json:"budget_ids,omitempty" ref:"c" jsonschema:"只計入對應到這些預算的支出的預算代號，例如 c5"`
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

// maxPivotCells 是 pivot 工具一次回傳的格數上限，避免把過多資料放進模型上下文；HTTP 樞紐 API 不受限。
var maxPivotCells = 500

// Pivot 依維度彙總已入帳支出；草稿另列於 excluded。超過 maxPivotCells 格時拒絕，請模型縮小範圍重查。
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
	if err != nil {
		return pivot.PivotResult{}, appErr(err)
	}
	if len(res.Cells) > maxPivotCells {
		return pivot.PivotResult{}, apperr.Invalid("", fmt.Sprintf(
			"結果共 %d 格，超過上限 %d 格，請縮短期間、改用較粗的維度或減少維度", len(res.Cells), maxPivotCells))
	}
	// row_meta 只供報表畫面使用，不回給模型以免增加 token。
	res.RowMeta = nil
	return res, nil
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
