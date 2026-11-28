package tfda

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
)

func parseSample(t *testing.T) []Food {
	t.Helper()
	f, err := os.Open("testdata/sample.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	foods, err := ParseCSV(f)
	if err != nil {
		t.Fatalf("ParseCSV: %v", err)
	}
	return foods
}

func eq(t *testing.T, name string, got decimal.Decimal, want string) {
	t.Helper()
	if !got.Equal(decimal.RequireFromString(want)) {
		t.Errorf("%s = %s，預期 %s", name, got, want)
	}
}

func TestParseCSVMapsNutrients(t *testing.T) {
	foods := parseSample(t)
	if len(foods) != 3 {
		t.Fatalf("筆數 = %d，預期 3", len(foods))
	}
	wantOrder := []string{"A0550601", "E3000103", "M1100101"}
	for i, id := range wantOrder {
		if foods[i].ExternalID != id {
			t.Fatalf("第 %d 筆 = %s，預期 %s（需依整合編號排序）", i, foods[i].ExternalID, id)
		}
	}
	rice, cabbage, oil := foods[0], foods[1], foods[2]

	eq(t, "大豆油 trans_fat", oil.Nutrients.TransFat, "0.25")
	if oil.Nutrients.TransFat.String() != "0.25" {
		t.Errorf("trans_fat 字串 = %s", oil.Nutrients.TransFat.String())
	}
	eq(t, "白飯 energy（修正熱量）", rice.Nutrients.Energy, "183")
	eq(t, "白飯 fiber", rice.Nutrients.Fiber, "0")
	eq(t, "甘藍 energy", cabbage.Nutrients.Energy, "24")
	eq(t, "甘藍 fiber", cabbage.Nutrients.Fiber, "2.1")
	eq(t, "甘藍 sodium", cabbage.Nutrients.Sodium, "18")
	if cabbage.Aliases != "高麗菜,包心菜" {
		t.Errorf("Aliases = %q", cabbage.Aliases)
	}
	if cabbage.Category != "蔬菜類" || cabbage.Name != "甘藍(圓球形)" || cabbage.Description != "樣品狀態:生" {
		t.Errorf("基本欄位不符：%+v", cabbage)
	}
}

func TestParseCSVErrors(t *testing.T) {
	const head = "\"食品分類\",\"資料類別\",\"整合編號\",\"樣品名稱\",\"俗名\",\"樣品英文名稱\",\"內容物描述\",\"廢棄率\",\"分析項分類\",\"分析項\",\"含量單位\",\"每100克含量\",\"樣本數\",\"標準差\",\"每單位含量\",\"每單位重\",\"每單位重含量\"\n"
	names := []string{"修正熱量", "粗蛋白", "粗脂肪", "飽和脂肪", "反式脂肪", "總碳水化合物", "糖質總量", "鈉", "膳食纖維"}
	build := func(id string, mutate func(name string) (skip bool, val string), extra string) string {
		var b strings.Builder
		b.WriteString(head)
		for _, n := range names {
			skip, val := mutate(n)
			if skip {
				continue
			}
			b.WriteString("\"蔬菜類\",\"x\",\"" + id + "\",\"名\",\"\",\"\",\"\",\"0\",\"c\",\"" + n + "\",\"g\",\"" + val + "\",\"1\",,,,\n")
		}
		return b.String() + extra
	}
	ok := func(string) (bool, string) { return false, "1" }
	cases := map[string]string{
		"重複分析項": build("D1", ok, "\"蔬菜類\",\"x\",\"D1\",\"名\",\"\",\"\",\"\",\"0\",\"c\",\"鈉\",\"mg\",\"2\",\"1\",,,,\n"),
		"缺粗蛋白":  build("D2", func(n string) (bool, string) { return n == "粗蛋白", "1" }, ""),
		"非數值":   build("D3", func(n string) (bool, string) { return false, map[bool]string{true: "abc", false: "1"}[n == "鈉"] }, ""),
		"負數":    build("D4", func(n string) (bool, string) { return false, map[bool]string{true: "-1", false: "1"}[n == "粗脂肪"] }, ""),
	}
	ids := map[string]string{"重複分析項": "D1", "缺粗蛋白": "D2", "非數值": "D3", "負數": "D4"}
	analytes := map[string]string{"重複分析項": "鈉", "缺粗蛋白": "粗蛋白", "非數值": "鈉", "負數": "粗脂肪"}
	for name, csv := range cases {
		_, err := ParseCSV(strings.NewReader(csv))
		if err == nil {
			t.Errorf("%s：預期錯誤", name)
			continue
		}
		if !strings.Contains(err.Error(), ids[name]) {
			t.Errorf("%s：錯誤訊息未含整合編號：%v", name, err)
		}
		if !strings.Contains(err.Error(), analytes[name]) {
			t.Errorf("%s：錯誤訊息未含分析項：%v", name, err)
		}
	}
	// 兩個問題樣品（故意倒序給）：兩者都要列出，且依整合編號排序。
	multi := build("Z9", func(n string) (bool, string) { return false, map[bool]string{true: "abc", false: "1"}[n == "鈉"] }, "") +
		strings.TrimPrefix(build("B2", func(n string) (bool, string) { return n == "粗蛋白", "1" }, ""), head)
	_, err := ParseCSV(strings.NewReader(multi))
	if err == nil {
		t.Fatal("兩個問題樣品：預期錯誤")
	}
	msg := err.Error()
	i2, i9 := strings.Index(msg, "B2"), strings.Index(msg, "Z9")
	if i2 < 0 || i9 < 0 || i2 > i9 {
		t.Errorf("應列出 B2 與 Z9 且依序排列：%v", err)
	}
	if _, err := ParseCSV(strings.NewReader(build("OK", ok, ""))); err != nil {
		t.Errorf("合法資料不應失敗：%v", err)
	}
}

func TestEncodeDeterministic(t *testing.T) {
	foods := parseSample(t)
	var a, b bytes.Buffer
	if err := Encode(&a, foods); err != nil {
		t.Fatal(err)
	}
	if err := Encode(&b, foods); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("同一輸入兩次編碼結果不同")
	}
	got, err := decode(a.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(foods) {
		t.Fatalf("筆數 = %d", len(got))
	}
	for i := range foods {
		if got[i].ExternalID != foods[i].ExternalID || !got[i].Nutrients.TransFat.Equal(foods[i].Nutrients.TransFat) {
			t.Errorf("第 %d 筆還原不符", i)
		}
	}
}

func TestEmbedded(t *testing.T) {
	foods, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if len(foods) != 2213 {
		t.Errorf("嵌入資料筆數 = %d，預期 2213", len(foods))
	}
	cats := map[string]bool{}
	for _, f := range foods {
		cats[f.Category] = true
	}
	if len(cats) != 18 {
		t.Errorf("嵌入資料分類數 = %d，預期 18", len(cats))
	}
}

func TestParseCSVEmptyIDReportsLineNumber(t *testing.T) {
	header := "食品分類,整合編號,樣品名稱,俗名,內容物描述,分析項,每100克含量\n"
	csv := header + "穀物類,A001,白飯,,,修正熱量,183\n穀物類,,無編號,,,修正熱量,1\n"
	_, err := ParseCSV(strings.NewReader(csv))
	if err == nil || !strings.Contains(err.Error(), "第 3 行：整合編號為空") {
		t.Errorf("err = %v，預期含「第 3 行：整合編號為空」", err)
	}
}
