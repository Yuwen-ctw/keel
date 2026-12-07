package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"

	"keel/internal/agent/refs"
	"keel/internal/agent/tools"
	"keel/internal/analytics/networth"
	"keel/internal/analytics/pivot"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/finance"
	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/finance/reports"
	"keel/internal/market"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/settingsdraft"
)

type fixture struct {
	t    *testing.T
	ctx  context.Context
	pool *pgxpool.Pool
	ev   *events.Service
	uid  uuid.UUID
	conv uuid.UUID // f.tb 所屬的對話
	tb   *tools.Toolbox
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	ev := &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}, networth.RevisionModule{Valuer: &reports.Service{Pool: pool}},
		settingsdraft.Module{Categories: &categories.Service{Pool: pool}, BudgetRules: &budgetrules.Service{Pool: pool}}, diet.Module{}}}
	uid := testdb.NewUser(t, pool)
	f := &fixture{t: t, ctx: context.Background(), pool: pool, ev: ev, uid: uid}
	conv, err := (&chat.Service{Pool: pool}).CreateConversation(f.ctx, uid, "scripted")
	testdb.Require(t, err == nil, "create conversation: %v", err)
	f.conv = conv.ID
	f.tb = f.toolbox(uid, conv.ID)
	return f
}

// toolbox 在對話 convID 新增一則使用者訊息，回傳以該訊息觸發的 Toolbox（與 agent 的設定方式相同）。
func (f *fixture) toolbox(uid, convID uuid.UUID) *tools.Toolbox {
	f.t.Helper()
	var m chat.Message
	err := db.WithUserTx(f.ctx, f.pool, uid, func(tx pgx.Tx) (err error) {
		m, err = chat.AppendMessage(f.ctx, tx, uid, convID, "user", "記帳", nil, nil, "")
		return err
	})
	testdb.Require(f.t, err == nil, "append message: %v", err)
	tb := tools.New(f.pool, f.ev, uid, m.ID)
	tb.ConversationID = convID
	tb.Refs = refs.New(convID, uid)
	return tb
}

// newConversation 建立 uid 的新對話。
func (f *fixture) newConversation(uid uuid.UUID) uuid.UUID {
	f.t.Helper()
	c, err := (&chat.Service{Pool: f.pool}).CreateConversation(f.ctx, uid, "scripted")
	testdb.Require(f.t, err == nil, "create conversation: %v", err)
	return c.ID
}

func (f *fixture) category(uid uuid.UUID, kind categories.Kind, name string) uuid.UUID {
	f.t.Helper()
	c, err := (&categories.Service{Pool: f.pool}).Create(f.ctx, uid, categories.CreateInput{Kind: kind, Name: name})
	testdb.Require(f.t, err == nil, "create category: %v", err)
	return c.ID
}

func (f *fixture) record(uid uuid.UUID, on, lines string, confirm bool) events.Event {
	f.t.Helper()
	ev, err := f.ev.CreateDraft(f.ctx, uid, events.CreateInput{
		Kind: "general", OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	if confirm {
		ev, err = f.ev.Confirm(f.ctx, uid, ev.ID)
		testdb.Require(f.t, err == nil, "confirm: %v", err)
	}
	return ev
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	ae, ok := err.(*apperr.Error)
	testdb.Require(t, ok && ae.Code == code, "got %v, want %s", err, code)
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	testdb.Require(t, err == nil, "marshal: %v", err)
	return string(b)
}

// 工具回傳的數字與直接呼叫 reports.Service 相同。
func TestTools_PivotAndBudgetBalances(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	budget := f.category(f.uid, categories.KindBudget, "生活費")
	salary := f.category(f.uid, categories.KindIncome, "薪資")
	f.record(f.uid, "2026-03-01", fmt.Sprintf(`{"incomes":[{"amount":"1000","category_id":"%s"}],"budget_entries":[{"budget_id":"%s","amount":"1000","kind":"allocation"}]}`, salary, budget), true)
	f.record(f.uid, "2026-03-02", fmt.Sprintf(`{"expenses":[{"amount":"350","merchant":"全聯","category_id":"%s","tag_ids":[]}]}`, food), true)
	f.record(f.uid, "2026-03-03", fmt.Sprintf(`{"expenses":[{"amount":"120","category_id":"%s","tag_ids":[]}]}`, food), true)
	f.record(f.uid, "2026-03-04", fmt.Sprintf(`{"expenses":[{"amount":"80","category_id":"%s","tag_ids":[]}]}`, food), false)

	rep := &reports.Service{Pool: f.pool}
	want, err := (&pivot.Service{Pool: f.pool}).Pivot(f.ctx, f.uid, pivot.PivotQuery{From: "2026-01-01", To: "2026-12-31",
		Rows: []pivot.Dim{pivot.DimMonth}, Cols: []pivot.Dim{pivot.DimCategory}, CategoryIDs: []uuid.UUID{food}})
	testdb.Require(t, err == nil, "direct pivot: %v", err)
	got, err := f.tb.Pivot(f.ctx, tools.PivotArgs{From: "2026-01-01", To: "2026-12-31",
		Rows: []string{"month"}, Cols: []string{"category"}, CategoryIDs: []string{food.String()}})
	testdb.Require(t, err == nil, "tool pivot: %v", err)
	testdb.Require(t, jsonOf(t, got) == jsonOf(t, want), "pivot got %s want %s", jsonOf(t, got), jsonOf(t, want))
	testdb.Require(t, got.Total.String() == "470" && got.Excluded.DraftCount == 1, "pivot %+v", got)

	wantB, err := rep.BudgetBalances(f.ctx, f.uid, "2026-03-31")
	testdb.Require(t, err == nil, "direct budgets: %v", err)
	gotB, err := f.tb.BudgetBalances(f.ctx, tools.AsOfArgs{AsOf: "2026-03-31"})
	testdb.Require(t, err == nil, "tool budgets: %v", err)
	testdb.Require(t, jsonOf(t, gotB) == jsonOf(t, wantB), "budgets got %s want %s", jsonOf(t, gotB), jsonOf(t, wantB))

	// 搜尋與其他查詢工具可正常呼叫。
	hits, err := f.tb.SearchRecords(f.ctx, tools.SearchRecordsArgs{From: "2026-03-01", To: "2026-03-31", Keyword: "全聯", MinAmount: "300"})
	testdb.Require(t, err == nil && len(hits.Hits) == 1 && hits.Hits[0].Amount.String() == "350", "search %+v %v", hits, err)
	_, err = f.tb.SearchRecords(f.ctx, tools.SearchRecordsArgs{From: "2026-03-01", To: "2026-03-31", MinAmount: "abc"})
	wantCode(t, err, "invalid")
	cats, err := f.tb.ListCategories(f.ctx, tools.ListCategoriesArgs{})
	testdb.Require(t, err == nil && len(cats.Categories) == 3, "categories %+v %v", cats, err)
	cats, err = f.tb.ListCategories(f.ctx, tools.ListCategoriesArgs{Kind: "expense"})
	testdb.Require(t, err == nil && len(cats.Categories) == 1 && cats.Categories[0].Name == "伙食", "expense categories %+v %v", cats, err)
	_, err = f.tb.ListCategories(f.ctx, tools.ListCategoriesArgs{Kind: "bogus"})
	wantCode(t, err, "invalid")
	evs, err := f.tb.ListEvents(f.ctx, tools.ListEventsArgs{Status: "draft"})
	testdb.Require(t, err == nil && len(evs.Events) == 1, "events %+v %v", evs, err)
	_, err = f.tb.GetEvent(f.ctx, tools.GetEventArgs{ID: "not-a-uuid"})
	wantCode(t, err, "invalid")
}

// A 的 Toolbox 查 B 的事件 → not_found。
func TestTools_ForeignIDsNotFound(t *testing.T) {
	f := setup(t)
	other := testdb.NewUser(t, f.pool)
	food := f.category(other, categories.KindExpense, "伙食")
	theirs := f.record(other, "2026-03-02", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s","tag_ids":[]}]}`, food), false)

	// 自己的 Toolbox 看得到。
	own := tools.New(f.pool, f.ev, other, uuid.New())
	got, err := own.GetEvent(f.ctx, tools.GetEventArgs{ID: theirs.ID.String()})
	testdb.Require(t, err == nil && got.Event.ID == theirs.ID && got.Event.Payload["finance"] != nil, "own get %+v %v", got, err)

	_, err = f.tb.GetEvent(f.ctx, tools.GetEventArgs{ID: theirs.ID.String()})
	wantCode(t, err, "not_found")

	hits, err := f.tb.SearchRecords(f.ctx, tools.SearchRecordsArgs{From: "2026-03-01", To: "2026-03-31", IncludeDrafts: true})
	testdb.Require(t, err == nil && len(hits.Hits) == 0, "search %+v %v", hits, err)
}

type runner interface {
	Run(ctx agent.Context, args any) (map[string]any, error)
}

type declarer interface {
	Declaration() *genai.FunctionDeclaration
}

// fakeCtx 只提供 functiontool.Run 會用到的方法。
type fakeCtx struct{ agent.Context }

func (fakeCtx) Deadline() (time.Time, bool)                          { return time.Time{}, false }
func (fakeCtx) Done() <-chan struct{}                                { return nil }
func (fakeCtx) Err() error                                           { return nil }
func (fakeCtx) Value(any) any                                        { return nil }
func (fakeCtx) ToolConfirmation() *toolconfirmation.ToolConfirmation { return nil }

// 從系統提示搬進來的工具專屬說明要留在工具描述裡。
func TestToolDescriptions_CarryMovedGuidance(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	desc := map[string]string{}
	for _, tl := range ts {
		desc[tl.Name()] = tl.Description()
	}
	check := map[string][]string{
		"create_draft":              {"possible_duplicates", "網銀", "asset_class", "new_instrument", "發票", "currency", "fx_rate", "備註", "同幣別的預算", "兩邊金額", "全為負數", "全為正數"},
		"replace_draft":             {"asset_class", "fx_rate", "全為負數"},
		"budget_balances":           {"依幣別分列", "draft_amounts", "不跨幣別相加"},
		"propose_settings_change":   {"currency"},
		"fx_rate":                   {"台幣", "最近一筆"},
		"propose_snapshot_revision": {"source=computed", "確認更新", "先補登", "不代表快照已更新"},
	}
	for name, wants := range check {
		for _, w := range wants {
			testdb.Require(t, strings.Contains(desc[name], w), "%s 描述缺少 %q", name, w)
		}
	}
	// budget_balances 不回傳換算後的台幣合計，描述不可宣稱有
	testdb.Require(t, !strings.Contains(desc["budget_balances"], "台幣合計"), "budget_balances 描述不應宣稱有台幣合計：%s", desc["budget_balances"])
}

func TestTools_ADKToolsBuildWithUniqueNames(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	want := []string{"list_categories", "list_accounts", "list_instruments", "list_budget_rules", "list_events",
		"get_event", "search_records", "pivot", "budget_balances", "account_balances", "investments_summary",
		"net_worth", "net_worth_change", "fx_rate",
		"create_draft", "replace_draft", "discard_draft", "propose_amendment", "find_batch_candidates", "propose_batch_edit", "propose_settings_change", "propose_snapshot_revision",
		"search_foods", "search_ingredients", "lookup_food_nutrition", "create_meal_draft", "search_meals", "nutrition_summary", "note_images", "view_images"}
	byName := map[string]bool{}
	for _, tl := range ts {
		testdb.Require(t, !byName[tl.Name()], "duplicate tool %s", tl.Name())
		byName[tl.Name()] = true
		testdb.Require(t, tl.Description() != "", "tool %s has no description", tl.Name())
		_, ok := tl.(declarer)
		testdb.Require(t, ok, "tool %s has no declaration", tl.Name())
	}
	for _, n := range want {
		testdb.Require(t, byName[n], "missing tool %s", n)
	}
	testdb.Require(t, len(ts) == len(want), "got %d tools", len(ts))
	testdb.Require(t, !byName["list_metrics"] && !byName["evaluate_metric"], "指標工具已移除")
	testdb.Require(t, !byName["unallocated"], "unallocated 工具已移除")

	find := func(name string) any {
		for _, tl := range ts {
			if tl.Name() == name {
				return tl
			}
		}
		return nil
	}
	// 模型看到的參數：ID 與金額都是字串，且帶有描述。
	params := jsonOf(t, find("get_event").(declarer).Declaration().ParametersJsonSchema)
	var schema struct {
		Properties map[string]struct {
			Type        any    `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	testdb.Require(t, json.Unmarshal([]byte(params), &schema) == nil, "schema %s", params)
	testdb.Require(t, schema.Properties["id"].Type == "string" && schema.Properties["id"].Description != "", "get_event schema %s", params)
	params = jsonOf(t, find("search_records").(declarer).Declaration().ParametersJsonSchema)
	schema.Properties, schema.Required = nil, nil
	testdb.Require(t, json.Unmarshal([]byte(params), &schema) == nil, "schema %s", params)
	testdb.Require(t, schema.Properties["min_amount"].Type == "string" && len(schema.Required) == 2, "search_records schema %s", params)
	params = jsonOf(t, find("search_meals").(declarer).Declaration().ParametersJsonSchema)
	schema.Properties, schema.Required = nil, nil
	testdb.Require(t, json.Unmarshal([]byte(params), &schema) == nil, "schema %s", params)
	slices.Sort(schema.Required)
	testdb.Require(t, slices.Equal(schema.Required, []string{"from", "to"}), "search_meals schema %s", params)

	// 經由 ADK 執行：模型給的參數轉成 Go 型別、結果轉成 map；錯誤原樣回傳。
	res, err := find("list_categories").(runner).Run(fakeCtx{}, map[string]any{})
	testdb.Require(t, err == nil && res["categories"] != nil, "run list_categories %v %v", res, err)
	_, err = find("get_event").(runner).Run(fakeCtx{}, map[string]any{"id": f.shownCode("e1", "e", uuid.New())})
	wantCode(t, err, "not_found")
}

func (f *fixture) rates(rs ...market.Rate) {
	f.t.Helper()
	_, err := (&market.Store{Pool: f.pool}).UpsertRates(f.ctx, rs)
	testdb.Require(f.t, err == nil, "upsert rates: %v", err)
}

func TestFxRate_Latest(t *testing.T) {
	f := setup(t)
	f.rates(market.Rate{Pair: "USDTWD", Date: "2026-11-01", Rate: decimal.RequireFromString("31.5"), Source: "test"},
		market.Rate{Pair: "USDTWD", Date: "2026-11-05", Rate: decimal.RequireFromString("32.1"), Source: "test"})
	res, err := f.tb.FxRate(f.ctx, tools.FxRateArgs{Currency: "USD", AsOf: "2026-11-10"})
	testdb.Require(t, err == nil, "fx_rate: %v", err)
	testdb.Require(t, res.Pair == "USDTWD" && res.Rate.String() == "32.1" && res.Date == "2026-11-05", "res %+v", res)
}

func TestFxRate_NormalizesAndRejectsUnsupported(t *testing.T) {
	f := setup(t)
	f.rates(market.Rate{Pair: "USDTWD", Date: "2026-11-05", Rate: decimal.RequireFromString("32.1"), Source: "test"})
	res, err := f.tb.FxRate(f.ctx, tools.FxRateArgs{Currency: " usd ", AsOf: "2026-11-10"})
	testdb.Require(t, err == nil && res.Pair == "USDTWD" && res.Rate.String() == "32.1", "lower-case usd: %+v %v", res, err)
	for _, c := range []string{"", "twd", "JPY", "eur", "US"} {
		_, err := f.tb.FxRate(f.ctx, tools.FxRateArgs{Currency: c, AsOf: "2026-11-10"})
		wantCode(t, err, "invalid")
		var ae *apperr.Error
		testdb.Require(t, errors.As(err, &ae) && ae.Field == "currency" && strings.Contains(ae.Message, "USD"), "%q: %v", c, err)
	}
}

func TestFxRate_NoRate(t *testing.T) {
	f := setup(t)
	_, err := f.tb.FxRate(f.ctx, tools.FxRateArgs{Currency: "USD", AsOf: "2026-11-10"})
	wantCode(t, err, "not_found")
	_, err = f.tb.FxRate(f.ctx, tools.FxRateArgs{Currency: "TWD", AsOf: "2026-11-10"})
	wantCode(t, err, "invalid")
}

// search_records 附上所有符合明細的合計（不受 limit 影響）並標示明細是否被截斷；pivot 可用關鍵字篩選。
func TestTools_SearchTotalsAndPivotKeyword(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	for i, amt := range []string{"41", "55", "38"} {
		f.record(f.uid, fmt.Sprintf("2026-05-0%d", i+1), fmt.Sprintf(`{"expenses":[{"amount":"%s","item":"點心","category_id":"%s","tag_ids":[]}]}`, amt, food), true)
	}
	f.record(f.uid, "2026-05-09", fmt.Sprintf(`{"expenses":[{"amount":"120","item":"午餐","category_id":"%s","tag_ids":[]}]}`, food), true)

	res, err := f.tb.SearchRecords(f.ctx, tools.SearchRecordsArgs{From: "2026-01-01", To: "2026-12-31", Keyword: "點心", Limit: 2})
	testdb.Require(t, err == nil, "search: %v", err)
	testdb.Require(t, len(res.Hits) == 2 && res.Truncated, "hits %d truncated %v", len(res.Hits), res.Truncated)
	testdb.Require(t, len(res.Totals) == 1 && res.Totals[0].Count == 3 && res.Totals[0].Amount.String() == "134", "totals %+v", res.Totals)

	res, err = f.tb.SearchRecords(f.ctx, tools.SearchRecordsArgs{From: "2026-01-01", To: "2026-12-31", Keyword: "點心"})
	testdb.Require(t, err == nil && len(res.Hits) == 3 && !res.Truncated, "untruncated %+v %v", res, err)

	pv, err := f.tb.Pivot(f.ctx, tools.PivotArgs{From: "2026-01-01", To: "2026-12-31", Keyword: "點心"})
	testdb.Require(t, err == nil && pv.Total.String() == "134" && pv.Basis.LineCount == 3, "pivot %+v %v", pv, err)

	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	for _, tl := range ts {
		if tl.Name() == "search_records" {
			testdb.Require(t, strings.Contains(tl.Description(), "totals") && strings.Contains(tl.Description(), "truncated"), "search_records 描述：%s", tl.Description())
		}
	}
}

func TestTools_PivotCellLimit(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	for _, on := range []string{"2026-03-01", "2026-03-02", "2026-03-03"} {
		f.record(f.uid, on, fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s","tag_ids":[]}]}`, food), true)
	}
	args := tools.PivotArgs{From: "2026-03-01", To: "2026-03-31", Rows: []string{"day"}}
	defer tools.SetMaxPivotCells(3)()
	got, err := f.tb.Pivot(f.ctx, args)
	testdb.Require(t, err == nil && len(got.Cells) == 3, "at limit: %+v %v", got, err)

	tools.SetMaxPivotCells(2)
	_, err = f.tb.Pivot(f.ctx, args)
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "結果共 3 格，超過上限 2 格"), "message = %v", err)
	// 格數由期間與所有維度共同決定，不指向單一欄位。
	testdb.Require(t, err.(*apperr.Error).Field == "", "field = %q", err.(*apperr.Error).Field)

	args.Measure = "count"
	_, err = f.tb.Pivot(f.ctx, args)
	wantCode(t, err, "invalid")
}

// AI 的樞紐查詢不回傳 row_meta，避免增加 token。
func TestPivot_ToolStripsRowMeta(t *testing.T) {
	f := setup(t)
	food := f.category(f.uid, categories.KindExpense, "伙食")
	f.record(f.uid, "2026-03-02", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s","tag_ids":[]}]}`, food), true)
	direct, err := (&pivot.Service{Pool: f.pool}).Pivot(f.ctx, f.uid, pivot.PivotQuery{From: "2026-01-01", To: "2026-12-31",
		Rows: []pivot.Dim{pivot.DimCategory}})
	testdb.Require(t, err == nil && direct.RowMeta != nil, "direct pivot should have row_meta: %v", err)
	got, err := f.tb.Pivot(f.ctx, tools.PivotArgs{From: "2026-01-01", To: "2026-12-31", Rows: []string{"category"}})
	testdb.Require(t, err == nil, "tool pivot: %v", err)
	testdb.Require(t, got.RowMeta == nil, "row_meta %+v", got.RowMeta)
}

func TestSearchRecordsResult_JSONIsTabular(t *testing.T) {
	hit := reports.SearchHit{
		EventID: uuid.New(), LineID: uuid.New(), Type: "expense", Status: "confirmed",
		OccurredOn: "2026-03-05", Amount: decimal.RequireFromString("15400"), Currency: "TWD",
		Merchant: "復健科", Item: "手腕 PRP", Note: "", CategoryName: "醫療", AccountName: "現金",
	}
	res := tools.SearchRecordsResult{Hits: []reports.SearchHit{hit}, Totals: []reports.SearchTotal{}, Truncated: true}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["hits"]; ok {
		t.Fatalf("不應有 hits 鍵：%s", b)
	}
	wantCols := []any{"line_id", "event_id", "type", "occurred_on", "amount", "currency", "merchant", "item", "note", "category", "account", "status"}
	if !slices.Equal(m["columns"].([]any), wantCols) {
		t.Fatalf("columns = %v", m["columns"])
	}
	rows := m["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("rows 長度 = %d", len(rows))
	}
	row := rows[0].([]any)
	wantRow := []any{hit.LineID.String(), hit.EventID.String(), "expense", "2026-03-05", "15400", "TWD",
		"復健科", "手腕 PRP", "", "醫療", "現金", "confirmed"}
	if !slices.Equal(row, wantRow) {
		t.Fatalf("row = %v，應為 %v", row, wantRow)
	}
	if _, ok := m["totals"]; !ok {
		t.Fatal("缺少 totals")
	}
	if m["truncated"] != true {
		t.Fatalf("truncated = %v", m["truncated"])
	}

	b, err = json.Marshal(tools.SearchRecordsResult{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"rows":[]`) {
		t.Fatalf("空結果的 rows 應為 []：%s", b)
	}
}

// AI 工具的投資總覽只回 Summary，不含供總覽投資組合分頁與標的頁使用的 markets。
func TestTools_InvestmentsSummaryOmitsMarkets(t *testing.T) {
	f := setup(t)
	res, err := f.tb.InvestmentsSummary(f.ctx, tools.AsOfArgs{AsOf: "2026-11-18"})
	testdb.Require(t, err == nil, "investments summary: %v", err)
	out := jsonOf(t, res)
	testdb.Require(t, strings.Contains(out, `"baskets"`) && !strings.Contains(out, `"markets"`), "output %s", out)
}
