package market

import (
	"context"
	"fmt"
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

// DailyClose 回傳 symbols 中有收盤價的資料，以及出現在回應裡的代號（含收盤價為空、"---" 或 0 的無成交列）；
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
		if r.Close == "" || r.Close == "---" {
			continue
		}
		date, err := rocToISO(r.Date)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: tpex %s 日期格式錯誤", ErrParse, r.Code)
		}
		close, err := decimal.NewFromString(r.Close)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: tpex %s 收盤價格式錯誤", ErrParse, r.Code)
		}
		if !close.IsPositive() {
			continue
		}
		out = append(out, Price{Market: "TW", Symbol: r.Code, Date: date, Close: close, Source: "tpex"})
	}
	return out, listed, nil
}
