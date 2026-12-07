package diet_test

import (
	"testing"

	"keel/internal/diet"
	"keel/internal/platform/apperr"
)

func TestDecodeFoodInput(t *testing.T) {
	in, err := diet.DecodeFoodInput([]byte(`{"kind":"packaged","name":"a","base_amount":"1","nutrients":null}`), "")
	if err != nil || in.Kind != "packaged" || !in.Nutrients.Energy.IsZero() {
		t.Fatalf("null nutrients: %+v %v", in, err)
	}
	cases := []struct{ body, prefix, field string }{
		{`{"nutrients":{"energy":"-1"}}`, "", "nutrients.energy"},
		{`{"nutrients":{"energy":"-1"}}`, "new_foods[0].food", "new_foods[0].food.nutrients.energy"},
		{`{"bogus":1}`, "", "bogus"},
		{`{"kind":"packaged"} {}`, "", "body"},
		{`{"base_amount":"abc"}`, "f", "f.base_amount"},
	}
	for _, c := range cases {
		_, err := diet.DecodeFoodInput([]byte(c.body), c.prefix)
		ae, ok := err.(*apperr.Error)
		if !ok || ae.Field != c.field {
			t.Errorf("%s (%q): got %v, want field %q", c.body, c.prefix, err, c.field)
		}
	}
}

func TestDecodeFoodInputUnknownField(t *testing.T) {
	_, err := diet.DecodeFoodInput([]byte(`{"kind":"food","serving_size":1}`), "food")
	ae, ok := err.(*apperr.Error)
	if !ok || ae.Field != "food.serving_size" || ae.Message != "不支援的欄位 serving_size" {
		t.Fatalf("got %#v", err)
	}
}
