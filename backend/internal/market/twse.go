package market

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/shopspring/decimal"
)

const defaultTWSEBaseURL = "https://openapi.twse.com.tw"

// TWSE 為證交所 OpenAPI 用戶端（台股收盤價）。
type TWSE struct {
	BaseURL string
	Client  *http.Client
}

type twseRow struct {
	Date         string `json:"Date"`
	Code         string `json:"Code"`
	ClosingPrice string `json:"ClosingPrice"`
}

// DailyClose 回傳 symbols 中有收盤價的資料，以及 symbols 中出現在回應裡的代號（含當日無成交、收盤價為空白或 "--"、
// 日期或收盤價格式異常而略過者）；
// 證交所此端點只提供最新交易日。
func (c TWSE) DailyClose(ctx context.Context, symbols []string) ([]Price, []string, error) {
	base := c.BaseURL
	if base == "" {
		base = defaultTWSEBaseURL
	}
	var rows []twseRow
	if err := getJSON(ctx, c.Client, base+"/v1/exchangeReport/STOCK_DAY_ALL", &rows); err != nil {
		return nil, nil, err
	}
	want := make(map[string]bool, len(symbols))
	for _, s := range symbols {
		want[s] = true
	}
	var out []Price
	var listed []string
	for _, r := range rows {
		if !want[r.Code] {
			continue
		}
		if !slices.Contains(listed, r.Code) {
			listed = append(listed, r.Code)
		}
		if r.ClosingPrice == "" || r.ClosingPrice == "--" {
			continue
		}
		// 單一列格式異常只略過該列並記錄，不讓其他代號的價格一起失敗。
		date, err := rocToISO(r.Date)
		if err != nil {
			log.Printf("market: 略過日期格式異常的列 source=twse symbol=%s", r.Code)
			continue
		}
		close, err := decimal.NewFromString(r.ClosingPrice)
		if err != nil {
			log.Printf("market: 略過收盤價格式異常的列 source=twse symbol=%s", r.Code)
			continue
		}
		if !close.IsPositive() {
			continue
		}
		out = append(out, Price{Market: "TW", Symbol: r.Code, Date: date, Close: close, Source: "twse"})
	}
	return out, listed, nil
}

// rocToISO 將民國日期 YYYMMDD（如 1151118）轉為 2026-11-18。
func rocToISO(s string) (string, error) {
	if len(s) < 7 {
		return "", fmt.Errorf("bad roc date")
	}
	y, err := strconv.Atoi(s[:len(s)-4])
	if err != nil {
		return "", err
	}
	t, err := time.Parse("20060102", fmt.Sprintf("%04d%s", y+1911, s[len(s)-4:]))
	if err != nil {
		return "", err
	}
	return t.Format(dateFmt), nil
}
