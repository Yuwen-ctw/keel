package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"reflect"
	"regexp"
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
	"finance":       func(map[string]any, reflect.Value) *inputdef.Def { return financeDef },
	"meal":          func(map[string]any, reflect.Value) *inputdef.Def { return diet.MealEntryDef },
	"new_food":      func(map[string]any, reflect.Value) *inputdef.Def { return diet.NewFoodDef },
	"batch_changes": func(map[string]any, reflect.Value) *inputdef.Def { return finance.BatchChangesDef },
	"ops": func(obj map[string]any, _ reflect.Value) *inputdef.Def {
		op, _ := obj["op"].(string)
		return settingsdraft.OpDefs[op]
	},
	"amendment_set": func(_ map[string]any, parent reflect.Value) *inputdef.Def {
		return amendSetDefs[jsonField(parent, "target").String()]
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
// Encode 會鎖住對話列，不與工具本身的交易交錯持有鎖。結果沒有整字串的 UUID（值或物件鍵）時不開交易。
func (tb *Toolbox) encodeOutput(ctx context.Context, v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if !quotedUUID.Match(b) {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber() // 與 Encode 相同，數字保留原樣
		var tree any
		return tree, dec.Decode(&tree)
	}
	var out any
	err = db.WithUserTx(ctx, tb.Pool, tb.UserID, func(tx pgx.Tx) (err error) {
		out, err = tb.Refs.Encode(ctx, tx, json.RawMessage(b))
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
			name := jsonName(sf)
			if name == "-" {
				continue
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
		kind := d.RefAt(p)
		if kind == "" {
			panic(fmt.Sprintf("tools: 定義 %s 的 ID 路徑 %s 沒有代號種類", d.Name, p))
		}
		collectPath(obj, p, path, refs.Kind(kind), out)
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

// quotedUUID 比對 JSON 中整個字串（值或物件鍵）為 UUID 者；uuidText 比對文字中任何位置的 UUID。
var (
	quotedUUID = regexp.MustCompile(`(?i)"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"`)
	uuidText   = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
)

// maskedRecord 取代錯誤訊息中的 UUID。
const maskedRecord = "（記錄）"

// maskUUIDs 從結構上保證交給模型的錯誤訊息不含 UUID：命中時以 maskedRecord 取代並記錄日誌（不記內容）。
func (tb *Toolbox) maskUUIDs(name string, err error) error {
	var ae *apperr.Error
	if err == nil || !errors.As(err, &ae) || (!uuidText.MatchString(ae.Message) && !uuidText.MatchString(ae.Field)) {
		return err
	}
	log.Printf("agent tool conversation=%s tool=%s masked_uuid_in_error code=%s", tb.ConversationID, name, ae.Code)
	return &apperr.Error{Code: ae.Code, Message: uuidText.ReplaceAllString(ae.Message, maskedRecord),
		Field: uuidText.ReplaceAllString(ae.Field, maskedRecord), Cause: ae.Cause}
}

// jsonName 回傳欄位的 JSON 名稱；沒有 json tag 時為 Go 欄位名稱，"-" 表示不序列化。
func jsonName(sf reflect.StructField) string {
	name, _, _ := strings.Cut(sf.Tag.Get("json"), ",")
	if name == "" {
		return sf.Name
	}
	return name
}

// jsonField 依 JSON 名稱取結構欄位；取不到時 panic（refdef 的對應關係寫錯，應在 checkRefTags 擋下）。
func jsonField(v reflect.Value, name string) reflect.Value {
	t := v.Type()
	for i := range t.NumField() {
		if sf := t.Field(i); sf.IsExported() && jsonName(sf) == name {
			return v.Field(i)
		}
	}
	panic(fmt.Sprintf("tools: %s 沒有 JSON 欄位 %s", t, name))
}

// refKinds 是 ref tag 可用的種類：記錄代號與 "*"（任何種類）；清單 L 不經 Resolve，r 不是欄位種類。
var refKinds = map[refs.Kind]bool{
	refs.Category: true, refs.Account: true, refs.Instrument: true, refs.Event: true, refs.Line: true,
	refs.Meal: true, refs.Food: true, refs.Attachment: true, refs.AnyKind: true,
}

// refdefParents 是需要讀取同一結構其他欄位的 refdef 與該欄位的 JSON 名稱（須為 string）。
var refdefParents = map[string]string{"amendment_set": "target"}

var (
	stringsType = reflect.TypeFor[[]string]()
	mapType     = reflect.TypeFor[map[string]any]()
	mapsType    = reflect.TypeFor[[]map[string]any]()
)

// checkRefTags 在建置工具時檢查參數型別 t 的 ref／refdef tag：ref 只用在 string／[]string 且種類已知，
// refdef 只用在 map[string]any／[]map[string]any 且名稱已知；寫錯時 panic，不留到模型呼叫時才發現。
func checkRefTags(t reflect.Type) { checkTypeTags(t, map[reflect.Type]bool{}) }

func checkTypeTags(t reflect.Type, seen map[reflect.Type]bool) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || seen[t] {
		return
	}
	seen[t] = true
	for i := range t.NumField() {
		sf := t.Field(i)
		if !sf.IsExported() || jsonName(sf) == "-" {
			continue
		}
		where := t.String() + "." + sf.Name
		kind, isRef := sf.Tag.Lookup("ref")
		def, isDef := sf.Tag.Lookup("refdef")
		switch {
		case isRef && isDef:
			panic("tools: " + where + " 不能同時有 ref 與 refdef tag")
		case isRef:
			if sf.Type.Kind() != reflect.String && sf.Type != stringsType {
				panic(fmt.Sprintf("tools: %s 的 ref tag 只能用在 string 或 []string（實際 %s）", where, sf.Type))
			}
			if !refKinds[refs.Kind(kind)] {
				panic(fmt.Sprintf("tools: %s 的 ref 種類 %q 不存在", where, kind))
			}
		case isDef:
			if sf.Type != mapType && sf.Type != mapsType {
				panic(fmt.Sprintf("tools: %s 的 refdef tag 只能用在 map[string]any 或 []map[string]any（實際 %s）", where, sf.Type))
			}
			if _, ok := refDefs[def]; !ok {
				panic(fmt.Sprintf("tools: %s 的 refdef %q 不存在", where, def))
			}
			if p, ok := refdefParents[def]; ok {
				func() {
					defer func() {
						if recover() != nil {
							panic(fmt.Sprintf("tools: %s 的 refdef %q 需要同一結構有 string 欄位 %s", where, def, p))
						}
					}()
					if jsonField(reflect.New(t).Elem(), p).Kind() != reflect.String {
						panic("not string")
					}
				}()
			}
		default:
			checkTypeTags(sf.Type, seen)
		}
	}
}
