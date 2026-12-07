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
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
)

var opts = jsonv2.JoinOptions(json.DefaultOptionsV1(), json.ReportErrorsWithLegacySemantics(false), jsonv2.RejectUnknownMembers(true))

// Decode 從 r 讀出單一 JSON 值並解到 v。
// 語法錯誤與多餘內容的 Field 為 prefix（prefix 為空時為 "body"）；
// 語意錯誤的 Field 為 prefix 加上本文內路徑。
func Decode(r io.Reader, v any, prefix string) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return convert(err, prefix)
	}
	return DecodeBytes(b, v, prefix)
}

// DecodeBytes 與 Decode 相同，來源為位元組切片。
func DecodeBytes(b []byte, v any, prefix string) error {
	// 先驗證語法與尾端內容，讓語法錯誤優先於未知欄位等語意錯誤回報。
	dec := jsontext.NewDecoder(bytes.NewReader(b), opts)
	if _, err := dec.ReadValue(); err != nil {
		return convert(err, prefix)
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		return invalid(wholeField(prefix), "多餘的內容", err)
	}
	return convert(jsonv2.Unmarshal(b, v, opts), prefix)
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
func FieldPath(prefix string, ptr jsontext.Pointer) string {
	var sb strings.Builder
	sb.WriteString(prefix)
	for tok := range ptr.Tokens() {
		if _, err := strconv.Atoi(tok); err == nil && isIndex(tok) {
			sb.WriteString("[" + tok + "]")
			continue
		}
		if sb.Len() > 0 {
			sb.WriteByte('.')
		}
		sb.WriteString(clip(tok, 60))
	}
	return sb.String()
}

func isIndex(tok string) bool {
	for _, c := range tok {
		if c < '0' || c > '9' {
			return false
		}
	}
	return tok != ""
}

func convert(err error, prefix string) error {
	if err == nil {
		return nil
	}
	var ae *apperr.Error
	var serr *jsonv2.SemanticError
	if errors.As(err, &serr) {
		field := FieldPath(prefix, serr.JSONPointer)
		if errors.Is(serr.Err, jsonv2.ErrUnknownName) {
			return apperr.Invalid(field, "不支援的欄位 "+clip(serr.JSONPointer.LastToken(), 40))
		}
		if errors.As(serr.Err, &ae) {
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
	var syn *jsontext.SyntacticError
	if errors.As(err, &syn) {
		return &apperr.Error{Code: "invalid", Message: fmt.Sprintf("JSON 格式錯誤（第 %d 個位元組附近）", syn.ByteOffset), Field: whole, Cause: err}
	}
	if errors.As(err, &ae) {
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
