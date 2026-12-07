// Package jsonx 是所有 JSON 輸入共用的解碼層：行為與 encoding/json v1 相容，
// 另外拒絕未知欄位，並讓每個錯誤都指出欄位路徑。
package jsonx

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
)

var opts = jsonv2.JoinOptions(json.DefaultOptionsV1(), json.ReportErrorsWithLegacySemantics(false), jsonv2.RejectUnknownMembers(true))

// Decode 從 r 讀出單一 JSON 值並解到 v。
// 語法錯誤、多餘內容與本文過大的 Field 為 prefix（prefix 為空時為 "body"）；
// 語意錯誤的 Field 為 prefix 加上本文內路徑。
func Decode(r io.Reader, v any, prefix string) error {
	b, err := Read(r, prefix)
	if err != nil {
		return err
	}
	return DecodeBytes(b, v, prefix)
}

// Read 讀出 r 的全部內容；r 是 http.MaxBytesReader 且超過上限時回「請求內容超過 N MiB」，
// Field 與語法錯誤相同。
func Read(r io.Reader, prefix string) ([]byte, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		if mbe, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, invalid(wholeField(prefix), fmt.Sprintf("請求內容超過 %d MiB", mbe.Limit>>20), err)
		}
		return nil, invalid(wholeField(prefix), "JSON 格式錯誤", err)
	}
	return b, nil
}

// DecodeBytes 與 Decode 相同，來源為位元組切片。
func DecodeBytes(b []byte, v any, prefix string) error {
	if len(bytes.TrimSpace(b)) == 0 {
		return invalid(wholeField(prefix), syntaxMessage(int64(len(b))), io.ErrUnexpectedEOF)
	}
	// 先驗證語法與尾端內容，讓語法錯誤優先於未知欄位等語意錯誤回報。
	dec := jsontext.NewDecoder(bytes.NewReader(b), opts)
	if _, err := dec.ReadValue(); err != nil {
		return convert(err, prefix, nil)
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		return invalid(wholeField(prefix), "多餘的內容", err)
	}
	return convert(jsonv2.Unmarshal(b, v, opts), prefix, reflect.TypeOf(v))
}

func syntaxMessage(offset int64) string {
	return fmt.Sprintf("JSON 格式錯誤（第 %d 個位元組附近）", offset)
}

func wholeField(prefix string) string {
	if prefix == "" {
		return "body"
	}
	return prefix
}

func invalid(field, msg string, cause error) *apperr.Error {
	return &apperr.Error{Code: "invalid", Message: msg, Field: field, Cause: cause}
}

// FieldPath 把 JSON Pointer 轉成欄位路徑：/ops/0/food/save 加前綴 payload 為 payload.ops[0].food.save。
// t 是解碼目標的型別，沿路走訪以分辨陣列索引與物件鍵：只有 slice、array 寫成 [i]，
// map 鍵與結構欄位一律以 . 連接。走到無法得知型別的位置（t 為 nil、interface、自訂解碼）
// 之後，純數字的 token 視為陣列索引。
func FieldPath(prefix string, t reflect.Type, ptr jsontext.Pointer) string {
	var sb strings.Builder
	sb.WriteString(prefix)
	for tok := range ptr.Tokens() {
		t = deref(t)
		index := false
		switch {
		case t == nil:
			index = isIndex(tok)
		case t.Kind() == reflect.Slice || t.Kind() == reflect.Array:
			index, t = true, t.Elem()
		case t.Kind() == reflect.Map:
			t = t.Elem()
		case t.Kind() == reflect.Struct:
			t = fieldType(t, tok)
		default:
			index, t = isIndex(tok), nil
		}
		if index {
			sb.WriteByte('[')
			sb.WriteString(tok)
			sb.WriteByte(']')
			continue
		}
		if sb.Len() > 0 {
			sb.WriteByte('.')
		}
		sb.WriteString(clip(tok, 60))
	}
	return sb.String()
}

var (
	unmarshalerV1   = reflect.TypeFor[json.Unmarshaler]()
	unmarshalerV2   = reflect.TypeFor[jsonv2.Unmarshaler]()
	unmarshalerFrom = reflect.TypeFor[jsonv2.UnmarshalerFrom]()
)

// deref 去掉指標；自訂解碼的型別無法得知內部結構，回 nil。
func deref(t reflect.Type) reflect.Type {
	for t != nil {
		if pt := reflect.PointerTo(t); pt.Implements(unmarshalerV1) || pt.Implements(unmarshalerV2) || pt.Implements(unmarshalerFrom) {
			return nil
		}
		if t.Kind() != reflect.Pointer {
			return t
		}
		t = t.Elem()
	}
	return nil
}

// fieldType 依 JSON 名稱找結構欄位的型別，規則與 encoding/json 相同：
// 同名欄位取最淺的；同深度有 tag 的優先；仍有多個則視為衝突（找不到）。
// 完全相符優先、其次不分大小寫；找不到回 nil。
func fieldType(t reflect.Type, name string) reflect.Type {
	type cand struct {
		key    string
		typ    reflect.Type
		depth  int
		tagged bool
	}
	var cands []cand
	level, seen := []reflect.Type{t}, map[reflect.Type]bool{t: true}
	for depth := 0; len(level) > 0; depth++ {
		var next []reflect.Type
		for _, st := range level {
			for f := range st.Fields() {
				tagFull := f.Tag.Get("json")
				if tagFull == "-" {
					continue
				}
				tag, _, _ := strings.Cut(tagFull, ",")
				if f.Anonymous && tag == "" {
					if et := deref(f.Type); et != nil && et.Kind() == reflect.Struct {
						if !seen[et] {
							seen[et] = true
							next = append(next, et)
						}
						continue
					}
				}
				if !f.IsExported() {
					continue
				}
				key := f.Name
				if tag != "" {
					key = tag
				}
				cands = append(cands, cand{key, f.Type, depth, tag != ""})
			}
		}
		level = next
	}
	// 每個名稱只留下勝出的欄位
	winners := map[string]*cand{}
	conflict := map[string]bool{}
	for i := range cands {
		c := &cands[i]
		w, ok := winners[c.key]
		switch {
		case !ok || c.depth < w.depth:
			winners[c.key], conflict[c.key] = c, false
		case c.depth == w.depth && c.tagged && !w.tagged:
			winners[c.key], conflict[c.key] = c, false
		case c.depth == w.depth && c.tagged == w.tagged:
			conflict[c.key] = true
		}
	}
	var fold reflect.Type
	for i := range cands {
		c := &cands[i]
		if winners[c.key] != c || conflict[c.key] {
			continue
		}
		if c.key == name {
			return c.typ
		}
		if fold == nil && strings.EqualFold(c.key, name) {
			fold = c.typ
		}
	}
	return fold
}

func isIndex(tok string) bool {
	for _, c := range tok {
		if c < '0' || c > '9' {
			return false
		}
	}
	return tok != ""
}

func convert(err error, prefix string, t reflect.Type) error {
	if err == nil {
		return nil
	}
	if serr, ok := errors.AsType[*jsonv2.SemanticError](err); ok {
		field := FieldPath(prefix, t, serr.JSONPointer)
		if errors.Is(serr.Err, jsonv2.ErrUnknownName) {
			return apperr.Invalid(field, "不支援的欄位 "+clip(serr.JSONPointer.LastToken(), 40))
		}
		if ae, ok := errors.AsType[*apperr.Error](serr.Err); ok {
			// 自訂 UnmarshalJSON 回的 Field 視為相對於該值的子路徑，接在本文內路徑之後。
			if ae.Field != "" {
				if field == "" {
					field = ae.Field
				} else {
					field += "." + ae.Field
				}
			}
			return &apperr.Error{Code: "invalid", Message: ae.Message, Field: field, Cause: err}
		}
		return &apperr.Error{Code: "invalid", Message: semanticMessage(serr), Field: field, Cause: err}
	}
	whole := wholeField(prefix)
	if syn, ok := errors.AsType[*jsontext.SyntacticError](err); ok {
		return &apperr.Error{Code: "invalid", Message: syntaxMessage(syn.ByteOffset), Field: whole, Cause: err}
	}
	if ae, ok := errors.AsType[*apperr.Error](err); ok {
		return &apperr.Error{Code: "invalid", Message: ae.Message, Field: whole, Cause: err}
	}
	return &apperr.Error{Code: "invalid", Message: "JSON 格式錯誤", Field: whole, Cause: err}
}

var (
	timeType    = reflect.TypeFor[time.Time]()
	uuidType    = reflect.TypeFor[uuid.UUID]()
	decimalType = reflect.TypeFor[decimal.Decimal]()
)

func semanticMessage(serr *jsonv2.SemanticError) string {
	t := serr.GoType
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t {
	case timeType:
		return "時間格式應為 RFC 3339"
	case uuidType:
		return "格式不符，應為 UUID"
	case decimalType:
		return "格式不符，應為數字"
	}
	if t != nil {
		switch t.Kind() {
		case reflect.String:
			return "型別不符，應為字串"
		case reflect.Bool:
			return "型別不符，應為布林"
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64:
			return "型別不符，應為數字"
		case reflect.Struct, reflect.Map:
			return "型別不符，應為物件"
		case reflect.Slice, reflect.Array:
			return "型別不符，應為陣列"
		}
	}
	return "型別不符"
}

// clip 把名稱截成最多 n 個字，避免錯誤訊息與欄位路徑回傳過長的使用者輸入。
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
