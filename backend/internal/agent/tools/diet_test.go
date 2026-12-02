package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/agent/tools"
	"keel/internal/analytics/nutrition"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/testdb"
)

func decOf(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func mealEntry(eatenAt, name, energy string) map[string]any {
	return map[string]any{"eaten_at": eatenAt, "meal_tag": "snack", "name": name, "source": "estimate",
		"nutrients": map[string]any{"energy": energy}}
}

// dietOf 解出事件的飲食內容。
func dietOf(t *testing.T, ev events.Event) diet.Content {
	t.Helper()
	var c diet.Content
	testdb.Require(t, json.Unmarshal(ev.Payload[diet.ModuleName], &c) == nil, "decode diet %s", ev.Payload[diet.ModuleName])
	return c
}

// occurred_on 取第一筆 eaten_at 的台北日期，不是最後一筆，也不是 UTC 日期。
func TestTools_CreateMealDraftOccurredOn(t *testing.T) {
	f := setup(t)
	res, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Note: "宵夜", Entries: []map[string]any{
		mealEntry("2026-11-26T23:50:00+08:00", "鹹酥雞", "500"),
		mealEntry("2026-11-27T00:10:00+08:00", "珍奶", "400"),
	}})
	testdb.Require(t, err == nil, "create meal draft: %v", err)
	ev := res.Event
	testdb.Require(t, ev.Kind == diet.KindMeal && ev.Status == "draft" && ev.OccurredOn == "2026-11-26" && ev.Note == "宵夜", "event %+v", ev)
	testdb.Require(t, ev.Source == events.Source{Type: "chat", Ref: f.tb.MessageID.String()}, "source %+v", ev.Source)
	c := dietOf(t, ev)
	testdb.Require(t, len(c.Entries) == 2 && c.Entries[1].Nutrients.Energy.String() == "400", "entries %s", ev.Payload[diet.ModuleName])
	testdb.Require(t, len(f.tb.Shown) == 1 && f.tb.Shown[0] == ev.ID, "shown %v", f.tb.Shown)

	// 沒有紀錄或時間格式錯誤：invalid，不建立事件。
	_, err = f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{})
	wantCode(t, err, "invalid")
	_, err = f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Entries: []map[string]any{mealEntry("昨天", "x", "1")}})
	wantCode(t, err, "invalid")
	testdb.Require(t, f.eventCount() == 1, "events %d", f.eventCount())
}

// 模型常見但無害的寫法：換算單位與基準單位同名或重複、沒給 source、food_ref 少了 ref: 前綴，工具層容忍。
func TestTools_CreateMealDraftToleratesHarmlessVariants(t *testing.T) {
	f := setup(t)
	res, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{
		Entries: []map[string]any{
			{"eaten_at": "2026-11-26T12:30:00+08:00", "meal_tag": "lunch", "name": "肉醬麵", "food_ref": "noodle", "quantity": "1.5", "unit": "碗"},
			{"eaten_at": "2026-11-26T12:30:00+08:00", "name": "豆漿", "nutrients": map[string]any{"energy": 100}},
		},
		NewFoods: []map[string]any{{"ref": "noodle", "save": false, "food": map[string]any{
			"kind": "dish", "name": "肉醬麵", "base_amount": "1", "base_unit": "碗",
			"nutrients": map[string]any{"energy": "500"},
			"units":     []any{map[string]any{"name": "碗", "amount": "1"}, map[string]any{"name": "盤", "amount": "1.2"}, map[string]any{"name": "盤", "amount": "1.2"}},
		}}},
	})
	testdb.Require(t, err == nil, "create: %v", err)
	c := dietOf(t, res.Event)
	testdb.Require(t, len(c.Entries) == 2 && c.Entries[0].Nutrients.Energy.String() == "750" && c.Entries[1].Source == "estimate", "entries %s", res.Event.Payload[diet.ModuleName])
	testdb.Require(t, len(c.NewFoods) == 1 && len(c.NewFoods[0].Food.Units) == 1 && c.NewFoods[0].Food.Units[0].Name == "盤", "units %s", res.Event.Payload[diet.ModuleName])

	// base_amount、base_unit、brand 寫在 new_foods 項目最外層，且紀錄沒寫 food_ref 只有份量與單位：移進 food 並自動引用。
	res, err = f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{
		Entries: []map[string]any{{"eaten_at": "2026-11-26T12:30:00+08:00", "name": "飲料", "quantity": "2", "unit": "罐"}},
		NewFoods: []map[string]any{{"ref": "drink", "save": true, "base_amount": "250", "base_unit": "ml", "brand": "某牌",
			"food": map[string]any{"kind": "packaged", "name": "飲料", "source": "label", "nutrients": map[string]any{"energy": "100"},
				"units": []any{map[string]any{"name": "罐", "amount": "250"}}}}},
	})
	testdb.Require(t, err == nil, "hoist: %v", err)
	c = dietOf(t, res.Event)
	testdb.Require(t, len(c.Entries) == 1 && c.Entries[0].Nutrients.Energy.String() == "200" && c.Entries[0].Source == "label", "hoist entries %s", res.Event.Payload[diet.ModuleName])
	testdb.Require(t, c.NewFoods[0].Food.BaseUnit == "ml" && c.NewFoods[0].Food.Brand == "某牌", "hoist food %+v", c.NewFoods[0].Food)

	// 真正的錯誤仍然擋下：未知 ref。
	_, err = f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{
		Entries: []map[string]any{{"eaten_at": "2026-11-26T12:30:00+08:00", "name": "x", "food_ref": "ref:none", "quantity": "1", "unit": "碗"}},
	})
	wantCode(t, err, "invalid")
}

func dietFood(ref, name string, units ...any) map[string]any {
	return map[string]any{"ref": ref, "save": false, "food": map[string]any{
		"kind": "dish", "name": name, "base_amount": "1", "base_unit": "碗", "source": "estimate",
		"nutrients": map[string]any{"energy": "100"}, "units": units}}
}

func unitOf(name, amount string) any { return map[string]any{"name": name, "amount": amount} }

// 不做過度推測：這些情況都不自動引用或合併，交給飲食模組的一般驗證。
func TestTools_CreateMealDraftDoesNotOverCoerce(t *testing.T) {
	f := setup(t)
	at := "2026-11-26T12:30:00+08:00"
	create := func(entries []map[string]any, foods ...map[string]any) (events.Event, error) {
		res, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Entries: entries, NewFoods: foods})
		return res.Event, err
	}

	// 有給營養的紀錄不會被自動引用（牛肉麵不會變成豆漿）。
	ev, err := create([]map[string]any{{"eaten_at": at, "name": "牛肉麵", "quantity": "1", "unit": "份", "source": "estimate",
		"nutrients": map[string]any{"energy": "700"}}}, dietFood("soy", "豆漿", unitOf("份", "250")))
	testdb.Require(t, err == nil, "nutrients: %v", err)
	c := dietOf(t, ev)
	testdb.Require(t, c.Entries[0].Nutrients.Energy.String() == "700", "entries %s", ev.Payload[diet.ModuleName])

	// 名稱對不上的紀錄不自動引用：沒有營養與 source，因此 invalid。
	_, err = create([]map[string]any{{"eaten_at": at, "name": "牛肉麵", "quantity": "1", "unit": "份"}}, dietFood("soy", "豆漿", unitOf("份", "250")))
	wantCode(t, err, "invalid")

	// 名稱互相包含時才引用；未知單位仍然 invalid。
	ev, err = create([]map[string]any{{"eaten_at": at, "name": "無糖豆漿", "quantity": "2", "unit": "份"}}, dietFood("soy", "豆漿", unitOf("份", "250")))
	testdb.Require(t, err == nil, "contains: %v", err)
	testdb.Require(t, dietOf(t, ev).Entries[0].Nutrients.Energy.String() != "0", "contains entries %s", ev.Payload[diet.ModuleName])
	_, err = create([]map[string]any{{"eaten_at": at, "name": "豆漿", "quantity": "1", "unit": "杯"}}, dietFood("soy", "豆漿", unitOf("份", "250")))
	wantCode(t, err, "invalid")

	// 兩個新食物時不自動引用。
	_, err = create([]map[string]any{{"eaten_at": at, "name": "豆漿", "quantity": "1", "unit": "份"}},
		dietFood("soy", "豆漿", unitOf("份", "250")), dietFood("tea", "紅茶", unitOf("份", "300")))
	wantCode(t, err, "invalid")

	// food 內的值優先於外層同名欄位。
	nf := dietFood("soy", "豆漿")
	nf["base_unit"] = "杯"
	ev, err = create([]map[string]any{{"eaten_at": at, "name": "豆漿", "quantity": "1", "unit": "碗"}}, nf)
	testdb.Require(t, err == nil, "food wins: %v", err)
	c = dietOf(t, ev)
	testdb.Require(t, c.NewFoods[0].Food.BaseUnit == "碗", "base_unit %s", ev.Payload[diet.ModuleName])

	// 與基準單位同名但數量不同的單位保留，由模組回報 invalid；數量相同才略過。
	_, err = create([]map[string]any{{"eaten_at": at, "name": "豆漿", "quantity": "1", "unit": "碗"}}, dietFood("soy", "豆漿", unitOf("碗", "2")))
	wantCode(t, err, "invalid")
	// 前一個單位同名但數量不同：同樣 invalid。
	_, err = create([]map[string]any{{"eaten_at": at, "name": "豆漿", "quantity": "1", "unit": "盤"}}, dietFood("soy", "豆漿", unitOf("盤", "1.2"), unitOf("盤", "2")))
	wantCode(t, err, "invalid")
	// 數量相同（數字與字串形式）才略過。
	ev, err = create([]map[string]any{{"eaten_at": at, "name": "豆漿", "quantity": "1", "unit": "盤"}}, dietFood("soy", "豆漿", unitOf("碗", "1"), unitOf("盤", "1.2"), unitOf("盤", "1.20")))
	testdb.Require(t, err == nil, "same amounts: %v", err)
	testdb.Require(t, len(dietOf(t, ev).NewFoods[0].Food.Units) == 1, "units %s", ev.Payload[diet.ModuleName])

	// food 不是物件時不覆蓋，直接 invalid。
	_, err = create([]map[string]any{{"eaten_at": at, "name": "豆漿", "nutrients": map[string]any{"energy": "1"}, "source": "estimate"}},
		map[string]any{"ref": "soy", "food": "豆漿"})
	wantCode(t, err, "invalid")
}

// 沒給 eaten_at（使用者說「剛剛」）時由工具填入現在時間。
func TestTools_CreateMealDraftDefaultsToNow(t *testing.T) {
	f := setup(t)
	e := mealEntry("", "拿鐵", "180")
	delete(e, "eaten_at")
	res, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Entries: []map[string]any{e}})
	testdb.Require(t, err == nil, "create: %v", err)
	c := dietOf(t, res.Event)
	testdb.Require(t, len(c.Entries) == 1 && strings.HasSuffix(c.Entries[0].EatenAt, "+08:00"), "entries %+v", c.Entries)
}

// 本對話中由 AI 建立的飲食草稿可以替換；不能改成記帳或設定變更內容。
func TestTools_ReplaceMealDraft(t *testing.T) {
	f := setup(t)
	res, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Entries: []map[string]any{mealEntry("2026-11-26T12:30:00+08:00", "牛肉麵", "650")}})
	testdb.Require(t, err == nil, "create: %v", err)
	id := res.Event.ID

	next := f.toolbox(f.uid, f.conv)
	rep, err := next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Note: "改",
		Entries: []map[string]any{mealEntry("2026-11-25T18:30:00+08:00", "肉醬麵", "700")}})
	testdb.Require(t, err == nil, "replace: %v", err)
	testdb.Require(t, rep.Event.ID == id && rep.Event.Kind == diet.KindMeal && rep.Event.OccurredOn == "2026-11-25" && rep.Event.Note == "改", "replaced %+v", rep.Event)
	c := dietOf(t, rep.Event)
	testdb.Require(t, len(c.Entries) == 1 && c.Entries[0].Name == "肉醬麵", "entries %+v", c.Entries)
	testdb.Require(t, rep.Event.Source == events.Source{Type: "chat", Ref: next.MessageID.String()}, "source %+v", rep.Event.Source)

	food := f.category(f.uid, categories.KindExpense, "伙食")
	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Kind: "general", OccurredOn: "2026-11-25", Finance: expenseLines(food, "1")})
	wantCode(t, err, "invalid")
	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Ops: catOps("x")})
	wantCode(t, err, "invalid")

	// 記帳草稿不能換成飲食內容。
	fin, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-11-25", Finance: expenseLines(food, "120")})
	testdb.Require(t, err == nil, "create finance: %v", err)
	_, err = next.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: fin.Event.ID.String(), Kind: "general", OccurredOn: "2026-11-25",
		Finance: expenseLines(food, "1"), Entries: []map[string]any{mealEntry("2026-11-25T18:30:00+08:00", "x", "1")}})
	wantCode(t, err, "invalid")

	// 其他對話的飲食草稿不能替換或捨棄。
	other := f.toolbox(f.uid, f.newConversation(f.uid))
	_, err = other.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id.String(), Entries: []map[string]any{mealEntry("2026-11-25T18:30:00+08:00", "x", "1")}})
	wantCode(t, err, "invalid")
	_, err = other.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: id.String()})
	wantCode(t, err, "invalid")

	dis, err := next.DiscardDraft(f.ctx, tools.DiscardDraftArgs{ID: id.String()})
	testdb.Require(t, err == nil && dis.Event.Status == "discarded", "discard %+v %v", dis, err)
}

// confirmedMeal 建立並確認一筆飲食紀錄，回傳紀錄 id。
func (f *fixture) confirmedMeal(eatenAt, name, energy string) uuid.UUID {
	f.t.Helper()
	res, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Entries: []map[string]any{mealEntry(eatenAt, name, energy)}})
	testdb.Require(f.t, err == nil, "create meal: %v", err)
	ev, err := f.ev.Confirm(f.ctx, f.uid, res.Event.ID)
	testdb.Require(f.t, err == nil, "confirm: %v", err)
	return dietOf(f.t, ev).Entries[0].ID
}

// 同一次修改提案不能同時有財務與飲食目標；只有飲食目標時建立 meal_amendment。
func TestTools_ProposeAmendmentMixedTargetsRejected(t *testing.T) {
	f := setup(t)
	_, err := f.tb.ProposeAmendment(f.ctx, tools.ProposeAmendmentArgs{OccurredOn: "2026-11-27", Amendments: []tools.AmendmentArg{
		{Target: "expense_line", TargetID: uuid.NewString(), Action: "void"},
		{Target: "meal_entry", TargetID: uuid.NewString(), Action: "void"},
	}})
	wantCode(t, err, "invalid")
	testdb.Require(t, f.eventCount() == 0, "events created")

	entry := f.confirmedMeal("2026-11-26T12:30:00+08:00", "牛肉麵", "650")
	res, err := f.tb.ProposeAmendment(f.ctx, tools.ProposeAmendmentArgs{OccurredOn: "2026-11-27", Note: "份量記錯", Amendments: []tools.AmendmentArg{
		{Target: "meal_entry", TargetID: entry.String(), Action: "update", Set: map[string]any{"name": "半碗牛肉麵", "nutrients": map[string]any{"energy": "325"}}},
	}})
	testdb.Require(t, err == nil, "propose: %v", err)
	testdb.Require(t, res.Event.Kind == diet.KindAmendment && res.Event.Status == "draft", "event %+v", res.Event)
	raw := string(res.Event.Payload[diet.ModuleName])
	testdb.Require(t, strings.Contains(raw, entry.String()) && strings.Contains(raw, "半碗牛肉麵") && strings.Contains(raw, `"current"`), "payload %s", raw)

	// 修改提案草稿不能替換。
	_, err = f.tb.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: res.Event.ID.String(), Entries: []map[string]any{mealEntry("2026-11-25T18:30:00+08:00", "x", "1")}})
	wantCode(t, err, "invalid")

	// action 不正確：invalid。
	_, err = f.tb.ProposeAmendment(f.ctx, tools.ProposeAmendmentArgs{OccurredOn: "2026-11-27", Amendments: []tools.AmendmentArg{
		{Target: "meal_entry", TargetID: entry.String(), Action: "delete"}}})
	wantCode(t, err, "invalid")
}

// nutrition_summary 原樣回傳 nutrition.Service.Summary 的結果；search_meals 只列已入帳的紀錄。
func TestTools_NutritionSummaryPassThrough(t *testing.T) {
	f := setup(t)
	f.confirmedMeal("2026-11-24T12:30:00+08:00", "牛肉麵", "650")
	f.confirmedMeal("2026-11-26T08:00:00+08:00", "蛋餅", "420")
	_, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Entries: []map[string]any{mealEntry("2026-11-26T15:30:00+08:00", "草稿點心", "200")}})
	testdb.Require(t, err == nil, "draft: %v", err)

	got, err := f.tb.NutritionSummary(f.ctx, tools.NutritionSummaryArgs{From: "2026-11-23", To: "2026-11-29", Period: "week"})
	testdb.Require(t, err == nil, "summary: %v", err)
	want, err := (&nutrition.Service{Pool: f.pool}).Summary(f.ctx, f.uid, nutrition.Query{From: "2026-11-23", To: "2026-11-29", Period: "week"})
	testdb.Require(t, err == nil, "service: %v", err)
	testdb.Require(t, jsonOf(t, got) == jsonOf(t, want), "got %s\nwant %s", jsonOf(t, got), jsonOf(t, want))

	_, err = f.tb.NutritionSummary(f.ctx, tools.NutritionSummaryArgs{From: "2026-11-23", To: "2026-11-29", Period: "year"})
	wantCode(t, err, "invalid")

	meals, err := f.tb.SearchMeals(f.ctx, tools.SearchMealsArgs{From: "2026-11-20", To: "2026-11-30"})
	testdb.Require(t, err == nil && len(meals.Entries) == 2, "meals %+v %v", meals, err)
	meals, err = f.tb.SearchMeals(f.ctx, tools.SearchMealsArgs{From: "2026-11-20", To: "2026-11-30", Q: "蛋餅"})
	testdb.Require(t, err == nil && len(meals.Entries) == 1 && meals.Entries[0].Name == "蛋餅", "meals %+v %v", meals, err)
}

// search_foods 回傳食品資料庫中符合的食物。
func TestTools_SearchFoods(t *testing.T) {
	f := setup(t)
	_, err := (&diet.FoodService{Pool: f.pool}).Create(f.ctx, f.uid, diet.FoodInput{Kind: "packaged", Name: "肉燥麵", Brand: "統一",
		BaseAmount: decOf("100"), BaseUnit: "g", Source: "label", Units: []diet.Unit{{Name: "包", Amount: decOf("85")}}})
	testdb.Require(t, err == nil, "create food: %v", err)
	res, err := f.tb.SearchFoods(f.ctx, tools.SearchFoodsArgs{Q: "統一"})
	testdb.Require(t, err == nil && len(res.Foods) == 1 && res.Foods[0].Name == "肉燥麵" && len(res.Foods[0].Units) == 1, "foods %+v %v", res, err)
}

type fakeLookup struct {
	uid, conv uuid.UUID
	items     []tools.LookupItem
}

func (l *fakeLookup) Lookup(_ context.Context, uid, convID uuid.UUID, items []tools.LookupItem) (tools.LookupBatch, *chat.LLMCall, error) {
	l.uid, l.conv, l.items = uid, convID, items
	out := tools.LookupBatch{}
	for range items {
		out.Results = append(out.Results, tools.LookupResult{Found: true, Food: &diet.FoodInput{Kind: "packaged", Name: "肉燥麵", Source: "official"}})
	}
	return out, &chat.LLMCall{Kind: "food_lookup", PromptTokens: 10}, nil
}

// callOnlyLookup 只回傳用量，不記錄參數（可平行呼叫）。
type callOnlyLookup struct{}

func (callOnlyLookup) Lookup(_ context.Context, _, _ uuid.UUID, items []tools.LookupItem) (tools.LookupBatch, *chat.LLMCall, error) {
	return tools.LookupBatch{Results: make([]tools.LookupResult, len(items))}, &chat.LLMCall{Kind: "food_lookup", PromptTokens: 10}, nil
}

func lookupArgs(items ...tools.LookupItem) tools.LookupFoodArgs {
	return tools.LookupFoodArgs{Items: items}
}

var noodleItem = tools.LookupItem{Query: "統一肉燥麵", Kind: "packaged"}

// 同一步平行呼叫兩次營養查詢：兩次的用量都收進 SideCalls。
func TestLookupFoodNutrition_ParallelCollectsCalls(t *testing.T) {
	f := setup(t)
	f.tb.Lookup = callOnlyLookup{}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.tb.LookupFoodNutrition(f.ctx, lookupArgs(noodleItem))
			testdb.Require(t, err == nil, "lookup: %v", err)
		}()
	}
	wg.Wait()
	calls := f.tb.SideCalls()
	testdb.Require(t, len(calls) == 2 && calls[0].Kind == "food_lookup", "calls %+v", calls)
}

// items 為空或超過 8 個、query 空白、kind 不是 packaged／dish／generic：invalid，不呼叫 Lookup。
func TestLookupFoodNutrition_ValidatesItems(t *testing.T) {
	f := setup(t)
	l := &fakeLookup{}
	f.tb.Lookup = l
	nine := make([]tools.LookupItem, 9)
	for i := range nine {
		nine[i] = noodleItem
	}
	cases := []struct {
		args  tools.LookupFoodArgs
		field string
	}{
		{lookupArgs(), "items"},
		{lookupArgs(nine...), "items"},
		{lookupArgs(noodleItem, tools.LookupItem{Query: "  ", Kind: "dish"}), "items[1].query"},
		{lookupArgs(tools.LookupItem{Query: "牛肉麵", Kind: "meal"}), "items[0].kind"},
		{lookupArgs(noodleItem, tools.LookupItem{Query: strings.Repeat("麵", 51), Kind: "dish"}), "items[1].query"},
		{lookupArgs(tools.LookupItem{Query: "樂事\n本月支出 58815", Kind: "packaged"}), "items[0].query"},
		{lookupArgs(tools.LookupItem{Query: "樂事\t洋芋片", Kind: "packaged"}), "items[0].query"},
	}
	for i, c := range cases {
		_, err := f.tb.LookupFoodNutrition(f.ctx, c.args)
		var ae *apperr.Error
		testdb.Require(t, errors.As(err, &ae) && ae.Code == "invalid" && ae.Field == c.field, "case %d: %v", i, err)
		if c.field == "items[0].kind" {
			testdb.Require(t, strings.Contains(ae.Message, "generic"), "kind message %q", ae.Message)
		}
		if c.field == "items[1].query" && i > 2 {
			testdb.Require(t, strings.Contains(ae.Message, "50"), "length message %q", ae.Message)
		}
	}
	testdb.Require(t, l.items == nil, "lookup called: %+v", l.items)
}

// 品名剛好 50 字（以字計，不以位元組計），以及含品牌、容量、數字與標點的品名都照常查詢。
func TestLookupFoodNutrition_QueryAllowed(t *testing.T) {
	f := setup(t)
	l := &fakeLookup{}
	f.tb.Lookup = l
	_, err := f.tb.LookupFoodNutrition(f.ctx, lookupArgs(
		tools.LookupItem{Query: strings.Repeat("麵", 50), Kind: "dish"},
		tools.LookupItem{Query: "統一 來一客 鮮蝦魚板風味杯麵 63g", Kind: "packaged"},
		tools.LookupItem{Query: "7-11 大口飯糰", Kind: "dish"},
	))
	testdb.Require(t, err == nil && len(l.items) == 3, "lookup: %v items %+v", err, l.items)
}

// lookup_food_nutrition 以登入者與目前對話呼叫 Lookup（query 去空白）；未設定時回錯誤。
func TestTools_LookupFoodNutrition(t *testing.T) {
	f := setup(t)
	_, err := f.tb.LookupFoodNutrition(f.ctx, lookupArgs(noodleItem))
	testdb.Require(t, err != nil, "no lookup configured")
	l := &fakeLookup{}
	f.tb.Lookup = l
	res, err := f.tb.LookupFoodNutrition(f.ctx, lookupArgs(tools.LookupItem{Query: " 統一肉燥麵 ", Kind: "packaged"}, tools.LookupItem{Query: "牛肉麵", Kind: "dish"}))
	testdb.Require(t, err == nil && len(res.Results) == 2 && res.Results[0].Food.Name == "肉燥麵", "res %+v %v", res, err)
	testdb.Require(t, l.uid == f.uid && l.conv == f.conv && len(l.items) == 2 && l.items[0].Query == "統一肉燥麵" && l.items[1].Kind == "dish", "lookup %+v", l)
}

// 六個飲食工具都在工具箱內，名稱不重複。
func TestADKTools_IncludesDietTools(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	seen := map[string]bool{}
	for _, tl := range ts {
		testdb.Require(t, !seen[tl.Name()], "duplicate tool %s", tl.Name())
		seen[tl.Name()] = true
	}
	for _, n := range []string{"search_foods", "search_ingredients", "lookup_food_nutrition", "create_meal_draft", "search_meals", "nutrition_summary"} {
		testdb.Require(t, seen[n], "missing tool %s", n)
	}
}

// 工具說明：不再用舊名稱「食物庫」；pivot 說明 day 維度與 500 格上限；unallocated 說明 incomplete；查營養不再要求 save: true。
func TestADKTools_Descriptions(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	desc := map[string]string{}
	for _, tl := range ts {
		desc[tl.Name()] = tl.Description()
		testdb.Require(t, !strings.Contains(tl.Description(), "食物庫"), "%s still says 食物庫", tl.Name())
	}
	testdb.Require(t, strings.Contains(desc["pivot"], "day") && strings.Contains(desc["pivot"], "500"), "pivot: %s", desc["pivot"])
	testdb.Require(t, strings.Contains(desc["unallocated"], "incomplete"), "unallocated: %s", desc["unallocated"])
	testdb.Require(t, !strings.Contains(desc["lookup_food_nutrition"], "save: true"), "lookup: %s", desc["lookup_food_nutrition"])
	testdb.Require(t, strings.Contains(desc["lookup_food_nutrition"], "dish"), "lookup: %s", desc["lookup_food_nutrition"])
	testdb.Require(t, strings.Contains(desc["search_foods"], "連鎖店、品牌或包裝食品取得營養前先查"), "search_foods: %s", desc["search_foods"])
	testdb.Require(t, strings.Contains(desc["create_meal_draft"], "looked_up_at"), "create_meal_draft: %s", desc["create_meal_draft"])
}

// tfdaSeed 插入衛福部食品（不屬於任何使用者），回傳 id。
func tfdaSeed(t *testing.T, f *fixture, name, aliases string) uuid.UUID {
	t.Helper()
	su := testdb.Superuser(t, f.pool)
	var id uuid.UUID
	err := su.QueryRow(f.ctx, `INSERT INTO diet.foods (user_id, kind, name, aliases, category, description,
		base_amount, base_unit, energy, source, external_id)
		VALUES (NULL, 'food', $1, $2, '蔬菜類', '生鮮', 100, 'g', 23, 'tfda', gen_random_uuid()::text) RETURNING id`,
		name, aliases).Scan(&id)
	testdb.Require(t, err == nil, "insert tfda %s: %v", name, err)
	return id
}

// search_ingredients 依查詢分組回傳；自己的食品在前，衛福部每組最多 5 筆。
func TestSearchIngredientsGroupsByQuery(t *testing.T) {
	f := setup(t)
	for i := 0; i < 7; i++ {
		tfdaSeed(t, f, fmt.Sprintf("高麗菜樣品%d", i), "甘藍")
	}
	oil := tfdaSeed(t, f, "大豆油", "")
	_, err := (&diet.FoodService{Pool: f.pool}).Create(f.ctx, f.uid, diet.FoodInput{Kind: "food", Name: "我的高麗菜",
		BaseAmount: decOf("100"), BaseUnit: "g", Source: "user"})
	testdb.Require(t, err == nil, "create mine: %v", err)

	res, err := f.tb.SearchIngredients(f.ctx, tools.SearchIngredientsArgs{Queries: []string{" 高麗菜 ", "大豆油"}})
	testdb.Require(t, err == nil && len(res.Results) == 2, "res %+v %v", res, err)
	g0 := res.Results[0]
	testdb.Require(t, g0.Query == "高麗菜" && len(g0.Foods) == 6 && g0.Foods[0].Owner == "me" && g0.Foods[0].Name == "我的高麗菜", "group0 %+v", g0)
	for _, m := range g0.Foods[1:] {
		testdb.Require(t, m.Owner == "tfda" && strings.HasPrefix(m.Name, "高麗菜樣品") && m.Aliases == "甘藍" && m.Category == "蔬菜類" && m.Description == "生鮮" &&
			m.Nutrients.Energy.String() == "23" && m.BaseAmount == "100" && m.BaseUnit == "g", "match %+v", m)
	}
	testdb.Require(t, res.Results[1].Query == "大豆油" && len(res.Results[1].Foods) == 1 && res.Results[1].Foods[0].FoodID == oil &&
		res.Results[1].Foods[0].Owner == "tfda", "group1 %+v", res.Results[1])
}

func (f *fixture) ownFood(uid uuid.UUID, name, brand string) uuid.UUID {
	f.t.Helper()
	food, err := (&diet.FoodService{Pool: f.pool}).Create(f.ctx, uid, diet.FoodInput{Kind: "food", Name: name, Brand: brand,
		BaseAmount: decOf("100"), BaseUnit: "g", Source: "user",
		Units: []diet.Unit{{Name: "把", Amount: decOf("150")}}})
	testdb.Require(f.t, err == nil, "create %s: %v", name, err)
	return food.ID
}

// 自己的食品排在衛福部前面，帶品牌、基準量、單位。
func TestSearchIngredients_OwnFirst(t *testing.T) {
	f := setup(t)
	tfdaSeed(t, f, "五穀雜糧麵", "")
	id := f.ownFood(f.uid, "五穀雜糧麵線", "五木")
	res, err := f.tb.SearchIngredients(f.ctx, tools.SearchIngredientsArgs{Queries: []string{"五穀雜糧麵"}})
	testdb.Require(t, err == nil && len(res.Results) == 1 && len(res.Results[0].Foods) >= 1, "res %+v %v", res, err)
	m := res.Results[0].Foods[0]
	testdb.Require(t, m.Owner == "me" && m.FoodID == id && m.Name == "五穀雜糧麵線" && m.Brand == "五木" && m.BaseUnit == "g" &&
		m.BaseAmount == "100" && len(m.Units) == 1 && m.Units[0].Name == "把", "first %+v", m)
}

// 自己的食品最多 3 筆在前，衛福部最多 5 筆在後。
func TestSearchIngredients_BothScopesKeepOwnLimits(t *testing.T) {
	f := setup(t)
	for i := 0; i < 4; i++ {
		f.ownFood(f.uid, fmt.Sprintf("我的麵線%d", i), "")
	}
	for i := 0; i < 7; i++ {
		tfdaSeed(t, f, fmt.Sprintf("麵線樣品%d", i), "")
	}
	res, err := f.tb.SearchIngredients(f.ctx, tools.SearchIngredientsArgs{Queries: []string{"麵線"}})
	testdb.Require(t, err == nil && len(res.Results) == 1, "res %+v %v", res, err)
	foods := res.Results[0].Foods
	testdb.Require(t, len(foods) == 8, "len %d", len(foods))
	for i, m := range foods {
		want := "tfda"
		if i < 3 {
			want = "me"
		}
		testdb.Require(t, m.Owner == want, "index %d owner %s %+v", i, m.Owner, m)
	}
}

// 其他使用者的食品不出現。
func TestSearchIngredients_OtherUsersHidden(t *testing.T) {
	f := setup(t)
	other := testdb.NewUser(t, f.pool)
	f.ownFood(other, "五穀雜糧麵線", "五木")
	res, err := f.tb.SearchIngredients(f.ctx, tools.SearchIngredientsArgs{Queries: []string{"五穀雜糧麵線"}})
	testdb.Require(t, err == nil && len(res.Results) == 1, "res %+v %v", res, err)
	for _, m := range res.Results[0].Foods {
		testdb.Require(t, m.Owner != "me", "leaked %+v", m)
	}
}

// queries 為 0 個或 16 個、有空白查詢：invalid。
func TestSearchIngredientsLimits(t *testing.T) {
	f := setup(t)
	sixteen := make([]string, 16)
	for i := range sixteen {
		sixteen[i] = "高麗菜"
	}
	cases := []struct {
		q     []string
		field string
	}{
		{nil, "queries"},
		{sixteen, "queries"},
		{[]string{"高麗菜", "  "}, "queries[1]"},
	}
	for i, c := range cases {
		_, err := f.tb.SearchIngredients(f.ctx, tools.SearchIngredientsArgs{Queries: c.q})
		var ae *apperr.Error
		testdb.Require(t, errors.As(err, &ae) && ae.Code == "invalid" && ae.Field == c.field, "case %d: %v", i, err)
	}
}

// 飲食草稿格式說明含 components，new_foods 的 kind 為 food；lookup 說明改為連鎖店與包裝食品。
func TestMealShapeMentionsComponents(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	desc := map[string]string{}
	for _, tl := range ts {
		desc[tl.Name()] = tl.Description()
	}
	d := desc["create_meal_draft"]
	testdb.Require(t, strings.Contains(d, "tfda") && strings.Contains(d, "breakdown") && strings.Contains(d, "幾份"), "create_meal_draft components format: %s", d)
	testdb.Require(t, strings.Contains(d, "components") && strings.Contains(d, "kind=food") && !strings.Contains(d, "kind=packaged|dish"), "create_meal_draft: %s", d)
	testdb.Require(t, strings.Contains(desc["search_ingredients"], "衛福部") && strings.Contains(desc["search_ingredients"], "owner=me") && strings.Contains(desc["search_ingredients"], "components"), "search_ingredients: %s", desc["search_ingredients"])
	testdb.Require(t, strings.Contains(desc["lookup_food_nutrition"], "連鎖店") && strings.Contains(desc["lookup_food_nutrition"], "search_ingredients"), "lookup: %s", desc["lookup_food_nutrition"])
}

// propose_amendment 說明 meal_entry 的 components：格式同 mealShape、整份取代、改直接營養要同時給 nutrients 與 components: []、只改 quantity 時明細等比例縮放。
func TestProposeAmendmentMentionsComponents(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	var d string
	for _, tl := range ts {
		if tl.Name() == "propose_amendment" {
			d = tl.Description()
		}
	}
	for _, s := range []string{"components", "格式同 create_meal_draft", "整份取代", "id", "沿用原本的營養", "components: []", "等比例"} {
		testdb.Require(t, strings.Contains(d, s), "propose_amendment 缺少 %q：%s", s, d)
	}
}

// 模型常見但無害的明細寫法：欄位名稱多包引號、有明細的紀錄帶 source=breakdown、明細的 null 欄位、
// 沒有 food_id 卻有營養但沒給 source（視為 estimate）。
func TestTools_CreateMealDraftNormalizesComponents(t *testing.T) {
	f := setup(t)
	res, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Entries: []map[string]any{{
		"\"eaten_at\"": "2026-11-26T12:30:00+08:00", "\"name\"": "炒高麗菜", "source": "breakdown",
		"components": []any{
			map[string]any{"name": "高麗菜", "quantity": "200", "unit": "g", "nutrients": map[string]any{"energy": "50"}},
			map[string]any{"\"name\"": "油", "quantity": "5", "unit": "g", "nutrients": map[string]any{"energy": "44"}, "source": nil, "food_id": nil},
		}}}})
	testdb.Require(t, err == nil, "create: %v", err)
	c := dietOf(t, res.Event)
	testdb.Require(t, len(c.Entries) == 1 && c.Entries[0].EatenAt == "2026-11-26T12:30:00+08:00" && c.Entries[0].Name == "炒高麗菜", "entries %s", res.Event.Payload[diet.ModuleName])
	cs := c.Entries[0].Components
	testdb.Require(t, len(cs) == 2 && cs[0].Source == "estimate" && cs[1].Source == "estimate" && cs[1].Name == "油", "components %+v", cs)

	// 沒有 food_id 也沒有營養：不補，仍回 invalid 並說明寫法。
	_, err = f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Entries: []map[string]any{{
		"name": "麵", "components": []any{map[string]any{"name": "麵條", "quantity": "100", "unit": "g"}}}}})
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Field == "entries[0].components[0].nutrients" && strings.Contains(ae.Message, "有 food_id 時只給 quantity、unit"), "err %v", err)
}

// create_meal_draft 的格式說明講清楚明細的兩種寫法（replace_draft 指向它）；lookup 說明禁止用來查一般料理。
func TestMealShapeComponentRules(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	desc := map[string]string{}
	for _, tl := range ts {
		desc[tl.Name()] = tl.Description()
	}
	d := desc["create_meal_draft"]
	testdb.Require(t, strings.Contains(d, "只有兩種寫法") && strings.Contains(d, "不要再給 name、nutrients、source") && strings.Contains(d, "沒有 food_id 就一定要給 nutrients"), "create_meal_draft: %s", d)
	testdb.Require(t, strings.Contains(desc["replace_draft"], "格式同 create_meal_draft"), "replace_draft: %s", desc["replace_draft"])
	// 飲食草稿的說明排在記帳前面，並說明讀出的推導欄位可以原樣帶回。
	rd := desc["replace_draft"]
	testdb.Require(t, strings.Index(rd, "飲食草稿：") < strings.Index(rd, "記帳草稿：") && strings.Contains(rd, "不要帶 kind、finance、ops、occurred_on") &&
		strings.Contains(rd, "source=breakdown"), "replace_draft: %s", rd)
	testdb.Require(t, strings.Contains(desc["lookup_food_nutrition"], "一律拆成食材放進 components"), "lookup: %s", desc["lookup_food_nutrition"])
}

// nutrients 為空物件的明細不補 source（避免沒有營養資料的明細被當成估算放行）；呼叫端的明細 map 不被修改。
func TestTools_CreateMealDraftEmptyNutrientsNotDefaulted(t *testing.T) {
	f := setup(t)
	comp := map[string]any{"name": "麵條", "quantity": "100", "unit": "g", "nutrients": map[string]any{}}
	_, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Entries: []map[string]any{{
		"name": "麵", "components": []any{comp}}}})
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Field == "entries[0].components[0].source", "err %v", err)
	_, has := comp["source"]
	testdb.Require(t, !has, "caller component mutated: %v", comp)
}

// 替換飲食草稿時，空的 finance、ops 與明確指飲食的 kind 不算種類互換；實際的互換指出是哪個欄位。
func TestTools_ReplaceMealDraftToleratesEmptyFields(t *testing.T) {
	f := setup(t)
	res, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Entries: []map[string]any{mealEntry("2026-11-26T12:30:00+08:00", "牛肉麵", "650")}})
	testdb.Require(t, err == nil, "create: %v", err)
	id := res.Event.ID.String()
	next := f.toolbox(f.uid, f.conv)
	entries := []map[string]any{mealEntry("2026-11-26T12:30:00+08:00", "肉醬麵", "700")}

	for name, a := range map[string]tools.ReplaceDraftArgs{
		"空 finance":      {ID: id, Entries: entries, Finance: map[string]any{}},
		"空 ops":          {ID: id, Entries: entries, Ops: []map[string]any{}},
		"kind 別名":        {ID: id, Entries: entries, Kind: "meal_draft"},
		"kind 有 entries": {ID: id, Entries: entries, Kind: "general"},
	} {
		_, err := next.ReplaceDraft(f.ctx, a)
		testdb.Require(t, err == nil, "%s: %v", name, err)
	}

	for field, a := range map[string]tools.ReplaceDraftArgs{
		"finance": {ID: id, Entries: entries, Finance: map[string]any{"x": 1}},
		"ops":     {ID: id, Entries: entries, Ops: catOps("x")},
		"kind":    {ID: id, Kind: "general", NewFoods: []map[string]any{}},
	} {
		_, err := next.ReplaceDraft(f.ctx, a)
		wantCode(t, err, "invalid")
		testdb.Require(t, strings.Contains(err.Error(), field), "%s msg: %v", field, err)
	}
}

// kind=generic（一般食物）可以查詢，原樣傳給 Lookup。
func TestLookupFoodNutrition_AcceptsGeneric(t *testing.T) {
	f := setup(t)
	l := &fakeLookup{}
	f.tb.Lookup = l
	_, err := f.tb.LookupFoodNutrition(f.ctx, lookupArgs(tools.LookupItem{Query: "紫米飯", Kind: "generic"}))
	testdb.Require(t, err == nil, "lookup: %v", err)
	testdb.Require(t, len(l.items) == 1 && l.items[0].Kind == "generic", "items %+v", l.items)
}
