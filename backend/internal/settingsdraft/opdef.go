package settingsdraft

import (
	"keel/internal/diet"
	"keel/internal/platform/inputdef"
)

// OpOrder 是各種 op 在說明中的排列順序。
var OpOrder = []string{
	"category_create", "category_rename", "category_merge", "category_archive",
	"budget_rule_create", "nutrient_target_set", "food_create", "food_update", "food_archive",
}

// OpDefs 是各種 op 的輸入格式定義，鍵為 op 種類：只列出該種類可以使用的欄位（op 本身除外），
// Required 為必填、其餘為選填；驗證用的 opSpecs 也由它產生。ID 欄位都宣告代號種類（Ref）：
// 分類 op 的 id、into、parent_id、expense_category_id、budget_id 為分類（c），食品 op 的 id 為食品（f）。
// food 重用食品定義（diet.FoodDef）。
var OpDefs = map[string]*inputdef.Def{
	"category_create": {
		Name: "category_create", Desc: "新增分類",
		Fields: []inputdef.Field{
			{Name: "kind", Kind: inputdef.KindString, Required: true, Enum: []string{"expense", "income", "budget", "tag"}},
			{Name: "name", Kind: inputdef.KindString, Required: true},
			{Name: "ref", Kind: inputdef.KindString, Desc: "代稱，同一份清單中較後面的 op 可用 ref:<代稱> 指向這個分類"},
			{Name: "parent_id", Kind: inputdef.KindString, Ref: "c"},
			{Name: "nature", Kind: inputdef.KindString},
			{Name: "currency", Kind: inputdef.KindString, Enum: []string{"TWD", "USD"},
				Desc: "預算可選填，預設 TWD，子預算沿用上層、不可另給"},
		},
	},
	"category_rename": {
		Name: "category_rename", Desc: "分類改名",
		Fields: []inputdef.Field{
			{Name: "id", Kind: inputdef.KindString, Required: true, Ref: "c"},
			{Name: "name", Kind: inputdef.KindString, Required: true},
		},
	},
	"category_merge": {
		Name: "category_merge", Desc: "合併分類",
		Fields: []inputdef.Field{
			{Name: "id", Kind: inputdef.KindString, Required: true, Ref: "c"},
			{Name: "into", Kind: inputdef.KindString, Required: true, Ref: "c"},
		},
	},
	"category_archive": {
		Name: "category_archive", Desc: "封存分類",
		Fields: []inputdef.Field{
			{Name: "id", Kind: inputdef.KindString, Required: true, Ref: "c"},
		},
	},
	"budget_rule_create": {
		Name: "budget_rule_create", Desc: "新增預算規則",
		Fields: []inputdef.Field{
			{Name: "expense_category_id", Kind: inputdef.KindString, Required: true, Ref: "c"},
			{Name: "budget_id", Kind: inputdef.KindString, Required: true, Ref: "c"},
			{Name: "effective_from", Kind: inputdef.KindDate, Required: true},
		},
	},
	"nutrient_target_set": {
		Name: "nutrient_target_set", Desc: "營養素門檻",
		Fields: []inputdef.Field{
			{Name: "nutrient", Kind: inputdef.KindString, Required: true, Enum: diet.NutrientKeys},
			{Name: "min", Kind: inputdef.KindString},
			{Name: "max", Kind: inputdef.KindString},
		},
	},
	"food_create": {
		Name: "food_create", Desc: "新增食品",
		Fields: []inputdef.Field{
			{Name: "food", Kind: inputdef.KindObject, Required: true, Elem: diet.FoodDef,
				Desc: "組合（kind=recipe）另給 ingredients，其 food_id 可寫 ref:<較前面 food_create 的 ref>"},
			{Name: "ref", Kind: inputdef.KindString, Desc: "代稱，較後面 food_create 的食材 food_id 可寫 ref:<代稱>"},
		},
	},
	"food_update": {
		Name: "food_update", Desc: "修改既有的自己的食品",
		Fields: []inputdef.Field{
			{Name: "id", Kind: inputdef.KindString, Required: true, Ref: "f"},
			{Name: "food", Kind: inputdef.KindObject, Required: true, Elem: diet.FoodDef,
				Desc: "組合（kind=recipe）另給 ingredients，其 food_id 可寫 ref:<較前面 food_create 的 ref>"},
			{Name: "from_lookup", Kind: inputdef.KindBool},
		},
	},
	"food_archive": {
		Name: "food_archive", Desc: "封存食品",
		Fields: []inputdef.Field{
			{Name: "id", Kind: inputdef.KindString, Required: true, Ref: "f"},
		},
	},
}

// opSpecsFromDefs 由 OpDefs 產生各 op 的必填與選填欄位（依定義的欄位順序）。
func opSpecsFromDefs() map[string]opSpec {
	out := make(map[string]opSpec, len(OpDefs))
	for name, def := range OpDefs {
		var s opSpec
		for _, f := range def.Fields {
			if f.Required {
				s.required = append(s.required, f.Name)
			} else {
				s.optional = append(s.optional, f.Name)
			}
		}
		out[name] = s
	}
	return out
}
