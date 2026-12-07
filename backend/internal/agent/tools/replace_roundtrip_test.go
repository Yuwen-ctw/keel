package tools_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/agent/tools"
	"keel/internal/diet"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/testdb"
)

// roundTripDraft 建立一份含引用我的食品、引用 new_foods、拆解明細（衛福部食品與估算）的飲食草稿。
func roundTripDraft(t *testing.T, f *fixture) string {
	t.Helper()
	mine := f.ownFood(f.uid, "我的麵線", "")
	tfda := tfdaSeed(t, f, "高麗菜", "")
	at := "2026-11-26T12:30:00+08:00"
	res, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{
		Entries: []map[string]any{
			{"eaten_at": at, "meal_tag": "lunch", "name": "麵線", "food_id": mine.String(), "quantity": "1", "unit": "把"},
			{"eaten_at": at, "meal_tag": "lunch", "name": "豆漿", "food_ref": "ref:soy", "quantity": "1", "unit": "杯"},
			{"eaten_at": at, "meal_tag": "lunch", "name": "炒高麗菜", "quantity": "1", "unit": "盤", "components": []any{
				map[string]any{"food_id": tfda.String(), "quantity": "200", "unit": "g"},
				map[string]any{"name": "醬汁", "quantity": "1", "unit": "份", "source": "estimate", "nutrients": map[string]any{"energy": "50"}},
			}},
		},
		NewFoods: []map[string]any{{"ref": "soy", "save": false, "food": map[string]any{
			"kind": "packaged", "name": "豆漿", "base_amount": "250", "base_unit": "ml", "source": "label",
			"nutrients": map[string]any{"energy": "120"}, "units": []any{map[string]any{"name": "杯", "amount": "250"}}}}},
	})
	testdb.Require(t, err == nil, "create: %v", err)
	return res.Event.ID.String()
}

// readBack 以 get_event 讀出草稿，轉成模型照抄時會送出的 JSON 物件（payload.diet 的 entries、new_foods）。
func readBack(t *testing.T, f *fixture, id string) (entries, foods []any) {
	t.Helper()
	got, err := f.tool("get_event").Run(fakeCtx{}, map[string]any{"id": id})
	testdb.Require(t, err == nil, "get_event: %v", err)
	b, err := json.Marshal(got)
	testdb.Require(t, err == nil, "marshal: %v", err)
	var out struct {
		Event struct {
			Payload struct {
				Diet struct {
					Entries  []any `json:"entries"`
					NewFoods []any `json:"new_foods"`
				} `json:"diet"`
			} `json:"payload"`
		} `json:"event"`
	}
	testdb.Require(t, json.Unmarshal(b, &out) == nil, "decode %s", b)
	return out.Event.Payload.Diet.Entries, out.Event.Payload.Diet.NewFoods
}

// shape 是比較替換前後內容用的摘要（不含每次重建的 id）。
func shape(c diet.Content) string {
	var b strings.Builder
	for _, e := range c.Entries {
		fmt.Fprintf(&b, "%s|%s|%s|", e.Name, e.Source, e.Nutrients.Energy)
		if e.FoodID != nil {
			b.WriteString("food|")
		}
		if e.FoodRef != nil {
			fmt.Fprintf(&b, "%s|", *e.FoodRef)
		}
		for _, c := range e.Components {
			fmt.Fprintf(&b, "[%s %s%s %s %s]", c.Name, c.Quantity, c.Unit, c.Source, c.Nutrients.Energy)
		}
		b.WriteString("\n")
	}
	for _, nf := range c.NewFoods {
		fmt.Fprintf(&b, "new %s %s\n", nf.Ref, nf.Food.Name)
	}
	return b.String()
}

// get_event 讀出的飲食草稿原樣交給 replace_draft（不帶 occurred_on），要成功且內容不變；
// 改一項明細的用量後送回，熱量跟著變。
func TestReplaceMealDraft_RoundTripsGetEvent(t *testing.T) {
	f := setup(t)
	id := roundTripDraft(t, f)
	before, err := f.tb.GetEvent(f.ctx, tools.GetEventArgs{ID: id})
	testdb.Require(t, err == nil, "get: %v", err)

	code := f.code(uuid.MustParse(id)) // 模型看到的是代號
	entries, foods := readBack(t, f, code)
	replace := f.tool("replace_draft")
	_, err = replace.Run(fakeCtx{}, map[string]any{"id": code, "entries": entries, "new_foods": foods})
	testdb.Require(t, err == nil, "replace unchanged: %v", err)
	after, err := f.tb.GetEvent(f.ctx, tools.GetEventArgs{ID: id})
	testdb.Require(t, err == nil, "get: %v", err)
	testdb.Require(t, shape(dietOf(t, after.Event)) == shape(dietOf(t, before.Event)),
		"round trip changed content:\nbefore %s\nafter  %s", shape(dietOf(t, before.Event)), shape(dietOf(t, after.Event)))

	// 拆解紀錄的衛福部食材減半：紀錄熱量變少，其他紀錄不變。
	entries, foods = readBack(t, f, code)
	comp := entries[2].(map[string]any)["components"].([]any)[0].(map[string]any)
	comp["quantity"] = "100"
	_, err = replace.Run(fakeCtx{}, map[string]any{"id": code, "entries": entries, "new_foods": foods})
	testdb.Require(t, err == nil, "replace halved: %v", err)
	halved, err := f.tb.GetEvent(f.ctx, tools.GetEventArgs{ID: id})
	testdb.Require(t, err == nil, "get: %v", err)
	b, h := dietOf(t, before.Event), dietOf(t, halved.Event)
	testdb.Require(t, h.Entries[2].Nutrients.Energy.LessThan(b.Entries[2].Nutrients.Energy) &&
		h.Entries[0].Nutrients.Energy.Equal(b.Entries[0].Nutrients.Energy), "energy before %s after %s", shape(b), shape(h))

	// 同一筆拆解紀錄刻意改了營養（不是照抄的舊加總）：擋下，不默默忽略。
	entries, foods = readBack(t, f, code)
	entries[2].(map[string]any)["nutrients"].(map[string]any)["energy"] = "300"
	_, err = replace.Run(fakeCtx{}, map[string]any{"id": code, "entries": entries, "new_foods": foods})
	wantCode(t, err, "invalid")
}

// 拆解紀錄帶的營養等於明細加總（get_event 讀出的值）時接受；不同時擋下，免得直接改營養被默默忽略。
// 帶非 null 的 food_id 或 food_ref 也擋下。
func TestMealDraft_ComponentsDerivedNutrients(t *testing.T) {
	f := setup(t)
	at := "2026-11-26T12:30:00+08:00"
	comps := func() []any {
		return []any{map[string]any{"name": "醬汁", "quantity": "1", "unit": "份", "source": "estimate", "nutrients": map[string]any{"energy": "50"}}}
	}
	entry := func(energy string) map[string]any {
		return map[string]any{"eaten_at": at, "name": "炒菜", "source": "breakdown", "food_id": nil, "food_ref": nil,
			"nutrients": map[string]any{"energy": energy}, "components": comps()}
	}
	res, err := f.tb.CreateMealDraft(f.ctx, tools.MealDraftArgs{Entries: []map[string]any{entry("50.0")}})
	testdb.Require(t, err == nil, "create with summed nutrients: %v", err)
	c := dietOf(t, res.Event)
	testdb.Require(t, c.Entries[0].Nutrients.Energy.String() == "50" && c.Entries[0].Source == "breakdown", "entry %+v", c.Entries[0])

	_, err = f.tb.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: res.Event.ID.String(), Entries: []map[string]any{entry("300")}})
	wantCode(t, err, "invalid")
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Field == "entries[0].components" && strings.Contains(ae.Message, "components: []"), "mismatch: %v", err)

	mine := f.ownFood(f.uid, "我的麵線", "")
	for name, e := range map[string]map[string]any{
		"food_id":  {"eaten_at": at, "name": "炒菜", "food_id": mine.String(), "quantity": "1", "unit": "把", "components": comps()},
		"food_ref": {"eaten_at": at, "name": "炒菜", "food_ref": "ref:x", "components": comps()},
	} {
		_, err := f.tb.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: res.Event.ID.String(), Entries: []map[string]any{e}})
		wantCode(t, err, "invalid")
		testdb.Require(t, errors.As(err, &ae) && ae.Field == "entries[0].components", "%s: %v", name, err)
	}
}

// occurred_on 選填：schema 不列為必填；記帳草稿省略時沿用原本的日期，有給時用新的日期。
func TestReplaceDraft_OccurredOnOptional(t *testing.T) {
	f := setup(t)
	d := f.tool("replace_draft").(declarer).Declaration()
	schema, err := json.Marshal(d.ParametersJsonSchema)
	testdb.Require(t, err == nil, "schema: %v", err)
	var s struct {
		Required []string `json:"required"`
	}
	testdb.Require(t, json.Unmarshal(schema, &s) == nil, "decode schema %s", schema)
	testdb.Require(t, slices.Contains(s.Required, "id") && !slices.Contains(s.Required, "occurred_on"), "required %v", s.Required)

	food := f.category(f.uid, categories.KindExpense, "伙食")
	res, err := f.tb.CreateDraft(f.ctx, tools.DraftArgs{Kind: "general", OccurredOn: "2026-03-02", Finance: expenseLines(food, "120")})
	testdb.Require(t, err == nil, "create: %v", err)
	id := res.Event.ID.String()
	rep, err := f.tb.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id, Kind: "general", Finance: expenseLines(food, "130")})
	testdb.Require(t, err == nil && rep.Event.OccurredOn == "2026-03-02", "keep date %+v %v", rep.Event, err)
	rep, err = f.tb.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: id, Kind: "general", OccurredOn: "2026-03-05", Finance: expenseLines(food, "130")})
	testdb.Require(t, err == nil && rep.Event.OccurredOn == "2026-03-05", "new date %+v %v", rep.Event, err)
}
