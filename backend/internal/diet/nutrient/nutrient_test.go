package nutrient_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"keel/internal/diet/nutrient"
	"keel/internal/platform/apperr"
)

func TestNutrients_DecodeMissingKeysAreZero(t *testing.T) {
	var n nutrient.Nutrients
	if err := json.Unmarshal([]byte(`{"energy":"420"}`), &n); err != nil {
		t.Fatal(err)
	}
	if !n.Energy.Equal(decimal.NewFromInt(420)) || !n.Protein.IsZero() {
		t.Fatalf("got %+v", n)
	}
}

func TestNutrients_DecodeRejectsNegative(t *testing.T) {
	var n nutrient.Nutrients
	err := json.Unmarshal([]byte(`{"sodium":"-1"}`), &n)
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid" || ae.Field != "nutrients.sodium" {
		t.Fatalf("got %v", err)
	}
}

func TestNutrients_DecodeRejectsBadValue(t *testing.T) {
	for _, in := range []string{`{"fat":"abc"}`, `{"fat":12}`, `{"unknown":"1"}`} {
		var n nutrient.Nutrients
		if err := json.Unmarshal([]byte(in), &n); err == nil {
			t.Fatalf("%s should fail", in)
		}
	}
}

func TestNutrients_ParsePrefix(t *testing.T) {
	_, err := nutrient.Parse([]byte(`{"fiber":"-2"}`), "entries[0].nutrients")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Field != "entries[0].nutrients.fiber" {
		t.Fatalf("got %v", err)
	}
}

func TestNutrients_MarshalAllKeys(t *testing.T) {
	b, err := json.Marshal(nutrient.Nutrients{Energy: decimal.RequireFromString("1.5")})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if len(m) != 9 || m["energy"] != "1.5" || m["sodium"] != "0" {
		t.Fatalf("got %s", b)
	}
}

// ScaleRatio：先乘後除，四捨五入到小數 4 位（剛好一半時遠離零），與前端 scaleDecimal 相同。
func TestNutrients_ScaleRatioRoundsTo4(t *testing.T) {
	d := decimal.RequireFromString
	cases := []struct{ v, num, den, want string }{
		{"650", "1", "3", "216.6667"},
		{"10", "1", "3", "3.3333"},
		{"0.00005", "1", "1", "0.0001"},
		{"650", "1.5", "1", "975"},
		{"30", "1.5", "1", "45"},
	}
	for _, c := range cases {
		got := nutrient.Nutrients{Energy: d(c.v)}.ScaleRatio(d(c.num), d(c.den))
		if !got.Energy.Equal(d(c.want)) {
			t.Errorf("%s×%s÷%s = %s, want %s", c.v, c.num, c.den, got.Energy, c.want)
		}
	}
}
func TestNutrients_AddAndGet(t *testing.T) {
	a := nutrient.Nutrients{Sodium: decimal.NewFromInt(100)}
	got := a.Add(nutrient.Nutrients{Sodium: decimal.NewFromInt(50), Fiber: decimal.NewFromInt(2)})
	if !got.Get("sodium").Equal(decimal.NewFromInt(150)) || !got.Get("fiber").Equal(decimal.NewFromInt(2)) {
		t.Fatalf("got %+v", got)
	}
	if len(nutrient.Keys) != 9 {
		t.Fatal("keys")
	}
	var sum decimal.Decimal
	for _, k := range nutrient.Keys {
		sum = sum.Add(got.Get(k))
	}
	if !sum.Equal(decimal.NewFromInt(152)) {
		t.Fatalf("九項合計應為 152，得到 %s", sum)
	}
	if !got.Get("unknown").IsZero() {
		t.Fatal("不認得的鍵應回傳 0")
	}
}
