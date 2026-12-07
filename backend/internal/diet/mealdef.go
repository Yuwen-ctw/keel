package diet

import (
	"strings"

	"keel/internal/platform/inputdef"
)

// nutrientKeysText 是說明用的營養素鍵清單（熱量為 kcal、鈉為 mg）。
var nutrientKeysText = func() string {
	units := map[string]string{"energy": "（kcal）", "sodium": "（mg）"}
	keys := make([]string, len(NutrientKeys))
	for i, k := range NutrientKeys {
		keys[i] = k + units[k]
	}
	return strings.Join(keys, "、")
}()

// nutrientsHelp 是 nutrients 欄位的說明：鍵、預設值與數值格式。
var nutrientsHelp = "鍵為 " + nutrientKeysText + "，未知為 0；數值一律字串"

// ComponentDef 是飲食紀錄拆解明細的輸入格式定義（payload.diet.entries[].components[]）。
// food_name、owner 為唯讀；id 只在修改已入帳紀錄時用來對應目前的明細。
var ComponentDef = &inputdef.Def{
	Name: "component", Desc: "拆解明細",
	Fields: []inputdef.Field{
		{Name: "id", Kind: inputdef.KindString, Ref: "*", Desc: "只在修改已入帳紀錄時用來對應目前的明細"},
		{Name: "name", Kind: inputdef.KindString},
		{Name: "food_id", Kind: inputdef.KindString, Ref: "f", Desc: "引用食品（我的或衛福部食品，衛福部用 g）"},
		{Name: "food_name", Kind: inputdef.KindString, ReadOnly: true},
		{Name: "owner", Kind: inputdef.KindString, ReadOnly: true},
		{Name: "quantity", Kind: inputdef.KindDecimal},
		{Name: "unit", Kind: inputdef.KindString},
		{Name: "nutrients", Kind: inputdef.KindObject, Desc: nutrientsHelp},
		{Name: "source", Kind: inputdef.KindString, Enum: []string{"estimate", "label", "web", "user"},
			Desc: "一般估算填 estimate；tfda 只限引用衛福部食品"},
	},
}

// NewFoodDef 是飲食草稿 new_foods 每一項的輸入格式定義；food 重用食品定義。
var NewFoodDef = &inputdef.Def{
	Name: "new_food", Desc: "新食物",
	Fields: []inputdef.Field{
		{Name: "ref", Kind: inputdef.KindString, Desc: "代稱，紀錄以 food_ref=ref:<代稱> 引用"},
		{Name: "save", Kind: inputdef.KindBool},
		{Name: "food", Kind: inputdef.KindObject, Elem: newFoodElem(), Desc: "kind=food；looked_up_at 照抄查詢結果"},
	},
}

// MealEntryDef 是飲食紀錄（payload.diet.entries[]）的輸入格式定義；id、food_name 為唯讀。
var MealEntryDef = &inputdef.Def{
	Name: "meal_entry", Desc: "飲食紀錄",
	Fields: []inputdef.Field{
		{Name: "id", Kind: inputdef.KindString, Ref: "m", ReadOnly: true},
		{Name: "eaten_at", Kind: inputdef.KindTime, Desc: "如 2026-11-26T12:30:00+08:00，省略為現在"},
		{Name: "meal_tag", Kind: inputdef.KindString, Enum: []string{"breakfast", "lunch", "dinner", "snack"}},
		{Name: "name", Kind: inputdef.KindString},
		{Name: "food_id", Kind: inputdef.KindString, Ref: "f", Desc: "引用我的或衛福部食品；引用時須給 quantity、unit，營養由程式換算"},
		{Name: "food_ref", Kind: inputdef.KindString, Desc: "ref:<new_foods 的 ref>；引用時須給 quantity、unit，營養由程式換算"},
		{Name: "food_name", Kind: inputdef.KindString, ReadOnly: true},
		{Name: "quantity", Kind: inputdef.KindDecimal},
		{Name: "unit", Kind: inputdef.KindString},
		{Name: "nutrients", Kind: inputdef.KindObject,
			Desc: "沒有 food_id 就一定要給 nutrients（9 個鍵的字串數值）與 name；" + nutrientsHelp},
		{Name: "source", Kind: inputdef.KindString, Enum: []string{"label", "web", "estimate", "user"}},
		{Name: "note", Kind: inputdef.KindString},
		{Name: "components", Kind: inputdef.KindArray, Elem: ComponentDef,
			Desc: "拆解明細，每項只有兩種寫法：(1) 引用食品：food_id + quantity + unit，不要再給 name、nutrients、source；" +
				"(2) 獨立食材：name + quantity + unit + nutrients + source（tfda 只限引用衛福部食品）。" +
				"有 components 時該筆不給 food_id、food_ref、nutrients、source（程式設為 breakdown），quantity、unit 仍可給，表示幾份（例如 1 盤），可省略"},
	},
}

// AmendableFieldNames 回傳修改提案中飲食紀錄的 set 可用欄位（白名單），依紀錄定義的欄位順序。
func AmendableFieldNames() []string {
	var out []string
	for _, f := range MealEntryDef.Fields {
		if amendableFields[f.Name] {
			out = append(out, f.Name)
		}
	}
	return out
}

// newFoodElem 是 new_foods[].food 的定義：重用食品定義的欄位與整理規則，
// 但飲食草稿的新食物 kind 只能是 food，所以去掉只用於組合的 ingredients，kind 只列 food。
func newFoodElem() *inputdef.Def {
	d := &inputdef.Def{Name: FoodDef.Name, Desc: FoodDef.Desc, Normalize: FoodDef.Normalize, AINormalize: FoodDef.AINormalize}
	for _, f := range FoodDef.Fields {
		switch f.Name {
		case "ingredients":
			continue
		case "kind":
			f.Enum = []string{"food"}
		}
		d.Fields = append(d.Fields, f)
	}
	return d
}
