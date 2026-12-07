package inputdef_test

import (
	"reflect"
	"strings"
	"testing"

	"keel/internal/platform/inputdef"
)

func sampleDef() *inputdef.Def {
	return &inputdef.Def{
		Name: "food",
		Fields: []inputdef.Field{
			{Name: "kind", Kind: inputdef.KindString, Required: true, Enum: []string{"food", "recipe"}, Desc: "種類"},
			{Name: "note", Kind: inputdef.KindString, Desc: "備註"},
			{Name: "ingredients", Kind: inputdef.KindArray, Desc: "食材", Elem: &inputdef.Def{
				Name: "ingredient",
				Fields: []inputdef.Field{
					{Name: "food_id", Kind: inputdef.KindString, Required: true, Ref: "f", Desc: "食品"},
					{Name: "quantity", Kind: inputdef.KindDecimal, Required: true, Desc: "數量"},
				},
			}},
		},
	}
}

func TestDescribeListsFieldsAndEnums(t *testing.T) {
	got := sampleDef().Describe()
	want := strings.Join([]string{
		"kind（字串，必填，food｜recipe）：種類",
		"note（字串）：備註",
		"ingredients（陣列）：食材",
		"  food_id（字串，必填）：食品",
		"  quantity（小數，必填）：數量",
	}, "\n")
	if got != want {
		t.Fatalf("Describe =\n%s\nwant\n%s", got, want)
	}
}

func TestIDPaths(t *testing.T) {
	d := sampleDef()
	d.Fields = append(d.Fields, inputdef.Field{Name: "owner", Kind: inputdef.KindString, Ref: "c"})
	paths := d.IDPaths()
	var got []string
	for _, p := range paths {
		got = append(got, p.String())
	}
	want := []string{"ingredients[*].food_id", "owner"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("IDPaths = %v, want %v", got, want)
	}
	for _, p := range paths {
		if d.RefAt(p) == "" {
			t.Fatalf("RefAt(%s) 為空", p)
		}
	}
	if got := d.RefAt(paths[1]); got != "c" {
		t.Fatalf("RefAt(owner) = %q", got)
	}
	if got := d.RefAt(inputdef.Path{"ingredients"}); got != "" {
		t.Fatalf("RefAt(ingredients) = %q, want 空", got)
	}
	if got := d.RefAt(inputdef.Path{"nope"}); got != "" {
		t.Fatalf("RefAt(nope) = %q, want 空", got)
	}
}

func TestApplyRecursesAINormalizeOnlyWhenAI(t *testing.T) {
	mk := func() map[string]any {
		return map[string]any{"ingredients": []any{map[string]any{"x": 1}, map[string]any{}}}
	}
	d := &inputdef.Def{
		Fields: []inputdef.Field{{Name: "ingredients", Kind: inputdef.KindArray, Elem: &inputdef.Def{
			Normalize:   func(m map[string]any) { m["n"] = true },
			AINormalize: func(m map[string]any) { m["ai"] = true },
		}}},
		Normalize: func(m map[string]any) { m["top"] = true },
	}
	raw := mk()
	d.Apply(raw, false)
	el := raw["ingredients"].([]any)[0].(map[string]any)
	if raw["top"] != true || el["n"] != true || el["ai"] != nil {
		t.Fatalf("ai=false: %v", raw)
	}
	raw = mk()
	d.Apply(raw, true)
	for _, e := range raw["ingredients"].([]any) {
		m := e.(map[string]any)
		if m["n"] != true || m["ai"] != true {
			t.Fatalf("ai=true: %v", raw)
		}
	}
}

func TestApplyObjectElemAndMissing(t *testing.T) {
	d := &inputdef.Def{Fields: []inputdef.Field{
		{Name: "obj", Kind: inputdef.KindObject, Elem: &inputdef.Def{Normalize: func(m map[string]any) { m["n"] = 1 }}},
		{Name: "absent", Kind: inputdef.KindObject, Elem: &inputdef.Def{Normalize: func(m map[string]any) { m["n"] = 1 }}},
	}}
	raw := map[string]any{"obj": map[string]any{}}
	d.Apply(raw, true)
	if raw["obj"].(map[string]any)["n"] != 1 || raw["absent"] != nil {
		t.Fatalf("%v", raw)
	}
}

func TestVisitStrings(t *testing.T) {
	raw := map[string]any{
		"owner":       "c1",
		"ingredients": []any{map[string]any{"food_id": "f1"}, map[string]any{"food_id": "f2"}, map[string]any{}},
	}
	d := sampleDef()
	d.Fields = append(d.Fields, inputdef.Field{Name: "owner", Kind: inputdef.KindString, Ref: "c"})
	for _, p := range d.IDPaths() {
		inputdef.VisitStrings(raw, p, func(s string) string { return s + "!" })
	}
	if raw["owner"] != "c1!" {
		t.Fatalf("%v", raw)
	}
	ing := raw["ingredients"].([]any)
	if ing[0].(map[string]any)["food_id"] != "f1!" || ing[1].(map[string]any)["food_id"] != "f2!" {
		t.Fatalf("%v", raw)
	}
}

type matchInner struct {
	FoodID string `json:"food_id"`
	Qty    string `json:"quantity,omitempty"`
}
type matchEmbedded struct {
	Note string `json:"note"`
}
type matchGood struct {
	matchEmbedded
	Kind    string       `json:"kind"`
	Skip    string       `json:"-"`
	Items   []matchInner `json:"items,omitempty"`
	private string
}

func goodDef() *inputdef.Def {
	return &inputdef.Def{Fields: []inputdef.Field{
		{Name: "kind", Kind: inputdef.KindString},
		{Name: "note", Kind: inputdef.KindString},
		{Name: "items", Kind: inputdef.KindArray, Elem: &inputdef.Def{Fields: []inputdef.Field{
			{Name: "food_id", Kind: inputdef.KindString},
			{Name: "quantity", Kind: inputdef.KindString},
		}}},
	}}
}

func TestCheckMatchesPasses(t *testing.T) {
	inputdef.CheckMatches(t, goodDef(), reflect.TypeFor[matchGood]())
	inputdef.CheckMatches(t, goodDef(), reflect.TypeFor[*matchGood]())
}

type fakeTB struct {
	testing.TB
	errs []string
}

func (f *fakeTB) Helper() {}
func (f *fakeTB) Errorf(format string, args ...any) {
	f.errs = append(f.errs, strings.TrimSpace(format))
}

func TestCheckMatchesReportsMismatch(t *testing.T) {
	d := goodDef()
	d.Fields = d.Fields[1:]                                                               // 少 kind
	d.Fields = append(d.Fields, inputdef.Field{Name: "ghost", Kind: inputdef.KindString}) // 多 ghost
	d.Fields[1].Elem.Fields = d.Fields[1].Elem.Fields[:1]                                 // 巢狀少 quantity
	f := &fakeTB{}
	inputdef.CheckMatches(f, d, reflect.TypeFor[matchGood]())
	if len(f.errs) != 3 {
		t.Fatalf("errs = %v", f.errs)
	}
}

func TestIDPathsPlainArrayOfIDs(t *testing.T) {
	d := &inputdef.Def{Fields: []inputdef.Field{
		{Name: "add_tag_ids", Kind: inputdef.KindArray, Ref: "c"},
	}}
	paths := d.IDPaths()
	if len(paths) != 1 || paths[0].String() != "add_tag_ids[*]" {
		t.Fatalf("IDPaths = %v", paths)
	}
	raw := map[string]any{"add_tag_ids": []any{"c1", "c2", 3}}
	inputdef.VisitStrings(raw, paths[0], func(s string) string { return s + "!" })
	got := raw["add_tag_ids"].([]any)
	if got[0] != "c1!" || got[1] != "c2!" || got[2] != 3 {
		t.Fatalf("%v", raw)
	}
}

type dashTag struct {
	Skip string `json:"-"`
	Dash string `json:"-,"`
}

func TestCheckMatchesDashTag(t *testing.T) {
	d := &inputdef.Def{Fields: []inputdef.Field{{Name: "-", Kind: inputdef.KindString}}}
	inputdef.CheckMatches(t, d, reflect.TypeFor[dashTag]())
}

func TestDescribeSkipsReadOnlyButKeepsIDPaths(t *testing.T) {
	d := &inputdef.Def{Name: "line", Desc: "明細", Fields: []inputdef.Field{
		{Name: "id", Kind: inputdef.KindString, Ref: "x", ReadOnly: true},
		{Name: "note", Kind: inputdef.KindString},
	}}
	if got := d.Describe(); got != "note（字串）" {
		t.Fatalf("Describe = %q，唯讀欄位不應列出", got)
	}
	paths := d.IDPaths()
	if len(paths) != 1 || paths[0].String() != "id" {
		t.Fatalf("唯讀的 ID 欄位仍要在 IDPaths：%v", paths)
	}
	type line struct {
		ID   string `json:"id"`
		Note string `json:"note"`
	}
	inputdef.CheckMatches(t, d, reflect.TypeOf(line{}))
}
