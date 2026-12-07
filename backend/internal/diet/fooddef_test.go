package diet_test

import (
	"reflect"
	"testing"
	"time"

	"keel/internal/diet"
	"keel/internal/platform/apperr"
	"keel/internal/platform/inputdef"
)

func TestFoodDefMatchesStruct(t *testing.T) {
	inputdef.CheckMatches(t, diet.FoodDefAt(time.Now()), reflect.TypeOf(diet.FoodInput{}))
}

func TestFoodDefNormalizeFillsWebLookedUpAt(t *testing.T) {
	now := time.Date(2026, 12, 6, 3, 4, 5, 678, time.UTC)
	def := diet.FoodDefAt(now)
	for _, ai := range []bool{false, true} {
		m := map[string]any{"source": "web"}
		def.Apply(m, ai)
		if m["looked_up_at"] != "2026-12-06T03:04:05Z" {
			t.Fatalf("ai=%v 補寫入時間：%v", ai, m)
		}
		m = map[string]any{"source": "label"}
		def.Apply(m, ai)
		if _, has := m["looked_up_at"]; has {
			t.Fatalf("ai=%v 非 web 不補：%v", ai, m)
		}
	}
}

func TestFoodDefAINormalize(t *testing.T) {
	now := time.Date(2026, 12, 6, 3, 4, 5, 0, time.UTC)
	def := diet.FoodDefAt(now)
	cases := []struct {
		name string
		in   map[string]any
		want map[string]any
	}{
		{"去掉 save 與 ref", map[string]any{"source": "label", "save": true, "ref": "x"}, map[string]any{"source": "label"}},
		{"非 web 去掉空字串日期", map[string]any{"source": "label", "looked_up_at": ""}, map[string]any{"source": "label"}},
		{"非 web 去掉日期", map[string]any{"source": "estimate", "looked_up_at": "2026-12-06"}, map[string]any{"source": "estimate"}},
		{"web 日期轉台北 00:00", map[string]any{"source": "web", "looked_up_at": "2026-12-06"}, map[string]any{"source": "web", "looked_up_at": "2026-12-06T00:00:00+08:00"}},
		{"web 完整時間不動", map[string]any{"source": "web", "looked_up_at": "2026-12-01T10:00:00+08:00"}, map[string]any{"source": "web", "looked_up_at": "2026-12-01T10:00:00+08:00"}},
		{"web 空字串視為缺少", map[string]any{"source": "web", "looked_up_at": ""}, map[string]any{"source": "web", "looked_up_at": "2026-12-06T03:04:05Z"}},
		{"未知欄位保留", map[string]any{"source": "label", "serving_size": 1}, map[string]any{"source": "label", "serving_size": 1}},
	}
	for _, c := range cases {
		def.Apply(c.in, true)
		if !reflect.DeepEqual(c.in, c.want) {
			t.Errorf("%s：got %v want %v", c.name, c.in, c.want)
		}
	}
}

// HTTP 只套 Normalize：save 與日期不整理，由解碼指出欄位。
func TestHTTPFoodNotAINormalized(t *testing.T) {
	def := diet.FoodDefAt(time.Now())
	m := map[string]any{"kind": "food", "name": "a", "base_amount": "1", "source": "label", "save": true}
	def.Apply(m, false)
	if _, has := m["save"]; !has {
		t.Fatalf("HTTP 不應整理 save：%v", m)
	}
	_, err := diet.DecodeFoodInput([]byte(`{"kind":"food","name":"a","base_amount":"1","source":"label","save":true}`), "")
	ae, ok := err.(*apperr.Error)
	if !ok || ae.Field != "save" {
		t.Fatalf("got %#v", err)
	}
}
