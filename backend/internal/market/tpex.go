package market

import (
	"context"
	"log"
	"net/http"
	"slices"

	"github.com/shopspring/decimal"
)

const defaultTPExBaseURL = "https://www.tpex.org.tw"

// TPEx 為櫃買中心 OpenAPI 用戶端（上櫃股票與債券 ETF 收盤價）。
type TPEx struct {
	BaseURL string
	Client  *http.Client
}

type tpexRow struct {
	Date  string `json:"Date"`
	Code  string `json:"SecuritiesCompanyCode"`
	Close string `json:"Close"`
}

// DailyClose 回傳 symbols 中有收盤價的資料，以及出現在回應裡的代號（含收盤價為空、"--"、"---"、無法解析或 0 的無成交列，
// 以及日期格式異常而略過的列）；
// 櫃買中心此端點只提供最新交易日。
func (c TPEx) DailyClose(ctx context.Context, symbols []string) ([]Price, []string, error) {
	base := c.BaseURL
	if base == "" {
		base = defaultTPExBaseURL
	}
	var rows []tpexRow
	if err := getJSON(ctx, c.Client, base+"/openapi/v1/tpex_mainboard_daily_close_quotes", &rows); err != nil {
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
		if r.Close == "" || r.Close == "---" || r.Close == "--" {
			continue
		}
		date, err := rocToISO(r.Date)
		if err != nil {
			// 單一列日期格式異常只略過該列並記錄，不拖垮整個來源。
			log.Printf("market: 略過日期格式異常的列 source=tpex symbol=%s", r.Code)
			continue
		}
		close, err := decimal.NewFromString(r.Close)
		if err != nil {
			continue // 單一列收盤價無法解析：視為列出但無成交，不拖垮整個來源
		}
		if !close.IsPositive() {
			continue
		}
		out = append(out, Price{Market: "TW", Symbol: r.Code, Date: date, Close: close, Source: "tpex"})
	}
	return out, listed, nil
}
