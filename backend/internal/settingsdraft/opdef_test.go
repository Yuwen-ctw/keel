package settingsdraft_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"keel/internal/diet"
	"keel/internal/platform/inputdef"
	"keel/internal/settingsdraft"
)

// 每種 op 的定義只列出該種類的欄位；全部 op 的欄位聯集必須等於 Op 結構（op 本身除外）。
func TestOpDefsCoverOpStruct(t *testing.T) {
	union := map[string]bool{}
	for _, name := range settingsdraft.OpOrder {
		def, ok := settingsdraft.OpDefs[name]
		if !ok {
			t.Fatalf("OpDefs 缺少 %s", name)
		}
		for _, f := range def.Fields {
			union[f.Name] = true
		}
	}
	if len(settingsdraft.OpDefs) != len(settingsdraft.OpOrder) {
		t.Fatalf("OpDefs %d 種，OpOrder %d 種", len(settingsdraft.OpDefs), len(settingsdraft.OpOrder))
	}
	whole := &inputdef.Def{}
	for name := range union {
		whole.Fields = append(whole.Fields, inputdef.Field{Name: name})
	}
	whole.Fields = append(whole.Fields, inputdef.Field{Name: "op"})
	inputdef.CheckMatches(t, whole, reflect.TypeOf(settingsdraft.Op{}))
}

func TestOpDefsRefsAndFoodReuse(t *testing.T) {
	cats := map[string][]string{
		"category_create":    {"parent_id"},
		"category_rename":    {"id"},
		"category_merge":     {"id", "into"},
		"category_archive":   {"id"},
		"budget_rule_create": {"expense_category_id", "budget_id"},
	}
	for op, wantFields := range cats {
		var got []string
		for _, f := range settingsdraft.OpDefs[op].Fields {
			if f.Ref != "" {
				if f.Ref != "c" {
					t.Errorf("%s.%s 的 Ref = %q，應為 c", op, f.Name, f.Ref)
				}
				got = append(got, f.Name)
			}
		}
		if !slices.Equal(got, wantFields) {
			t.Errorf("%s 的 Ref 欄位 = %v，應為 %v", op, got, wantFields)
		}
	}
	for _, op := range []string{"food_update", "food_archive"} {
		var id *inputdef.Field
		for i, f := range settingsdraft.OpDefs[op].Fields {
			if f.Name == "id" {
				id = &settingsdraft.OpDefs[op].Fields[i]
			}
		}
		if id == nil || id.Ref != "f" {
			t.Errorf("%s 的 id 應為 Ref f：%+v", op, id)
		}
	}
	for _, op := range []string{"food_create", "food_update"} {
		var food *inputdef.Field
		for i, f := range settingsdraft.OpDefs[op].Fields {
			if f.Name == "food" {
				food = &settingsdraft.OpDefs[op].Fields[i]
			}
		}
		if food == nil || food.Elem == nil || food.Elem.Name != "food" || !food.Required {
			t.Errorf("%s 的 food 應必填並重用食品定義：%+v", op, food)
		}
	}
	// food 內食材的 food_id 路徑帶 f
	var paths []string
	for _, p := range settingsdraft.OpDefs["food_create"].IDPaths() {
		paths = append(paths, p.String())
	}
	if !slices.Contains(paths, "food.ingredients[*].food_id") {
		t.Errorf("food_create 的 ID 路徑 = %v", paths)
	}
}

func TestOpDefsDescribeKeepsRules(t *testing.T) {
	cc := settingsdraft.OpDefs["category_create"].Describe()
	for _, w := range []string{"expense｜income｜budget｜tag", "TWD｜USD", "預設 TWD，子預算沿用上層、不可另給"} {
		if !strings.Contains(cc, w) {
			t.Errorf("category_create 說明缺少 %q：\n%s", w, cc)
		}
	}
	nt := settingsdraft.OpDefs["nutrient_target_set"].Describe()
	for _, k := range diet.NutrientKeys {
		if !strings.Contains(nt, k) {
			t.Errorf("nutrient_target_set 說明缺少 %s", k)
		}
	}
}
