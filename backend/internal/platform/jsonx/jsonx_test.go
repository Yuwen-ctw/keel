package jsonx_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
		{``, "", "body", "JSON 格式錯誤（第 0 個位元組附近）"},
		{" \n ", "", "body", "JSON 格式錯誤（第 3 個位元組附近）"},
		{``, "payload", "payload", "JSON 格式錯誤（第 0 個位元組附近）"},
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
			ae, ok := errors.AsType[*apperr.Error](err)
			if !ok {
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
	ae, ok := errors.AsType[*apperr.Error](err)
	if !ok || ae.Field != "p.c[0]" || ae.Message != "自訂訊息" || ae.Code != "invalid" {
		t.Fatalf("got %#v", err)
	}
	var w struct {
		P plain `json:"p"`
	}
	err = jsonx.DecodeBytes([]byte(`{"p":1}`), &w, "")
	if ae, ok = errors.AsType[*apperr.Error](err); !ok || ae.Field != "p" || ae.Code != "invalid" || ae.Message == "" {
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
		if got := jsonx.FieldPath(c.prefix, nil, jsontextPointer(c.ptr)); got != c.want {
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
	if ae, ok := errors.AsType[*apperr.Error](err); !ok || len([]rune(ae.Message)) > 60 || len([]rune(ae.Field)) > 70 {
		t.Fatalf("got %#v", err)
	}
}

type mapHolder struct {
	M    map[string]foodT `json:"m"`
	Rows [][]foodT        `json:"rows"`
	Ptr  *[]foodT         `json:"ptr"`
}

func TestDecodeMapKeyPath(t *testing.T) {
	cases := []struct {
		in    string
		v     any
		field string
	}{
		{`{"m":{"0":{"name":1}}}`, &mapHolder{}, "m.0.name"},
		{`{"M":{"12":{"x":1}}}`, &mapHolder{}, "M.12.x"},
		{`{"rows":[[],[{"name":1}]]}`, &mapHolder{}, "rows[1][0].name"},
		{`{"ptr":[{"name":1}]}`, &mapHolder{}, "ptr[0].name"},
		{`{"0":{"name":1}}`, &map[string]foodT{}, "0.name"},
		{`{"0":[{"name":1}]}`, &map[string][]foodT{}, "0[0].name"},
	}
	for _, c := range cases {
		err := jsonx.DecodeBytes([]byte(c.in), c.v, "")
		if ae, ok := errors.AsType[*apperr.Error](err); !ok || ae.Field != c.field {
			t.Errorf("%s: got %#v, want field %q", c.in, err, c.field)
		}
	}
}

type shallowBase struct {
	Name foodT `json:"name"`
}

type shallowOuter struct {
	shallowBase
	Name []foodT `json:"name"`
}

type taggedA struct {
	Val foodT `json:"val"`
}

type shallowerWinsEmbedded struct {
	taggedA
	Other []foodT `json:"val"`
}

// 同深度的兩個內嵌結構：一個有 tag、一個靠欄位名稱，鍵都是 Val。
type EmbTagged struct {
	X []foodT `json:"Val"`
}

type embUntagged struct {
	Val foodT
}

type sameDepthOneTagged struct {
	embUntagged
	EmbTagged
}

// 同深度兩個都有 tag 或都沒有 tag，互相衝突。
type EmbTaggedB struct {
	Y foodT `json:"Val"`
}

type embUntaggedB struct {
	Val []foodT
}

// sameDepthBothTagged 在執行期組出（兩個內嵌欄位各帶 json:"Val"），
// 避免 go vet 的 structtag 靜態檢查報重複 tag。
func sameDepthBothTagged() any {
	return reflect.New(reflect.StructOf([]reflect.StructField{
		{Name: "EmbTagged", Type: reflect.TypeFor[EmbTagged](), Anonymous: true},
		{Name: "EmbTaggedB", Type: reflect.TypeFor[EmbTaggedB](), Anonymous: true},
	})).Interface()
}

type sameDepthBothUntagged struct {
	embUntagged
	embUntaggedB
}

func TestDecodeEmbeddedFieldPriority(t *testing.T) {
	cases := []struct {
		in    string
		v     any
		field string
	}{
		// 外層欄位比內嵌結構的同名欄位淺，錯誤路徑依外層欄位（slice）
		{`{"name":[{"name":1}]}`, &shallowOuter{}, "name[0].name"},
		// 外層欄位（深度 0）勝過內嵌欄位
		{`{"val":[{"name":1}]}`, &shallowerWinsEmbedded{}, "val[0].name"},
		// 同深度的內嵌結構，有 tag 的優先（slice），錯誤路徑往元素內走
		{`{"Val":[{"name":1}]}`, &sameDepthOneTagged{}, "Val[0].name"},
		// 同深度都有 tag 或都沒有 tag 即衝突，欄位視為找不到，路徑停在該欄位
		{`{"Val":[{"name":1}]}`, sameDepthBothTagged(), "Val"},
		{`{"Val":[{"name":1}]}`, &sameDepthBothUntagged{}, "Val"},
	}
	for _, c := range cases {
		err := jsonx.DecodeBytes([]byte(c.in), c.v, "")
		if ae, ok := errors.AsType[*apperr.Error](err); !ok || ae.Field != c.field {
			t.Errorf("%s: got %#v, want field %q", c.in, err, c.field)
		}
	}
}

func TestDecodeBodyTooLarge(t *testing.T) {
	body := `{"name":"` + strings.Repeat("x", 1<<20) + `"}`
	for _, c := range []struct{ prefix, field string }{{"", "body"}, {"payload", "payload"}} {
		var v target
		r := http.MaxBytesReader(nil, io.NopCloser(strings.NewReader(body)), 1<<20)
		err := jsonx.Decode(r, &v, c.prefix)
		if ae, ok := errors.AsType[*apperr.Error](err); !ok || ae.Code != "invalid" || ae.Field != c.field || ae.Message != "請求內容超過 1 MiB" {
			t.Errorf("prefix %q: got %#v", c.prefix, err)
		}
	}
}
