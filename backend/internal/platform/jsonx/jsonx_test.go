package jsonx_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
	"keel/internal/platform/jsonx"
)

type foodT struct {
	Name string `json:"name"`
}

type opT struct {
	Food foodT `json:"food"`
}

type itemT struct{}

type target struct {
	Name  string          `json:"name"`
	Ops   []opT           `json:"ops"`
	Items []itemT         `json:"items"`
	At    *time.Time      `json:"at"`
	Price decimal.Decimal `json:"price"`
	Tags  []string        `json:"tags"`
	ID    uuid.UUID       `json:"id"`
	PID   *uuid.UUID      `json:"pid"`
}

func TestDecodeErrors(t *testing.T) {
	cases := []struct{ in, prefix, field, msg string }{
		{`{"ops":[{"food":{"save":false}}]}`, "", "ops[0].food.save", "不支援的欄位 save"},
		{`{"ops":[{"food":{"name":1}}]}`, "", "ops[0].food.name", "型別不符，應為字串"},
		{`{"at":"2026-12-06"}`, "", "at", "時間格式應為 RFC 3339"},
		{`{"a":`, "", "body", "JSON 格式錯誤（第 5 個位元組附近）"},
		{`{"name":"x"} xyz`, "", "body", "多餘的內容"},
		{`{"items":[{},{"foo":1}]}`, "payload.finance", "payload.finance.items[1].foo", "不支援的欄位 foo"},
		{`{"a":`, "payload", "payload", "JSON 格式錯誤（第 5 個位元組附近）"},
		{`{"name":"x"} xyz`, "payload", "payload", "多餘的內容"},
		{`{"name":[1]}`, "", "name", "型別不符，應為字串"},
		{`{"ops":{}}`, "", "ops", "型別不符，應為陣列"},
		{`{"ops":[1]}`, "", "ops[0]", "型別不符，應為物件"},
		{`{"id":"ref:abc"}`, "", "id", "格式不符，應為 UUID"},
		{`{"pid":"bad"}`, "", "pid", "格式不符，應為 UUID"},
		{`{"price":"abc"}`, "", "price", "格式不符，應為數字"},
		{`{"price":true}`, "", "price", "格式不符，應為數字"},
	}
	for _, c := range cases {
		for _, viaReader := range []bool{false, true} {
			var v target
			var err error
			if viaReader {
				err = jsonx.Decode(strings.NewReader(c.in), &v, c.prefix)
			} else {
				err = jsonx.DecodeBytes([]byte(c.in), &v, c.prefix)
			}
			var ae *apperr.Error
			if !errors.As(err, &ae) {
				t.Fatalf("%s: 非 apperr.Error: %v", c.in, err)
			}
			if ae.Code != "invalid" || ae.Field != c.field || ae.Message != c.msg {
				t.Errorf("%s (reader=%v): 得到 %+v，期望 field=%q msg=%q", c.in, viaReader, *ae, c.field, c.msg)
			}
		}
	}
}

type custom struct{}

func (*custom) UnmarshalJSON([]byte) error { return apperr.Invalid("", "自訂訊息") }

type plain struct{}

func (*plain) UnmarshalJSON([]byte) error { return errors.New("boom") }

func TestDecodeCustomUnmarshalError(t *testing.T) {
	var v struct {
		C []custom `json:"c"`
	}
	err := jsonx.DecodeBytes([]byte(`{"c":[{},{}]}`), &v, "p")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Field != "p.c[0]" || ae.Message != "自訂訊息" || ae.Code != "invalid" {
		t.Fatalf("got %#v", err)
	}
	var w struct {
		P plain `json:"p"`
	}
	err = jsonx.DecodeBytes([]byte(`{"p":1}`), &w, "")
	if !errors.As(err, &ae) || ae.Field != "p" || ae.Code != "invalid" || ae.Message == "" {
		t.Fatalf("got %#v", err)
	}
}

func TestFieldPath(t *testing.T) {
	cases := []struct{ prefix, ptr, want string }{
		{"payload", "/ops/0/food/save", "payload.ops[0].food.save"},
		{"", "/ops/0/food/save", "ops[0].food.save"},
		{"", "", ""},
		{"payload", "", "payload"},
		{"", "/0/a", "[0].a"},
	}
	for _, c := range cases {
		if got := jsonx.FieldPath(c.prefix, jsontextPointer(c.ptr)); got != c.want {
			t.Errorf("FieldPath(%q,%q)=%q want %q", c.prefix, c.ptr, got, c.want)
		}
	}
}

func TestDecodeAcceptsV1Semantics(t *testing.T) {
	in := `{"Name":"x","tags":null,"price":12.5,"items":null}`
	var got, want target
	if err := jsonx.DecodeBytes([]byte(in), &got, ""); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(in), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) || got.Name != "x" || !got.Price.Equal(decimal.RequireFromString("12.5")) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestDecodeClipsLongUnknownName(t *testing.T) {
	var v struct{}
	name := strings.Repeat("長", 500)
	err := jsonx.DecodeBytes([]byte(`{"`+name+`":1}`), &v, "p")
	var ae *apperr.Error
	if !errors.As(err, &ae) || len([]rune(ae.Message)) > 60 || len([]rune(ae.Field)) > 70 {
		t.Fatalf("got %#v", err)
	}
}
