package diet_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/diet"
	"keel/internal/platform/apperr"
	"keel/internal/platform/testdb"
)

// invalidMsg 檢查 invalid 錯誤的欄位與訊息。
func invalidMsg(t *testing.T, err error, field, msg string) {
	t.Helper()
	invalidField(t, err, field)
	var ae *apperr.Error
	errors.As(err, &ae)
	if ae.Message != msg {
		t.Fatalf("want message %q, got %q", msg, ae.Message)
	}
}

// tfdaVeg 插入衛福部食品高麗菜（23 kcal／100 g）與大豆油（884 kcal／100 g）。
func tfdaVeg(t *testing.T, e *mealEnv) (cabbage, oil uuid.UUID) {
	t.Helper()
	return tfdaFood(t, e.pool, "高麗菜", "甘藍", "23"), tfdaFood(t, e.pool, "大豆油", "", "884")
}

// breakdownMeal 是含三項明細（高麗菜 150 g、大豆油 10 g、手動醬油）的炒高麗菜草稿內容。
func breakdownMeal(cabbage, oil uuid.UUID) string {
	return fmt.Sprintf(`{"entries":[%s]}`, entry(fmt.Sprintf(`"name":"炒高麗菜","quantity":"1","unit":"盤","components":[
		{"name":"高麗菜","food_id":%q,"quantity":"150","unit":"g"},
		{"name":"大豆油","food_id":%q,"quantity":"10","unit":"g"},
		{"name":"醬油","quantity":"1","unit":"小匙","nutrients":{"energy":"5"},"source":"estimate"}]`, cabbage, oil)))
}

func TestDraftWithComponentsSumsNutrients(t *testing.T) {
	e := newMealEnv(t)
	cabbage, oil := tfdaVeg(t, e)
	ev := e.draft("meal", breakdownMeal(cabbage, oil))
	got, err := e.ev.Get(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	m := readMeal(t, got)
	testdb.Require(t, len(m.Entries) == 1, "entries %+v", m.Entries)
	g := m.Entries[0]
	testdb.Require(t, dec(g.Nutrients["energy"]).Equal(dec("127.9")), "energy %s", g.Nutrients["energy"])
	testdb.Require(t, g.Source == "breakdown" && g.FoodID == nil, "entry %+v", g)
	testdb.Require(t, len(g.Components) == 3, "components %+v", g.Components)
	c0, c1, c2 := g.Components[0], g.Components[1], g.Components[2]
	testdb.Require(t, c0.Name == "高麗菜" && c0.FoodName != nil && *c0.FoodName == "高麗菜" && c0.Owner != nil && *c0.Owner == "tfda" &&
		c0.Source == "tfda" && dec(c0.Nutrients["energy"]).Equal(dec("34.5")) && dec(c0.Quantity).Equal(dec("150")) && c0.Unit == "g",
		"c0 %+v", c0)
	testdb.Require(t, c1.Name == "大豆油" && dec(c1.Nutrients["energy"]).Equal(dec("88.4")), "c1 %+v", c1)
	testdb.Require(t, c2.Name == "醬油" && c2.FoodID == nil && c2.FoodName == nil && c2.Owner == nil && c2.Source == "estimate" &&
		dec(c2.Nutrients["energy"]).Equal(dec("5")), "c2 %+v", c2)
}

func TestComponentsExclusiveWithFood(t *testing.T) {
	e := newMealEnv(t)
	cabbage, _ := tfdaVeg(t, e)
	comp := fmt.Sprintf(`"components":[{"name":"高麗菜","food_id":%q,"quantity":"150","unit":"g"}]`, cabbage)
	newFood := `,"new_foods":[{"ref":"x","food":{"kind":"food","name":"x","base_amount":"1","base_unit":"份","nutrients":{},"source":"estimate"}}]`
	for _, c := range []struct{ extra, tail string }{
		{fmt.Sprintf(`"food_id":%q,"quantity":"100","unit":"g"`, cabbage), ""},
		{`"food_ref":"ref:x"`, newFood},
		{`"nutrients":{"energy":"10"}`, ""},
	} {
		payload := fmt.Sprintf(`{"entries":[%s]%s}`, entry(`"name":"炒高麗菜",`+c.extra+`,`+comp), c.tail)
		_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", payload))
		invalidField(t, err, "entries[0].components")
	}
}

func TestComponentUnknownUnit(t *testing.T) {
	e := newMealEnv(t)
	cabbage, _ := tfdaVeg(t, e)
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"炒高麗菜","components":[{"name":"高麗菜","food_id":%q,"quantity":"150","unit":"克"}]`, cabbage)))))
	invalidMsg(t, err, "entries[0].components[0].unit", "這個食物沒有這個單位")
}

func TestComponentWithoutFoodNeedsNutrients(t *testing.T) {
	e := newMealEnv(t)
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(`"name":"炒青菜","components":[{"name":"醬油","quantity":"1","unit":"小匙","source":"estimate"}]`))))
	invalidField(t, err, "entries[0].components[0].nutrients")
	_, err = e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(`"name":"炒青菜","components":[{"name":"醬油","quantity":"1","unit":"小匙","nutrients":{"energy":"5"}}]`))))
	invalidField(t, err, "entries[0].components[0].source")
}

func TestComponentUnitTooLong(t *testing.T) {
	e := newMealEnv(t)
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(`"name":"炒青菜","components":[{"name":"醬油","quantity":"1","unit":"`+strings.Repeat("匙", 21)+`","nutrients":{"energy":"5"},"source":"estimate"}]`))))
	invalidField(t, err, "entries[0].components[0].unit")
	_, err = e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(`"name":"炒青菜","components":[{"name":"醬油","quantity":"1","unit":" ","nutrients":{"energy":"5"},"source":"estimate"}]`))))
	invalidField(t, err, "entries[0].components[0].unit")
}

func TestComponentLimit(t *testing.T) {
	e := newMealEnv(t)
	items := make([]string, 31)
	for i := range items {
		items[i] = fmt.Sprintf(`{"name":"項目%d","quantity":"1","unit":"份","nutrients":{"energy":"1"},"source":"estimate"}`, i)
	}
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(`"name":"大雜燴","components":[`+strings.Join(items, ",")+`]`))))
	invalidMsg(t, err, "entries[0].components", "一筆紀錄的明細最多 30 項")
}

func TestEmptyComponentsMeansNone(t *testing.T) {
	e := newMealEnv(t)
	ev := e.draft("meal", fmt.Sprintf(`{"entries":[%s]}`, entry(`"name":"便當","components":[],"nutrients":{"energy":"800"}`)))
	g := readMeal(t, ev).Entries[0]
	testdb.Require(t, g.Source == "estimate" && dec(g.Nutrients["energy"]).Equal(dec("800")) && g.Components != nil && len(g.Components) == 0,
		"entry %+v", g)
}

func TestDraftEntryReferencesTFDAFood(t *testing.T) {
	e := newMealEnv(t)
	cabbage, _ := tfdaVeg(t, e)
	ev := e.draft("meal", fmt.Sprintf(`{"entries":[{"eaten_at":"2026-11-26T12:30:00+08:00","name":"燙高麗菜","food_id":%q,"quantity":"200","unit":"g"}]}`, cabbage))
	g := readMeal(t, ev).Entries[0]
	testdb.Require(t, g.Source == "tfda" && dec(g.Nutrients["energy"]).Equal(dec("46")) && g.FoodName != nil && *g.FoodName == "高麗菜",
		"entry %+v", g)
}

func TestConfirmDraftWithArchivedTFDAComponent(t *testing.T) {
	e := newMealEnv(t)
	cabbage, oil := tfdaVeg(t, e)
	payload := breakdownMeal(cabbage, oil)
	ev := e.draft("meal", payload)
	su := testdb.Superuser(t, e.pool)
	_, err := su.Exec(context.Background(), `UPDATE diet.foods SET status = 'archived' WHERE id = $1`, cabbage)
	testdb.Require(t, err == nil, "archive: %v", err)

	_, err = e.ev.ReplaceDraft(e.ctx, e.uid, ev.ID, e.input("meal", payload))
	testdb.Require(t, err == nil, "replace draft: %v", err)
	got, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	testdb.Require(t, len(readMeal(t, got).Entries[0].Components) == 3, "confirmed %+v", readMeal(t, got))

	_, err = e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", payload))
	invalidField(t, err, "entries[0].components[0].food_id")
}

func TestMealsListIncludesComponents(t *testing.T) {
	e := newMealEnv(t)
	cabbage, oil := tfdaVeg(t, e)
	ev := e.draft("meal", breakdownMeal(cabbage, oil))
	_, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	e.draft("meal", mealAt("2026-11-26T18:30:00+08:00", "便當", "800"))
	got, err := (&diet.MealService{Pool: e.pool}).List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01", To: "2026-11-30", IncludeDrafts: true})
	testdb.Require(t, err == nil && len(got) == 2, "list %+v %v", got, err)
	cs := got[0].Components
	testdb.Require(t, got[0].Source == "breakdown" && len(cs) == 3 && cs[0].Name == "高麗菜" && cs[0].Owner != nil && *cs[0].Owner == "tfda" &&
		cs[2].Name == "醬油", "components %+v", cs)
	testdb.Require(t, got[1].Components != nil && len(got[1].Components) == 0, "plain entry components %+v", got[1].Components)
}

func TestNewFoodsKindAlias(t *testing.T) {
	e := newMealEnv(t)
	ev := e.draft("meal", `{"entries":[{"eaten_at":"2026-11-26T15:00:00+08:00","name":"能量棒","food_ref":"ref:bar","quantity":"1","unit":"條"}],
		"new_foods":[{"ref":"bar","save":true,"food":{"kind":"packaged","name":"能量棒","base_amount":"1","base_unit":"條","nutrients":{"energy":"200"},"source":"label"}}]}`)
	got, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	g := readMeal(t, got).Entries[0]
	testdb.Require(t, g.FoodID != nil, "entry %+v", g)
	f, err := e.fs.Get(e.ctx, e.uid, uuid.MustParse(*g.FoodID))
	testdb.Require(t, err == nil && f.Kind == "food" && f.Name == "能量棒", "food %+v %v", f, err)
}

// 卡片把讀到的明細原樣送回（含唯讀的 id、food_name、owner）：接受並忽略。
func TestComponentReadOnlyFieldsIgnored(t *testing.T) {
	e := newMealEnv(t)
	cabbage, _ := tfdaVeg(t, e)
	ev := e.draft("meal", fmt.Sprintf(`{"entries":[%s]}`, entry(fmt.Sprintf(`"name":"燙青菜","components":[
		{"id":%q,"name":"高麗菜","food_id":%q,"food_name":"亂寫","owner":"me","quantity":"100","unit":"g","nutrients":{"energy":"999"}}]`,
		uuid.New(), cabbage))))
	c := readMeal(t, ev).Entries[0].Components[0]
	testdb.Require(t, *c.FoodName == "高麗菜" && *c.Owner == "tfda" && dec(c.Nutrients["energy"]).Equal(dec("23")), "component %+v", c)
}

// 來源 tfda 只限引用衛福部食品：沒有 food_id 或引用我的食品都不行。
func TestTFDASourceRequiresTFDAFood(t *testing.T) {
	e := newMealEnv(t)
	cabbage, _ := tfdaVeg(t, e)
	mine := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	const msg = "只有引用衛福部食品時來源才可以是 tfda"
	free := func(extra string) string {
		return fmt.Sprintf(`{"entries":[{"eaten_at":"2026-11-26T12:30:00+08:00","name":"便當",%s}]}`, extra)
	}
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", free(`"nutrients":{"energy":"800"},"source":"tfda"`)))
	invalidMsg(t, err, "entries[0].source", msg)
	_, err = e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", free(fmt.Sprintf(`"food_id":%q,"quantity":"1","unit":"把","source":"tfda"`, mine.ID))))
	invalidMsg(t, err, "entries[0].source", msg)
	_, err = e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", free(fmt.Sprintf(`"food_id":%q,"quantity":"100","unit":"g","source":"tfda"`, cabbage))))
	testdb.Require(t, err == nil, "tfda entry: %v", err)

	comp := func(c string) string { return free(`"components":[` + c + `]`) }
	_, err = e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", comp(`{"name":"醬油","quantity":"1","unit":"小匙","nutrients":{"energy":"5"},"source":"tfda"}`)))
	invalidMsg(t, err, "entries[0].components[0].source", msg)
	_, err = e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", comp(fmt.Sprintf(`{"name":"麵線","food_id":%q,"quantity":"1","unit":"把","source":"tfda"}`, mine.ID))))
	invalidMsg(t, err, "entries[0].components[0].source", msg)
	_, err = e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", comp(fmt.Sprintf(`{"name":"高麗菜","food_id":%q,"quantity":"100","unit":"g","source":"tfda"}`, cabbage))))
	testdb.Require(t, err == nil, "tfda component: %v", err)
}

// 明細缺營養、來源、名稱時，訊息說明兩種寫法與該填什麼。
func TestComponentErrorMessagesAreActionable(t *testing.T) {
	e := newMealEnv(t)
	create := func(comp string) error {
		_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
			entry(`"name":"炒青菜","components":[`+comp+`]`))))
		return err
	}
	invalidMsg(t, create(`{"name":"高麗菜","quantity":"200","unit":"g"}`), "entries[0].components[0].nutrients",
		"沒有 food_id 的明細要給 nutrients 與 source（例如 estimate）；有 food_id 時只給 quantity、unit")
	invalidMsg(t, create(`{"name":"醬油","quantity":"1","unit":"小匙","nutrients":{"energy":"5"}}`), "entries[0].components[0].source",
		"來源必須是 label、web、estimate、user 或 tfda；沒有 food_id 的明細 source 通常填 estimate")
	invalidMsg(t, create(`{"quantity":"1","unit":"小匙","nutrients":{"energy":"5"},"source":"estimate"}`), "entries[0].components[0].name",
		"沒有 food_id 的明細要給 name（1 到 100 字）")
}

// 草稿內容無法解碼時，訊息指出未知欄位、型別不符或無法解析的值，且不回傳整份內容。
func TestDraftDecodeErrorMessages(t *testing.T) {
	e := newMealEnv(t)
	errOf := func(payload string) *apperr.Error {
		_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", payload))
		ae, ok := errors.AsType[*apperr.Error](err)
		if !ok || ae.Code != "invalid" {
			t.Fatalf("payload %s: want invalid, got %v", payload, err)
		}
		return ae
	}
	for payload, want := range map[string][2]string{
		`{"entries":[{"\"name\"":"x"}]}`:   {"payload.diet.entries[0].\"name\"", "不支援的欄位"},
		`{"entries":"x"}`:                  {"payload.diet.entries", "型別不符，應為陣列"},
		`{"entries":[{"quantity":"abc"}]}`: {"payload.diet.entries[0].quantity", "格式不符，應為數字"},
		`{"entries":[{"name":"x"}`:         {"payload.diet", "JSON 格式錯誤"},
		`{"entries":[]} {"entries":[]}`:    {"payload.diet", "多餘的內容"},
	} {
		ae := errOf(payload)
		if ae.Field != want[0] || !strings.Contains(ae.Message, want[1]) {
			t.Errorf("payload %s: got field %q message %q, want %q / %q", payload, ae.Field, ae.Message, want[0], want[1])
		}
	}
	long := errOf(`{"entries":[{"` + strings.Repeat("長", 500) + `":"x"}]}`)
	if n := len([]rune(long.Message)) + len([]rune(long.Field)); n > 200 {
		t.Errorf("message too long: %d runes", n)
	}
}

// 解碼錯誤訊息不暴露 Go 型別名稱與使用者填的值，也不在無關欄位加 food_id 提示。
func TestDraftDecodeErrorMessagesNeutral(t *testing.T) {
	e := newMealEnv(t)
	for _, payload := range []string{`{"entries":[{"quantity":"秘密值abc"}]}`, `{"entries":[{"unit":5}]}`, `{"entries":{}}`} {
		_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", payload))
		var ae *apperr.Error
		errors.As(err, &ae)
		for _, bad := range []string{"秘密值", "payloadInput", "entryInput", "diet.", "decimal", "food_id"} {
			if strings.Contains(ae.Message, bad) {
				t.Errorf("payload %s: message %q contains %q", payload, ae.Message, bad)
			}
		}
	}
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", `{"entries":{}}`))
	var ae *apperr.Error
	errors.As(err, &ae)
	if !strings.Contains(ae.Message, "應為陣列") {
		t.Errorf("message %q", ae.Message)
	}
}

// 份量為 0 時，訊息指示模型改給最小合理用量；明細與紀錄的說法一致。
func TestQuantityZeroMessageIsActionable(t *testing.T) {
	e := newMealEnv(t)
	const want = "份量必須大於 0；無法估計時給最小合理用量（例如調味料 5 g）"
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(`"name":"炒青菜","components":[{"name":"醬油","quantity":"0","unit":"g","nutrients":{"energy":"5"},"source":"estimate"}]`))))
	invalidMsg(t, err, "entries[0].components[0].quantity", want)
	_, err = e.ev.CreateDraft(e.ctx, e.uid, e.input("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(`"name":"炒青菜","quantity":"0","unit":"盤","nutrients":{"energy":"5"},"source":"estimate"`))))
	invalidMsg(t, err, "entries[0].quantity", want)
}
