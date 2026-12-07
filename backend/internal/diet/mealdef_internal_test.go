package diet

import (
	"reflect"
	"strings"
	"testing"

	"keel/internal/platform/inputdef"
)

func TestMealDefsMatchStructs(t *testing.T) {
	inputdef.CheckMatches(t, MealEntryDef, reflect.TypeOf(entryInput{}))
	inputdef.CheckMatches(t, ComponentDef, reflect.TypeOf(ComponentInput{}))
	inputdef.CheckMatches(t, NewFoodDef, reflect.TypeOf(newFoodInput{}))
}

func TestMealDefsRefsAndReuse(t *testing.T) {
	var got []string
	for _, p := range MealEntryDef.IDPaths() {
		got = append(got, p.String())
	}
	want := []string{"id", "food_id", "components[*].id", "components[*].food_id"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MealEntryDef.IDPaths = %v，應為 %v", got, want)
	}
	// new_foods 的元素重用食品定義，ingredients 的 food_id 帶 f
	var foodElem *inputdef.Def
	for _, f := range NewFoodDef.Fields {
		if f.Name == "food" {
			foodElem = f.Elem
		}
	}
	if foodElem == nil || foodElem.Name != "food" {
		t.Fatalf("NewFoodDef.food 應重用食品定義：%+v", foodElem)
	}
}

func TestMealDefsDescribeNutrientKeysAndRules(t *testing.T) {
	d := MealEntryDef.Describe()
	for _, k := range NutrientKeys {
		if !strings.Contains(d, k) {
			t.Errorf("說明缺少營養鍵 %s：\n%s", k, d)
		}
	}
	for _, w := range []string{"tfda 只限引用衛福部食品", "estimate｜label｜web｜user", "營養由程式換算"} {
		if !strings.Contains(d, w) {
			t.Errorf("說明缺少 %q：\n%s", w, d)
		}
	}
	for _, name := range []string{"eaten_at", "food_name"} {
		_ = name
	}
	if strings.Contains(d, "food_name（") {
		t.Errorf("唯讀欄位 food_name 不應列出")
	}
}

func TestAmendableFieldNames(t *testing.T) {
	got := AmendableFieldNames()
	want := []string{"eaten_at", "meal_tag", "name", "quantity", "unit", "nutrients", "note", "components"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AmendableFieldNames = %v，應為 %v", got, want)
	}
	for _, n := range got {
		if !amendableFields[n] {
			t.Errorf("%s 不在修改白名單", n)
		}
	}
	if len(got) != len(amendableFields) {
		t.Errorf("白名單 %d 個欄位，定義只列出 %d 個", len(amendableFields), len(got))
	}
}
