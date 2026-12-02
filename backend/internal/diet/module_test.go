package diet_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/finance"
	"keel/internal/finance/categories"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

type mealEnv struct {
	t    *testing.T
	ctx  context.Context
	pool *pgxpool.Pool
	uid  uuid.UUID
	ev   *events.Service
	fs   *diet.FoodService
}

func newMealEnv(t *testing.T) *mealEnv {
	t.Helper()
	fs, uid, ctx, pool := newFoodEnv(t)
	return &mealEnv{t: t, ctx: ctx, pool: pool, uid: uid, fs: fs,
		ev: &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}, diet.Module{}}}}
}

func (e *mealEnv) input(kind, dietPayload string) events.CreateInput {
	in := events.CreateInput{Kind: kind, OccurredOn: "2026-11-26", Payload: map[string]json.RawMessage{}}
	if dietPayload != "" {
		in.Payload["diet"] = json.RawMessage(dietPayload)
	}
	return in
}

func (e *mealEnv) draft(kind, dietPayload string) events.Event {
	e.t.Helper()
	ev, err := e.ev.CreateDraft(e.ctx, e.uid, e.input(kind, dietPayload))
	testdb.Require(e.t, err == nil, "create draft: %v", err)
	return ev
}

func (e *mealEnv) foodCount() int {
	e.t.Helper()
	var n int
	err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT count(*) FROM diet.foods`).Scan(&n)
	})
	testdb.Require(e.t, err == nil, "count foods: %v", err)
	return n
}

type entryOut struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	FoodID     *string           `json:"food_id"`
	FoodRef    *string           `json:"food_ref"`
	Quantity   *string           `json:"quantity"`
	Unit       *string           `json:"unit"`
	Nutrients  map[string]string `json:"nutrients"`
	Source     string            `json:"source"`
	FoodName   *string           `json:"food_name"`
	Components []componentOut    `json:"components"`
}

type componentOut struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	FoodID    *string           `json:"food_id"`
	FoodName  *string           `json:"food_name"`
	Owner     *string           `json:"owner"`
	Quantity  string            `json:"quantity"`
	Unit      string            `json:"unit"`
	Nutrients map[string]string `json:"nutrients"`
	Source    string            `json:"source"`
}

type mealOut struct {
	Entries  []entryOut `json:"entries"`
	NewFoods []struct {
		Ref  string         `json:"ref"`
		Save bool           `json:"save"`
		Food map[string]any `json:"food"`
	} `json:"new_foods"`
}

func readMeal(t *testing.T, ev events.Event) mealOut {
	t.Helper()
	var out mealOut
	raw, ok := ev.Payload["diet"]
	testdb.Require(t, ok, "no diet payload in %+v", ev.Payload)
	testdb.Require(t, json.Unmarshal(raw, &out) == nil, "decode %s", raw)
	return out
}

func entry(extra string) string {
	return `{"eaten_at":"2026-11-26T12:30:00+08:00","meal_tag":"lunch","source":"estimate",` + extra + `}`
}

func TestWriteDraft_FoodNutrientsComputed(t *testing.T) {
	e := newMealEnv(t)
	_, _, r := mustSpaghetti(t, e.fs, e.ctx, e.uid, "1")
	ev := e.draft("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"肉醬麵","food_id":%q,"quantity":"1.5","unit":"碗","nutrients":{"energy":"999"}`, r.ID))))
	m := readMeal(t, ev)
	testdb.Require(t, len(m.Entries) == 1, "entries %+v", m.Entries)
	if got := m.Entries[0].Nutrients["energy"]; !dec(got).Equal(dec("740.25")) {
		t.Fatalf("energy %s", got)
	}
	got, err := e.ev.Get(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	if g := readMeal(t, got).Entries[0]; !dec(g.Nutrients["energy"]).Equal(dec("740.25")) || *g.FoodID != r.ID.String() {
		t.Fatalf("got %+v", g)
	}
}

func TestWriteDraft_FreeEntryKeepsNutrients(t *testing.T) {
	e := newMealEnv(t)
	ev := e.draft("meal", `{"entries":[`+entry(`"name":"便當（照片估算）","nutrients":{"energy":"820","protein":"32.5","sodium":"1500"}`)+`]}`)
	got, err := e.ev.Get(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	g := readMeal(t, got).Entries[0]
	if !dec(g.Nutrients["energy"]).Equal(dec("820")) || !dec(g.Nutrients["protein"]).Equal(dec("32.5")) ||
		!dec(g.Nutrients["sodium"]).Equal(dec("1500")) || !dec(g.Nutrients["fat"]).IsZero() {
		t.Fatalf("nutrients %+v", g.Nutrients)
	}
	if g.FoodID != nil || g.FoodRef != nil || g.Quantity != nil || g.Unit != nil || g.Source != "estimate" {
		t.Fatalf("got %+v", g)
	}
}

func TestWriteDraft_UnknownUnit(t *testing.T) {
	e := newMealEnv(t)
	can := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"肉醬","food_id":%q,"quantity":"1","unit":"盒"`, can.ID)))))
	invalidField(t, err, "entries[0].unit")
}

func TestWriteDraft_BadFoodRef(t *testing.T) {
	e := newMealEnv(t)
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", `{"entries":[`+
		entry(`"name":"不明","food_ref":"ref:nope","quantity":"1","unit":"碗"`)+`]}`))
	invalidField(t, err, "entries[0].food_ref")
}

func TestWriteDraft_OtherUsersFoodRejected(t *testing.T) {
	e := newMealEnv(t)
	other := testdb.NewUser(t, e.pool)
	can := mustCreate(t, e.fs, e.ctx, other, canned())
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"肉醬","food_id":%q,"quantity":"1","unit":"罐"`, can.ID)))))
	invalidField(t, err, "entries[0].food_id")
}

func TestWriteDraft_ArchivedFoodRejected(t *testing.T) {
	e := newMealEnv(t)
	can := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	testdb.Require(t, e.fs.Archive(e.ctx, e.uid, can.ID) == nil, "archive")
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"肉醬","food_id":%q,"quantity":"1","unit":"罐"`, can.ID)))))
	invalidField(t, err, "entries[0].food_id")
}

func TestWriteDraft_NewFoodKindAndValidation(t *testing.T) {
	e := newMealEnv(t)
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", `{"entries":[`+entry(`"name":"湯","food_ref":"ref:x","quantity":"1","unit":"碗"`)+`],
		"new_foods":[{"ref":"x","save":true,"food":{"kind":"recipe","name":"湯","base_amount":"1","base_unit":"碗","source":"user"}}]}`))
	invalidField(t, err, "new_foods[0].food.kind")
	_, err = e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", `{"entries":[`+entry(`"name":"湯","food_ref":"ref:x","quantity":"1","unit":"碗"`)+`],
		"new_foods":[{"ref":"x","save":true,"food":{"kind":"dish","name":"湯","base_amount":"0","base_unit":"碗","source":"estimate"}}]}`))
	invalidField(t, err, "new_foods[0].food.base_amount")
}

func TestWriteDraft_DietPayloadInOtherKind(t *testing.T) {
	e := newMealEnv(t)
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("general", `{"entries":[`+entry(`"name":"便當","nutrients":{"energy":"800"}`)+`]}`))
	invalidField(t, err, "entries")
}

func TestWriteDraft_AmendmentsRejectedInMeal(t *testing.T) {
	e := newMealEnv(t)
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", `{"entries":[`+entry(`"name":"便當"`)+`],"amendments":[{}]}`))
	invalidField(t, err, "amendments")
}

func TestConfirm_RequiresEntry(t *testing.T) {
	e := newMealEnv(t)
	ev := e.draft("meal", `{"entries":[]}`)
	_, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	invalidField(t, err, "entries")
}

const twoNewFoods = `{"entries":[
	{"eaten_at":"2026-11-26T15:00:00+08:00","meal_tag":"snack","name":"能量棒","food_ref":"ref:bar","quantity":"2","unit":"條","nutrients":{"energy":"1"}},
	{"eaten_at":"2026-11-26T19:00:00+08:00","meal_tag":"dinner","name":"滷肉飯","food_ref":"ref:rice","quantity":"1","unit":"碗"}],
	"new_foods":[
	{"ref":"bar","save":true,"food":{"kind":"packaged","name":"能量棒","brand":"好食","base_amount":"1","base_unit":"條","nutrients":{"energy":"200","protein":"10"},"source":"label","units":[{"name":"盒","amount":"6"}]}},
	{"ref":"rice","save":false,"food":{"kind":"dish","name":"滷肉飯","base_amount":"1","base_unit":"碗","nutrients":{"energy":"600"},"source":"estimate"}}]}`

func TestConfirm_SavesCheckedFoodsOnly(t *testing.T) {
	e := newMealEnv(t)
	before := e.foodCount()
	ev := e.draft("meal", twoNewFoods)
	m := readMeal(t, ev)
	testdb.Require(t, len(m.NewFoods) == 2 && m.NewFoods[0].Ref == "bar" && m.NewFoods[0].Save, "new_foods %+v", m.NewFoods)
	testdb.Require(t, *m.Entries[0].FoodRef == "ref:bar" && dec(m.Entries[0].Nutrients["energy"]).Equal(dec("400")),
		"entry0 %+v", m.Entries[0])
	testdb.Require(t, e.foodCount() == before, "draft must not create foods")

	got, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	testdb.Require(t, e.foodCount() == before+1, "want one new food, got %d", e.foodCount()-before)
	m = readMeal(t, got)
	first, second := m.Entries[0], m.Entries[1]
	testdb.Require(t, first.FoodID != nil, "first entry food_id nil")
	testdb.Require(t, first.FoodRef == nil && second.FoodRef == nil && len(m.NewFoods) == 0,
		"confirmed meal must not carry food_ref/new_foods: %+v %+v %+v", first, second, m.NewFoods)
	f, err := e.fs.Get(e.ctx, e.uid, uuid.MustParse(*first.FoodID))
	testdb.Require(t, err == nil && f.Name == "能量棒" && f.Brand == "好食" && len(f.Units) == 1 && f.Status == "active",
		"food %+v %v", f, err)
	testdb.Require(t, dec(first.Nutrients["energy"]).Equal(dec("400")), "first %+v", first)
	testdb.Require(t, second.FoodID == nil && second.Quantity != nil && dec(*second.Quantity).Equal(dec("1")) &&
		*second.Unit == "碗" && dec(second.Nutrients["energy"]).Equal(dec("600")), "second %+v", second)
}

func TestDiscard_AddsNoFoods(t *testing.T) {
	e := newMealEnv(t)
	before := e.foodCount()
	ev := e.draft("meal", twoNewFoods)
	testdb.Require(t, e.ev.Discard(e.ctx, e.uid, ev.ID) == nil, "discard")
	testdb.Require(t, e.foodCount() == before, "foods changed")
}

func TestFinanceRejectsLinesInMeal(t *testing.T) {
	e := newMealEnv(t)
	cat, err := (&categories.Service{Pool: e.pool}).Create(e.ctx, e.uid, categories.CreateInput{Kind: categories.KindExpense, Name: "餐飲"})
	testdb.Require(t, err == nil, "category: %v", err)
	in := e.input("meal", `{"entries":[`+entry(`"name":"便當"`)+`]}`)
	in.Payload["finance"] = json.RawMessage(fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":%q}]}`, cat.ID))
	_, err = e.ev.CreateDraft(e.ctx, e.uid, in)
	invalidField(t, err, "expenses")
}

func TestDraftSummary_IncludesMeal(t *testing.T) {
	e := newMealEnv(t)
	cat, err := (&categories.Service{Pool: e.pool}).Create(e.ctx, e.uid, categories.CreateInput{Kind: categories.KindExpense, Name: "餐飲"})
	testdb.Require(t, err == nil, "category: %v", err)
	in := e.input("general", "")
	in.Payload["finance"] = json.RawMessage(fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":%q}]}`, cat.ID))
	_, err = e.ev.CreateDraft(e.ctx, e.uid, in)
	testdb.Require(t, err == nil, "expense draft: %v", err)
	e.draft("meal", `{"entries":[`+entry(`"name":"便當","nutrients":{"energy":"800"}`)+`]}`)
	s, err := e.ev.DraftSummary(e.ctx, e.uid)
	testdb.Require(t, err == nil, "summary: %v", err)
	testdb.Require(t, s.Count == 2, "count %d", s.Count)
	testdb.Require(t, len(s.ExpenseTotals) == 1 && s.ExpenseTotals[0].Amount.String() == "100", "totals %+v", s.ExpenseTotals)
}

// 引用食品的紀錄帶食品目前的名稱；自由輸入的紀錄為 null。
func TestReadDraft_FoodName(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	ev := e.draft("meal", fmt.Sprintf(`{"entries":[%s,%s]}`,
		entry(fmt.Sprintf(`"name":"晚餐麵線","food_id":%q,"quantity":"1","unit":"把"`, nd.ID)),
		entry(`"name":"便當","nutrients":{"energy":"820"}`)))
	read := func() mealOut {
		got, err := e.ev.Get(e.ctx, e.uid, ev.ID)
		testdb.Require(t, err == nil, "get: %v", err)
		return readMeal(t, got)
	}
	m := read()
	testdb.Require(t, m.Entries[0].FoodName != nil && *m.Entries[0].FoodName == "麵線" && m.Entries[1].FoodName == nil, "entries %+v", m.Entries)
	in := noodle()
	in.Name = "手工麵線"
	_, err := e.fs.Update(e.ctx, e.uid, nd.ID, in)
	testdb.Require(t, err == nil, "update: %v", err)
	m = read()
	testdb.Require(t, m.Entries[0].FoodName != nil && *m.Entries[0].FoodName == "手工麵線", "entries %+v", m.Entries)
}

// 卡片把讀到的內容原樣送回（含唯讀的 food_name）：接受並忽略。
func TestWriteDraft_IgnoresFoodName(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	ev := e.draft("meal", `{"entries":[`+entry(fmt.Sprintf(`"name":"麵線","food_id":%q,"food_name":"亂寫","quantity":"1","unit":"把"`, nd.ID))+`]}`)
	m := readMeal(t, ev)
	testdb.Require(t, m.Entries[0].FoodName != nil && *m.Entries[0].FoodName == "麵線", "entries %+v", m.Entries)
}

// 引用食品時依份量換算的營養四捨五入到小數 4 位。
func TestWriteDraft_FoodNutrientsRounded(t *testing.T) {
	e := newMealEnv(t)
	f := mustCreate(t, e.fs, e.ctx, e.uid, diet.FoodInput{Kind: "packaged", Name: "糖果", BaseAmount: dec("3"), BaseUnit: "g",
		Nutrients: diet.Nutrients{Energy: dec("10")}, Source: "label"})
	ev := e.draft("meal", fmt.Sprintf(`{"entries":[%s]}`, entry(fmt.Sprintf(`"name":"糖果","food_id":%q,"quantity":"1","unit":"g"`, f.ID))))
	got := readMeal(t, ev).Entries[0].Nutrients["energy"]
	testdb.Require(t, dec(got).Equal(dec("3.3333")), "energy %s", got)
}

// confirmFoods 建立一則每個新食物各有一筆紀錄引用它的飲食草稿並確認，回傳各紀錄的 food_id（未寫入為 nil）。
func confirmFoods(t *testing.T, e *mealEnv, foods ...string) (events.Event, []*string) {
	t.Helper()
	var entries, nf []string
	for i, f := range foods {
		entries = append(entries, fmt.Sprintf(`{"eaten_at":"2026-11-26T12:00:00+08:00","meal_tag":"lunch","name":"品項%d","food_ref":"ref:f%d","quantity":"1","unit":"份"}`, i, i))
		nf = append(nf, fmt.Sprintf(`{"ref":"f%d",%s}`, i, f))
	}
	ev := e.draft("meal", `{"entries":[`+strings.Join(entries, ",")+`],"new_foods":[`+strings.Join(nf, ",")+`]}`)
	got, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	m := readMeal(t, got)
	ids := make([]*string, len(m.Entries))
	for i, en := range m.Entries {
		ids[i] = en.FoodID
	}
	return ev, ids
}

func webFood(name, source, extra string) string {
	return fmt.Sprintf(`"food":{"kind":"packaged","name":%q,"brand":"某店","base_amount":"1","base_unit":"份","nutrients":{"energy":"300"},"source":%q,"source_urls":["https://example.com/a"]%s}`, name, source, extra)
}

func (e *mealEnv) lookedUpAt(t *testing.T, id *string) *time.Time {
	t.Helper()
	testdb.Require(t, id != nil, "food not saved")
	f, err := e.fs.Get(e.ctx, e.uid, uuid.MustParse(*id))
	testdb.Require(t, err == nil, "get food: %v", err)
	return f.LookedUpAt
}

func TestConfirm_FillsLookedUpAt(t *testing.T) {
	e := newMealEnv(t)
	ev, ids := confirmFoods(t, e, `"save":true,`+webFood("大杯拿鐵", "official", ""))
	got := e.lookedUpAt(t, ids[0])
	testdb.Require(t, got != nil && nearTime(*got, ev.CreatedAt), "looked_up_at %v want near %v", got, ev.CreatedAt)
}

func TestConfirm_KeepsGivenLookedUpAt(t *testing.T) {
	e := newMealEnv(t)
	_, ids := confirmFoods(t, e, `"save":true,`+webFood("大杯拿鐵", "database", `,"looked_up_at":"2026-11-01T00:00:00Z"`))
	got := e.lookedUpAt(t, ids[0])
	testdb.Require(t, got != nil && got.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)), "looked_up_at %v", got)
}

func TestConfirm_FillsLookedUpAtOnlyForWebSaved(t *testing.T) {
	e := newMealEnv(t)
	before := e.foodCount()
	ev, ids := confirmFoods(t, e,
		`"save":true,`+webFood("甲", "official", ""),
		`"save":false,`+webFood("乙", "database", ""),
		`"save":true,`+webFood("丙", "label", ""))
	testdb.Require(t, e.foodCount() == before+2, "want 2 new foods, got %d", e.foodCount()-before)
	got := e.lookedUpAt(t, ids[0])
	testdb.Require(t, got != nil && nearTime(*got, ev.CreatedAt), "official %v", got)
	testdb.Require(t, ids[1] == nil, "unsaved food must not be written")
	testdb.Require(t, e.lookedUpAt(t, ids[2]) == nil, "label food must not get looked_up_at")
}

// 草稿隔天才被替換（重新查詢）時，補上的查詢日期是替換那次的時間，不是原草稿的建立時間。
func TestReplaceDraft_FillsLookedUpAtAtWriteTime(t *testing.T) {
	e := newMealEnv(t)
	payload := `{"entries":[{"eaten_at":"2026-11-26T12:00:00+08:00","meal_tag":"lunch","name":"拿鐵","food_ref":"ref:f0","quantity":"1","unit":"份"}],
		"new_foods":[{"ref":"f0","save":true,` + webFood("大杯拿鐵", "official", "") + `}]}`
	ev := e.draft("meal", payload)
	_, err := testdb.Superuser(t, e.pool).Exec(e.ctx, `UPDATE core.events SET created_at = '2026-01-01T00:00:00Z' WHERE id = $1`, ev.ID)
	testdb.Require(t, err == nil, "age draft: %v", err)
	before := time.Now().Add(-time.Minute)
	_, err = e.ev.ReplaceDraft(e.ctx, e.uid, ev.ID, e.input("meal", payload))
	testdb.Require(t, err == nil, "replace: %v", err)
	got, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	at := e.lookedUpAt(t, readMeal(t, got).Entries[0].FoodID)
	testdb.Require(t, at != nil && at.After(before), "looked_up_at %v want after %v", at, before)
}

// nearTime：查詢日期在寫入草稿時補上，與草稿建立時間相差在數秒內。
func nearTime(a, b time.Time) bool {
	d := a.Sub(b)
	return d > -5*time.Second && d < 5*time.Second
}

// 分支前就在等待確認的草稿：draft_foods 的定義仍是 official、帶 source_urls、沒有 looked_up_at。
// 讀取時不帶出 source_urls、來源顯示為 web；確認時以草稿建立時間補上查詢日期。
func TestConfirm_LegacyDraftFood(t *testing.T) {
	e := newMealEnv(t)
	payload := `{"entries":[{"eaten_at":"2026-11-26T12:00:00+08:00","meal_tag":"lunch","name":"拿鐵","food_ref":"ref:f0","quantity":"1","unit":"份"}],
		"new_foods":[{"ref":"f0","save":true,` + webFood("大杯拿鐵", "official", "") + `}]}`
	ev := e.draft("meal", payload)
	_, err := testdb.Superuser(t, e.pool).Exec(e.ctx, `UPDATE diet.draft_foods
		SET definition = (definition - 'looked_up_at') || '{"source":"official","source_urls":["https://example.com/a"]}'::jsonb
		WHERE event_id = $1`, ev.ID)
	testdb.Require(t, err == nil, "legacy definition: %v", err)

	got, err := e.ev.Get(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	raw := string(got.Payload["diet"])
	testdb.Require(t, !strings.Contains(raw, "source_urls") && strings.Contains(raw, `"source":"web"`), "draft payload %s", raw)

	got, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	at := e.lookedUpAt(t, readMeal(t, got).Entries[0].FoodID)
	testdb.Require(t, at != nil && nearTime(*at, ev.CreatedAt), "looked_up_at %v want near %v", at, ev.CreatedAt)
}
