package diet_test

import (
	"fmt"
	"testing"

	"keel/internal/diet"
	"keel/internal/platform/testdb"
)

func mealAt(at, name, energy string) string {
	return fmt.Sprintf(`{"entries":[{"eaten_at":%q,"meal_tag":"lunch","source":"estimate","name":%q,"note":"備註_x","nutrients":{"energy":%q}}]}`, at, name, energy)
}

func TestTargets_SetAndClear(t *testing.T) {
	e := newMealEnv(t)
	ts := &diet.TargetService{Pool: e.pool}
	min := dec("90")
	testdb.Require(t, ts.Set(e.ctx, e.uid, diet.Target{Nutrient: "protein", Min: &min}) == nil, "set")
	got, err := ts.List(e.ctx, e.uid)
	testdb.Require(t, err == nil && len(got) == 1 && got[0].Nutrient == "protein" && got[0].Min.Equal(min) && got[0].Max == nil, "list %+v %v", got, err)
	testdb.Require(t, ts.Set(e.ctx, e.uid, diet.Target{Nutrient: "protein"}) == nil, "clear")
	got, err = ts.List(e.ctx, e.uid)
	testdb.Require(t, err == nil && len(got) == 0, "after clear %+v %v", got, err)
}

func TestTargets_Validation(t *testing.T) {
	e := newMealEnv(t)
	ts := &diet.TargetService{Pool: e.pool}
	a, b, neg := dec("10"), dec("5"), dec("-1")
	invalidField(t, ts.Set(e.ctx, e.uid, diet.Target{Nutrient: "iron", Min: &a}), "nutrient")
	invalidField(t, ts.Set(e.ctx, e.uid, diet.Target{Nutrient: "protein", Min: &a, Max: &b}), "min")
	invalidField(t, ts.Set(e.ctx, e.uid, diet.Target{Nutrient: "protein", Min: &neg}), "min")
	invalidField(t, ts.Set(e.ctx, e.uid, diet.Target{Nutrient: "protein", Max: &neg}), "max")
}

func TestMeals_ListIncludesDraftsWhenAsked(t *testing.T) {
	e := newMealEnv(t)
	e.confirmedMeal(mealAt("2026-11-26T12:30:00+08:00", "牛肉麵", "700"))
	e.draft("meal", mealAt("2026-11-26T18:30:00+08:00", "草稿便當", "800"))
	ms := &diet.MealService{Pool: e.pool}
	got, err := ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01", To: "2026-11-30"})
	testdb.Require(t, err == nil && len(got) == 1 && got[0].Name == "牛肉麵" && got[0].EventStatus == "confirmed", "no drafts: %+v %v", got, err)
	got, err = ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01", To: "2026-11-30", IncludeDrafts: true})
	testdb.Require(t, err == nil && len(got) == 2 && got[1].EventStatus == "draft", "with drafts: %+v %v", got, err)
}

func TestMeals_ListFilters(t *testing.T) {
	e := newMealEnv(t)
	e.confirmedMeal(mealAt("2026-11-25T23:30:00+08:00", "Beef Noodle", "700"))
	e.confirmedMeal(mealAt("2026-11-26T00:30:00+08:00", "沙拉", "200"))
	ms := &diet.MealService{Pool: e.pool}
	got, _ := ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-26", To: "2026-11-26"})
	testdb.Require(t, len(got) == 1 && got[0].Name == "沙拉" && got[0].EatenOn == "2026-11-26", "range %+v", got)
	got, _ = ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01", To: "2026-11-30", Q: "beef"})
	testdb.Require(t, len(got) == 1 && got[0].Name == "Beef Noodle", "q %+v", got)
	got, _ = ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01", To: "2026-11-30", Q: "_x"})
	testdb.Require(t, len(got) == 2, "note match %+v", got)
	got, _ = ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01", To: "2026-11-30", Q: "%"})
	testdb.Require(t, len(got) == 0, "escape %% %+v", got)
	_, err := ms.List(e.ctx, e.uid, diet.MealQuery{From: "11/26", To: "2026-11-30"})
	invalidField(t, err, "from")
}

func TestMeals_DraftSummary(t *testing.T) {
	e := newMealEnv(t)
	e.draft("meal", mealAt("2026-11-26T12:30:00+08:00", "A", "420"))
	e.draft("meal", mealAt("2026-11-26T18:30:00+08:00", "B", "410"))
	e.confirmedMeal(mealAt("2026-11-26T08:30:00+08:00", "C", "300"))
	ms := &diet.MealService{Pool: e.pool}
	s, err := ms.DraftSummary(e.ctx, e.uid)
	testdb.Require(t, err == nil && s.Count == 2 && s.Energy.Equal(dec("830")), "summary %+v %v", s, err)
}

func TestMeals_ListBackslashIsLiteral(t *testing.T) {
	e := newMealEnv(t)
	e.confirmedMeal(mealAt("2026-11-26T12:00:00+08:00", `a\b`, "100"))
	e.confirmedMeal(mealAt("2026-11-26T13:00:00+08:00", `plain`, "100"))
	ms := &diet.MealService{Pool: e.pool}
	got, err := ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01", To: "2026-11-30", Q: `\`})
	testdb.Require(t, err == nil && len(got) == 1 && got[0].Name == `a\b`, "q-backslash: %+v %v", got, err)
	got, err = ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01", To: "2026-11-30", Q: `a\`})
	testdb.Require(t, err == nil && len(got) == 1 && got[0].Name == `a\b`, "q-a-backslash: %+v %v", got, err)
	got, err = ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01", To: "2026-11-30", Q: `p\`})
	testdb.Require(t, err == nil && len(got) == 0, "q-p-backslash: %+v %v", got, err)
}

func TestMeals_ListExcludesVoided(t *testing.T) {
	e := newMealEnv(t)
	en := e.confirmedMeal(mealAt("2026-11-26T12:00:00+08:00", "要作廢", "100"))[0]
	e.confirmedMeal(mealAt("2026-11-26T13:00:00+08:00", "保留", "100"))
	e.amend(fmt.Sprintf(`[{"target_id":%q,"void":true}]`, en.ID))
	ms := &diet.MealService{Pool: e.pool}
	got, err := ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01", To: "2026-11-30", IncludeDrafts: true})
	testdb.Require(t, err == nil && len(got) == 1 && got[0].Name == "保留", "%+v %v", got, err)
}

func TestMeals_DraftSummaryCountsEventsNotEntries(t *testing.T) {
	e := newMealEnv(t)
	e.draft("meal", `{"entries":[`+
		`{"eaten_at":"2026-11-26T12:00:00+08:00","source":"estimate","name":"A","nutrients":{"energy":"300"}},`+
		`{"eaten_at":"2026-11-26T12:05:00+08:00","source":"estimate","name":"B","nutrients":{"energy":"200"}}]}`)
	s, err := (&diet.MealService{Pool: e.pool}).DraftSummary(e.ctx, e.uid)
	testdb.Require(t, err == nil && s.Count == 1 && s.Energy.Equal(dec("500")), "%+v %v", s, err)
}

func TestMeals_ListRequiresBoundedRange(t *testing.T) {
	e := newMealEnv(t)
	ms := &diet.MealService{Pool: e.pool}
	_, err := ms.List(e.ctx, e.uid, diet.MealQuery{})
	invalidField(t, err, "from")
	_, err = ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01"})
	invalidField(t, err, "to")
	_, err = ms.List(e.ctx, e.uid, diet.MealQuery{To: "2026-11-01"})
	invalidField(t, err, "from")
	_, err = ms.List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-02", To: "2026-11-01"})
	invalidField(t, err, "from")
	// 含首尾 400 天可以，401 天不行
	_, err = ms.List(e.ctx, e.uid, diet.MealQuery{From: "2025-10-23", To: "2026-11-26"})
	testdb.Require(t, err == nil, "400 days: %v", err)
	_, err = ms.List(e.ctx, e.uid, diet.MealQuery{From: "2025-10-22", To: "2026-11-26"})
	invalidField(t, err, "to")
}
