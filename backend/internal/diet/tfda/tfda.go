// Package tfda 處理衛福部食藥署「食品營養成分資料集」：把長格式 CSV 轉成每個樣品一筆的
// 食品資料，編成確定性的 gzip JSON 嵌入後端，供 cmd/migrate 同步。
package tfda

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/shopspring/decimal"

	"keel/internal/diet"
)

// Food 是一個衛福部樣品，營養為每 100 g。
type Food struct {
	ExternalID  string         `json:"external_id"`
	Name        string         `json:"name"`
	Aliases     string         `json:"aliases"`
	Category    string         `json:"category"`
	Description string         `json:"description"`
	Nutrients   diet.Nutrients `json:"nutrients"`
}

//go:embed foods.json.gz
var embedded []byte

// Embedded 解出嵌入的衛福部食品資料。
func Embedded() ([]Food, error) { return decode(embedded) }

// 分析項名稱對應的營養素索引（依 diet.NutrientKeys 順序）。
var analyteIndex = map[string]int{
	"修正熱量": 0, "粗蛋白": 1, "粗脂肪": 2, "飽和脂肪": 3, "反式脂肪": 4,
	"總碳水化合物": 5, "糖質總量": 6, "鈉": 7, "膳食纖維": 8,
}

const transFatIndex = 4

var requiredColumns = []string{"食品分類", "整合編號", "樣品名稱", "俗名", "內容物描述", "分析項", "每100克含量"}

type sample struct {
	food Food
	vals [9]decimal.Decimal
	seen [9]bool
}

// ParseCSV 讀取食藥署 CSV（UTF-8，可帶 BOM），回傳依整合編號排序的食品。
// 每個樣品九項分析項都必須存在、不重複，數值不得為負；空值記為 0。
func ParseCSV(r io.Reader) ([]Food, error) {
	br := bufio.NewReader(r)
	if bom, _ := br.Peek(3); bytes.Equal(bom, []byte{0xEF, 0xBB, 0xBF}) {
		br.Discard(3)
	}
	cr := csv.NewReader(br)
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("讀取表頭失敗：%w", err)
	}
	col := make(map[string]int, len(header))
	for i, h := range header {
		col[strings.TrimSpace(h)] = i
	}
	for _, c := range requiredColumns {
		if _, ok := col[c]; !ok {
			return nil, fmt.Errorf("缺少欄位：%s", c)
		}
	}

	samples := map[string]*sample{}
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("讀取 CSV 失敗：%w", err)
		}
		id := strings.TrimSpace(rec[col["整合編號"]])
		if id == "" {
			return nil, fmt.Errorf("整合編號為空（行 %d）", len(samples))
		}
		s, ok := samples[id]
		if !ok {
			s = &sample{food: Food{
				ExternalID:  id,
				Name:        strings.TrimSpace(rec[col["樣品名稱"]]),
				Aliases:     strings.TrimSpace(rec[col["俗名"]]),
				Category:    strings.TrimSpace(rec[col["食品分類"]]),
				Description: strings.TrimSpace(rec[col["內容物描述"]]),
			}}
			samples[id] = s
		}
		analyte := strings.TrimSpace(rec[col["分析項"]])
		idx, needed := analyteIndex[analyte]
		if !needed {
			continue
		}
		if s.seen[idx] {
			return nil, fmt.Errorf("%s：分析項「%s」重複", id, analyte)
		}
		s.seen[idx] = true
		raw := strings.TrimSpace(rec[col["每100克含量"]])
		v := decimal.Zero
		if raw != "" {
			v, err = decimal.NewFromString(raw)
			if err != nil {
				return nil, fmt.Errorf("%s：分析項「%s」的數值「%s」無法解析", id, analyte, raw)
			}
			if v.IsNegative() {
				return nil, fmt.Errorf("%s：分析項「%s」的數值為負：%s", id, analyte, raw)
			}
		}
		if idx == transFatIndex {
			v = v.Shift(-3) // mg 換成 g
		}
		s.vals[idx] = v
	}

	foods := make([]Food, 0, len(samples))
	for id, s := range samples {
		for name, idx := range analyteIndex {
			if !s.seen[idx] {
				return nil, fmt.Errorf("%s（%s）：缺少分析項「%s」", id, s.food.Name, name)
			}
		}
		n := &s.food.Nutrients
		n.Energy, n.Protein, n.Fat, n.SaturatedFat, n.TransFat = s.vals[0], s.vals[1], s.vals[2], s.vals[3], s.vals[4]
		n.Carbohydrate, n.Sugar, n.Sodium, n.Fiber = s.vals[5], s.vals[6], s.vals[7], s.vals[8]
		foods = append(foods, s.food)
	}
	sort.Slice(foods, func(i, j int) bool { return foods[i].ExternalID < foods[j].ExternalID })
	return foods, nil
}

// Encode 把食品編成 gzip JSON 陣列。gzip 標頭不含時間與檔名，同一輸入輸出位元相同。
func Encode(w io.Writer, foods []Food) error {
	body, err := json.Marshal(foods)
	if err != nil {
		return err
	}
	zw, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := zw.Write(body); err != nil {
		return err
	}
	return zw.Close()
}

func decode(b []byte) ([]Food, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("解壓縮衛福部食品資料失敗：%w", err)
	}
	defer zr.Close()
	var foods []Food
	if err := json.NewDecoder(zr).Decode(&foods); err != nil {
		return nil, fmt.Errorf("解析衛福部食品資料失敗：%w", err)
	}
	return foods, nil
}
