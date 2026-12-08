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
	if strings.Contains(d, "food_name（") {
		t.Errorf("唯讀欄位 food_name 不應列出")
	}
}

func TestAmendableFieldNames(t *testing.T) {
	got := AmendableFieldNames()
	want := []string{"eaten_at", "meal_tag", "name", "food_id", "quantity", "unit", "nutrients", "note", "components"}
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

// 多型 ID 欄位（拆解明細的 id）用 Ref "*"；new_foods 的 food 只描述 kind=food 適用的欄位。
func TestMealDefsPolymorphicRefAndNewFoodFields(t *testing.T) {
	for _, f := range ComponentDef.Fields {
		if f.Name == "id" && f.Ref != "*" {
			t.Errorf("ComponentDef.id 的 Ref = %q，應為 *", f.Ref)
		}
	}
	var food *inputdef.Def
	for _, f := range NewFoodDef.Fields {
		if f.Name == "food" {
			food = f.Elem
		}
	}
	for _, f := range food.Fields {
		if f.Name == "ingredients" {
			t.Errorf("new_foods 的 food 不應有只用於組合的 ingredients")
		}
		if f.Name == "kind" && !reflect.DeepEqual(f.Enum, []string{"food"}) {
			t.Errorf("new_foods 的 food.kind 應只有 food：%v", f.Enum)
		}
	}
	// 食品定義本身不受影響
	hasIng := false
	for _, f := range FoodDef.Fields {
		hasIng = hasIng || f.Name == "ingredients"
	}
	if !hasIng {
		t.Errorf("FoodDef 應仍有 ingredients")
	}
}
