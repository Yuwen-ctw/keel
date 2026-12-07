// Package inputdef 描述輸入內容的格式（欄位、型別、必填、可選值、說明、記錄 ID 欄位與整理規則）。
// 同一份定義產生 AI 工具說明、AI 輸入整理、ID 欄位清單（記錄代號換回 UUID 用），
// 並以測試輔助確認定義與 Go 結構一致。
package inputdef

import (
	"reflect"
	"strings"
	"testing"
)

// Kind 是欄位的值型別。
type Kind string

const (
	KindString  Kind = "string"
	KindNumber  Kind = "number"
	KindDecimal Kind = "decimal"
	KindBool    Kind = "bool"
	KindObject  Kind = "object"
	KindArray   Kind = "array"
	KindTime    Kind = "time"
	KindDate    Kind = "date"
)

var kindLabels = map[Kind]string{
	KindString:  "字串",
	KindNumber:  "數字",
	KindDecimal: "小數",
	KindBool:    "布林",
	KindObject:  "物件",
	KindArray:   "陣列",
	KindTime:    "時間，RFC 3339",
	KindDate:    "日期，YYYY-MM-DD",
}

// Field 是定義中的一個欄位。
type Field struct {
	Name     string
	Kind     Kind
	Required bool
	Enum     []string
	Desc     string
	Ref      string // 記錄 ID 欄位的代號種類（"c" "a" "i" "e" "x" "m" "f" "p"，"*" 為任何種類），非 ID 為空
	Elem     *Def   // array 的元素或 object 的內容
	ReadOnly bool   // 唯讀欄位：讀取時才有、輸入時忽略；不出現在說明，但仍參與結構比對與 ID 欄位清單
}

// Def 是一種輸入內容的定義。
type Def struct {
	Name        string
	Desc        string // 這種內容的簡短中文名稱（例如「支出」），供說明分段標題使用
	Fields      []Field
	Normalize   func(map[string]any) // HTTP 與 AI 都套用
	AINormalize func(map[string]any) // 只在 AI 入口
}

// ArrayElem 是 Path 中代表「陣列每個元素」的片段。
const ArrayElem = "[*]"

// Path 是從物件根到某欄位的路徑：欄位名稱，遇到陣列時接 ArrayElem。
type Path []string

// String 回傳 ingredients[*].food_id 形式。
func (p Path) String() string {
	var b strings.Builder
	for i, s := range p {
		if s == ArrayElem {
			b.WriteString(s)
			continue
		}
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(s)
	}
	return b.String()
}

// Describe 產生工具說明用的欄位文字，每個欄位一行，巢狀內容縮排兩格；唯讀欄位不列出。
func (d *Def) Describe() string {
	var lines []string
	d.describe(&lines, 0)
	return strings.Join(lines, "\n")
}

func (d *Def) describe(lines *[]string, depth int) {
	indent := strings.Repeat("  ", depth)
	for _, f := range d.Fields {
		if f.ReadOnly {
			continue
		}
		attrs := []string{kindLabels[f.Kind]}
		if f.Required {
			attrs = append(attrs, "必填")
		}
		if len(f.Enum) > 0 {
			attrs = append(attrs, strings.Join(f.Enum, "｜"))
		}
		line := indent + f.Name + "（" + strings.Join(attrs, "，") + "）"
		if f.Desc != "" {
			line += "：" + f.Desc
		}
		*lines = append(*lines, line)
		if f.Elem != nil {
			f.Elem.describe(lines, depth+1)
		}
	}
}

// IDPaths 回傳所有 Ref 欄位的路徑（陣列元素以 [*] 表示）。
func (d *Def) IDPaths() []Path {
	var out []Path
	d.collectIDPaths(nil, &out)
	return out
}

func (d *Def) collectIDPaths(prefix Path, out *[]Path) {
	for _, f := range d.Fields {
		p := append(append(Path{}, prefix...), f.Name)
		if f.Ref != "" {
			if f.Kind == KindArray && f.Elem == nil {
				// 純 ID 字串清單：每個元素都是代號
				p = append(p, ArrayElem)
			}
			*out = append(*out, p)
		}
		if f.Elem != nil {
			sub := p
			if f.Kind == KindArray {
				sub = append(append(Path{}, p...), ArrayElem)
			}
			f.Elem.collectIDPaths(sub, out)
		}
	}
}

// RefAt 回傳路徑 p（IDPaths 的格式）所指欄位的代號種類；路徑不存在或不是 ID 欄位時回空字串。
func (d *Def) RefAt(p Path) string {
	cur := d
	for i := 0; i < len(p); i++ {
		var f *Field
		for j := range cur.Fields {
			if cur.Fields[j].Name == p[i] {
				f = &cur.Fields[j]
				break
			}
		}
		if f == nil {
			return ""
		}
		rest := p[i+1:]
		if f.Kind == KindArray && len(rest) > 0 && rest[0] == ArrayElem {
			rest = rest[1:]
			i++
		}
		if len(rest) == 0 {
			return f.Ref
		}
		if f.Elem == nil {
			return ""
		}
		cur = f.Elem
	}
	return ""
}

// VisitStrings 沿路徑走訪 raw 中的字串值，以 fn 的回傳值取代；路徑上缺少或型別不符的部分略過。
func VisitStrings(raw map[string]any, p Path, fn func(string) string) {
	visit(raw, p, fn)
}

func visit(node any, p Path, fn func(string) string) {
	if len(p) == 0 {
		return
	}
	if p[0] == ArrayElem {
		arr, ok := node.([]any)
		if !ok {
			return
		}
		for i, e := range arr {
			if len(p) == 1 {
				if s, ok := e.(string); ok {
					arr[i] = fn(s)
				}
				continue
			}
			visit(e, p[1:], fn)
		}
		return
	}
	m, ok := node.(map[string]any)
	if !ok {
		return
	}
	if len(p) == 1 {
		if s, ok := m[p[0]].(string); ok {
			m[p[0]] = fn(s)
		}
		return
	}
	visit(m[p[0]], p[1:], fn)
}

// Apply 依序套用 Normalize 與（ai 為 true 時）AINormalize，並遞迴到 object 與 array 的 Elem。
func (d *Def) Apply(raw map[string]any, ai bool) {
	if raw == nil {
		return
	}
	if d.Normalize != nil {
		d.Normalize(raw)
	}
	if ai && d.AINormalize != nil {
		d.AINormalize(raw)
	}
	for _, f := range d.Fields {
		if f.Elem == nil {
			continue
		}
		switch v := raw[f.Name].(type) {
		case map[string]any:
			if f.Kind == KindObject {
				f.Elem.Apply(v, ai)
			}
		case []any:
			if f.Kind == KindArray {
				for _, e := range v {
					if m, ok := e.(map[string]any); ok {
						f.Elem.Apply(m, ai)
					}
				}
			}
		}
	}
}

// CheckMatches 是測試輔助：確認 Def 的欄位名稱（含巢狀 Elem）與 Go 結構的 json 標籤一致。
func CheckMatches(t testing.TB, d *Def, goType reflect.Type) {
	t.Helper()
	checkMatches(t, d, goType, "")
}

func checkMatches(t testing.TB, d *Def, goType reflect.Type, prefix string) {
	t.Helper()
	goType = deref(goType)
	if goType.Kind() != reflect.Struct {
		t.Errorf("%s不是結構型別：%s", prefix, goType)
		return
	}
	goFields := map[string]reflect.Type{}
	collectJSONFields(goType, goFields)
	defNames := map[string]bool{}
	for _, f := range d.Fields {
		defNames[f.Name] = true
		gt, ok := goFields[f.Name]
		if !ok {
			t.Errorf("定義的欄位 %s%s 在 Go 結構 %s 中不存在", prefix, f.Name, goType)
			continue
		}
		if f.Elem != nil {
			et := deref(gt)
			if et.Kind() == reflect.Slice || et.Kind() == reflect.Array {
				et = et.Elem()
			}
			// Elem 對應 map 或非結構型別時，無從比對欄位名稱，略過巢狀檢查
			if deref(et).Kind() == reflect.Struct {
				checkMatches(t, f.Elem, et, prefix+f.Name+".")
			}
		}
	}
	for name := range goFields {
		if !defNames[name] {
			t.Errorf("Go 結構 %s 的欄位 %s%s 沒有出現在定義中", goType, prefix, name)
		}
	}
}

func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func collectJSONFields(t reflect.Type, out map[string]reflect.Type) {
	for i := range t.NumField() {
		sf := t.Field(i)
		tag, hasTag := sf.Tag.Lookup("json")
		name, _, _ := strings.Cut(tag, ",")
		if tag == "-" { // 只有恰為 "-" 才略過；"-," 是名為 "-" 的欄位（同 encoding/json）
			continue
		}
		if sf.Anonymous && (!hasTag || name == "") {
			if et := deref(sf.Type); et.Kind() == reflect.Struct {
				collectJSONFields(et, out)
				continue
			}
		}
		if !sf.IsExported() {
			continue
		}
		if name == "" {
			name = sf.Name
		}
		out[name] = sf.Type
	}
}
