package tools

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"keel/internal/agent/refs"
	"keel/internal/diet"
	"keel/internal/finance"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/inputdef"
	"keel/internal/settingsdraft"
)

// 工具參數結構以 struct tag 標示記錄 ID：
//   - ref:"<種類>"：string 或 []string 欄位，值為該種類的代號（"*" 為任何種類）。
//   - refdef:"<定義>"：map[string]any 或 []map[string]any 欄位，依輸入格式定義的 ID 欄位（IDPaths）解析。
//
// 其他結構、結構清單欄位遞迴走訪。值以 localRefPrefix 開頭者是同一份內容中的代稱，不是記錄 ID，原樣保留。
const localRefPrefix = "ref:"

// financeDef 把 finance 物件（鍵為 expenses 等明細陣列）包成一份定義，ID 欄位來自各明細定義。
var financeDef = func() *inputdef.Def {
	d := &inputdef.Def{Name: "finance"}
	for _, k := range slices.Sorted(maps.Keys(finance.LineDefs)) {
		d.Fields = append(d.Fields, inputdef.Field{Name: k, Kind: inputdef.KindArray, Elem: finance.LineDefs[k]})
	}
	return d
}()

// amendSetDefs 是修改提案 set 依目標種類（target）適用的定義：set 的鍵與該明細的欄位同名。
var amendSetDefs = map[string]*inputdef.Def{
	"expense_line":     finance.LineDefs["expenses"],
	"income_line":      finance.LineDefs["incomes"],
	"budget_entry":     finance.LineDefs["budget_entries"],
	"transfer":         finance.LineDefs["transfers"],
	"balance_snapshot": finance.LineDefs["balances"],
	"investment_trade": finance.LineDefs["trades"],
	"meal_entry":       diet.MealEntryDef,
}

// refDefs 依 refdef tag 取得每個物件適用的定義；parent 是欄位所在的結構，回傳 nil 表示不解析（交給後續驗證）。
var refDefs = map[string]func(obj map[string]any, parent reflect.Value) *inputdef.Def{
	"finance":  func(map[string]any, reflect.Value) *inputdef.Def { return financeDef },
	"meal":     func(map[string]any, reflect.Value) *inputdef.Def { return diet.MealEntryDef },
	"new_food": func(map[string]any, reflect.Value) *inputdef.Def { return diet.NewFoodDef },
	"ops": func(obj map[string]any, _ reflect.Value) *inputdef.Def {
		op, _ := obj["op"].(string)
		return settingsdraft.OpDefs[op]
	},
	"amendment_set": func(_ map[string]any, parent reflect.Value) *inputdef.Def {
		return amendSetDefs[parent.FieldByName("Target").String()]
	},
}

// idRef 是參數中的一個代號：欄位路徑、代號、要求的種類與寫回 UUID 的方式。
type idRef struct {
	path string
	code string
	kind refs.Kind
	set  func(string)
}

// ResolveArgs 把 args（指向工具參數結構的指標）中所有記錄 ID 欄位的代號換回 UUID 字串，Toolbox 方法因此照舊收 UUID。
// 代號不合法時回 invalid，Field 為欄位路徑（例如 finance.expenses[1].category_id）。
func (tb *Toolbox) ResolveArgs(ctx context.Context, args any) error {
	var ids []idRef
	collectRefs(reflect.ValueOf(args), "", &ids)
	if len(ids) == 0 {
		return nil
	}
	if tb.Refs == nil {
		return errors.New("tools: 未設定代號登錄")
	}
	return db.WithUserTx(ctx, tb.Pool, tb.UserID, func(tx pgx.Tx) error {
		for _, r := range ids {
			id, err := tb.Refs.Resolve(ctx, tx, r.code, r.kind)
			if err != nil {
				return atField(err, r.path)
			}
			r.set(id.String())
		}
		return nil
	})
}

// encodeOutput 把工具結果中的 UUID 換成代號。在自己的短交易中進行：
// Encode 會鎖住對話列，不與工具本身的交易交錯持有鎖。
func (tb *Toolbox) encodeOutput(ctx context.Context, v any) (any, error) {
	var out any
	err := db.WithUserTx(ctx, tb.Pool, tb.UserID, func(tx pgx.Tx) (err error) {
		out, err = tb.Refs.Encode(ctx, tx, v)
		return err
	})
	return out, err
}

// atField 為 Resolve 的錯誤填上欄位路徑。
func atField(err error, path string) error {
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Field == "" {
		return &apperr.Error{Code: ae.Code, Message: ae.Message, Field: path, Cause: ae.Cause}
	}
	return err
}

func joinPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

// collectRefs 走訪 v，收集 ref／refdef tag 標示的代號。v 須可定址（由指標進入），才能寫回。
func collectRefs(v reflect.Value, path string, out *[]idRef) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			sf := t.Field(i)
			if !sf.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(sf.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = sf.Name
			}
			fv, p := v.Field(i), joinPath(path, name)
			if kind, ok := sf.Tag.Lookup("ref"); ok {
				collectStrings(fv, p, refs.Kind(kind), out)
			} else if def, ok := sf.Tag.Lookup("refdef"); ok {
				collectDef(def, fv, v, p, out)
			} else {
				collectRefs(fv, p, out)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			collectRefs(v.Index(i), fmt.Sprintf("%s[%d]", path, i), out)
		}
	}
}

// collectStrings 收集 string 或 []string 欄位的代號；空字串與 ref: 代稱略過。
func collectStrings(v reflect.Value, path string, kind refs.Kind, out *[]idRef) {
	add := func(s reflect.Value, p string) {
		if code := s.String(); code != "" && !strings.HasPrefix(code, localRefPrefix) {
			*out = append(*out, idRef{path: p, code: code, kind: kind, set: s.SetString})
		}
	}
	switch {
	case v.Kind() == reflect.String:
		add(v, path)
	case v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.String:
		for i := range v.Len() {
			add(v.Index(i), fmt.Sprintf("%s[%d]", path, i))
		}
	default:
		panic(fmt.Sprintf("tools: ref tag 只能用在 string 或 []string 欄位（%s 為 %s）", path, v.Type()))
	}
}

// collectDef 依 refdef 對應的定義收集 map[string]any 或 []map[string]any 欄位中的代號。
func collectDef(name string, v reflect.Value, parent reflect.Value, path string, out *[]idRef) {
	pick, ok := refDefs[name]
	if !ok {
		panic("tools: 未知的 refdef " + name)
	}
	one := func(obj map[string]any, p string) {
		if obj == nil {
			return
		}
		if d := pick(obj, parent); d != nil {
			collectMap(d, obj, p, out)
		}
	}
	switch x := v.Interface().(type) {
	case map[string]any:
		one(x, path)
	case []map[string]any:
		for i, obj := range x {
			one(obj, fmt.Sprintf("%s[%d]", path, i))
		}
	default:
		panic(fmt.Sprintf("tools: refdef tag 只能用在 map[string]any 或 []map[string]any 欄位（%s 為 %s）", path, v.Type()))
	}
}

// collectMap 沿定義的每條 ID 路徑走訪 obj，收集字串值；路徑上缺少或型別不符的部分略過，交給後續驗證。
func collectMap(d *inputdef.Def, obj map[string]any, path string, out *[]idRef) {
	for _, p := range d.IDPaths() {
		collectPath(obj, p, path, refs.Kind(d.RefAt(p)), out)
	}
}

func collectPath(node any, p inputdef.Path, path string, kind refs.Kind, out *[]idRef) {
	if len(p) == 0 {
		return
	}
	add := func(s string, at string, set func(string)) {
		if s != "" && !strings.HasPrefix(s, localRefPrefix) {
			*out = append(*out, idRef{path: at, code: s, kind: kind, set: set})
		}
	}
	if p[0] == inputdef.ArrayElem {
		arr, ok := node.([]any)
		if !ok {
			return
		}
		for i, e := range arr {
			at := fmt.Sprintf("%s[%d]", path, i)
			if len(p) > 1 {
				collectPath(e, p[1:], at, kind, out)
			} else if s, ok := e.(string); ok {
				add(s, at, func(v string) { arr[i] = v })
			}
		}
		return
	}
	m, ok := node.(map[string]any)
	if !ok {
		return
	}
	at := joinPath(path, p[0])
	if len(p) > 1 {
		collectPath(m[p[0]], p[1:], at, kind, out)
	} else if s, ok := m[p[0]].(string); ok {
		add(s, at, func(v string) { m[p[0]] = v })
	}
}
