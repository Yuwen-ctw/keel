package tools

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/agent/refs"
	"keel/internal/platform/apperr"
)

func mustPanic(t *testing.T, want string, fn func()) {
	t.Helper()
	defer func() {
		t.Helper()
		r := recover()
		if r == nil {
			t.Fatalf("應 panic（%s）", want)
		}
		if msg, _ := r.(string); !strings.Contains(msg, want) {
			t.Fatalf("panic %v，應含 %q", r, want)
		}
	}()
	fn()
}

type badRefInt struct {
	N int `json:"n" ref:"c"`
}
type badRefKind struct {
	ID string `json:"id" ref:"z"`
}
type badRefList struct {
	ID string `json:"id" ref:"L"`
}
type badRefdefName struct {
	M map[string]any `json:"m" refdef:"nope"`
}
type badRefdefType struct {
	M []any `json:"m" refdef:"finance"`
}
type badSetNoTarget struct {
	Set map[string]any `json:"set" refdef:"amendment_set"`
}
type badNested struct {
	Items []badRefKind `json:"items"`
}
type goodArgs struct {
	ID    string           `json:"id" ref:"e"`
	IDs   []string         `json:"ids" ref:"*"`
	Fin   map[string]any   `json:"finance" refdef:"finance"`
	Ops   []map[string]any `json:"ops" refdef:"ops"`
	Items []AmendmentArg   `json:"items"`
}

// tag 寫錯在建置工具（add）時就 panic，不留到模型呼叫時。
func TestCheckRefTags(t *testing.T) {
	checkRefTags(reflect.TypeFor[goodArgs]())
	mustPanic(t, "只能用在 string", func() { checkRefTags(reflect.TypeFor[badRefInt]()) })
	mustPanic(t, `ref 種類 "z" 不存在`, func() { checkRefTags(reflect.TypeFor[badRefKind]()) })
	mustPanic(t, `ref 種類 "L" 不存在`, func() { checkRefTags(reflect.TypeFor[badRefList]()) })
	mustPanic(t, `refdef "nope" 不存在`, func() { checkRefTags(reflect.TypeFor[badRefdefName]()) })
	mustPanic(t, "refdef tag 只能用在 map", func() { checkRefTags(reflect.TypeFor[badRefdefType]()) })
	mustPanic(t, "需要同一結構有 string 欄位 target", func() { checkRefTags(reflect.TypeFor[badSetNoTarget]()) })
	mustPanic(t, `ref 種類 "z" 不存在`, func() { checkRefTags(reflect.TypeFor[badNested]()) })

	b := &builder{tb: &Toolbox{}}
	mustPanic(t, `ref 種類 "z" 不存在`, func() {
		add(b, "bad", "bad", func(context.Context, badRefKind) (NoArgs, error) { return NoArgs{}, nil })
	})
}

// 錯誤訊息與欄位中的 UUID 一律遮蔽；沒有 UUID 的錯誤原樣回傳。
func TestMaskUUIDs(t *testing.T) {
	tb := &Toolbox{}
	id := uuid.NewString()
	plain := apperr.Invalid("finance.expenses[0].amount", "金額必須大於 0")
	if got := tb.maskUUIDs("create_draft", plain); got != plain {
		t.Fatalf("無 UUID 應原樣：%v", got)
	}
	if tb.maskUUIDs("create_draft", nil) != nil {
		t.Fatal("nil 應為 nil")
	}
	got := tb.maskUUIDs("create_draft", &apperr.Error{Code: "invalid", Message: "欄位 x：找不到 " + strings.ToUpper(id), Field: "x"})
	ae := got.(*apperr.Error)
	if strings.Contains(strings.ToLower(ae.Message), id) || ae.Message != "欄位 x：找不到 （記錄）" || ae.Code != "invalid" {
		t.Fatalf("masked %#v", ae)
	}
	got = tb.maskUUIDs("create_draft", &apperr.Error{Code: "invalid", Message: "m", Field: "ops." + id})
	if ae := got.(*apperr.Error); ae.Field != "ops.（記錄）" {
		t.Fatalf("field %#v", ae)
	}
}

// 結果沒有 UUID 時不開交易（Toolbox 沒有連線池也能完成），數字保留原樣。
func TestEncodeOutputSkipsTxWithoutUUID(t *testing.T) {
	tb := &Toolbox{Refs: refs.New(uuid.New(), uuid.New())}
	out, err := tb.encodeOutput(context.Background(), map[string]any{"a": "x " + uuid.NewString(), "n": json.Number("1.50")})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	m := out.(map[string]any)
	if m["n"] != json.Number("1.50") || !strings.HasPrefix(m["a"].(string), "x ") {
		t.Fatalf("out %#v", out)
	}
}
