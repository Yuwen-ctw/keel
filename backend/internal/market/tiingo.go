package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/shopspring/decimal"
)

const defaultTiingoBaseURL = "https://api.tiingo.com"

var ErrNoToken = errors.New("market: TIINGO_TOKEN 未設定")

// ErrParse 表示外部 API 回應內容無法解析。
var ErrParse = errors.New("market: 回應 JSON 解析失敗")

// HTTPError 表示外部 API 回應非 200；不含回應內容。
type HTTPError struct{ Status int }

func (e *HTTPError) Error() string { return fmt.Sprintf("market: 外部 API 回應 HTTP %d", e.Status) }

// Tiingo 為 Tiingo 用戶端（美股收盤價與 USD/TWD 匯率）。
type Tiingo struct {
	BaseURL, Token string
	Client         *http.Client
}

type tiingoRow struct {
	Date  string           `json:"date"`
	Close *decimal.Decimal `json:"close"`
}

// DailyClose 取收盤價 close（不用 adjClose，避免股息重複計算）。
func (c Tiingo) DailyClose(ctx context.Context, symbol, from, to string) ([]Price, error) {
	rows, err := c.fetch(ctx, "/tiingo/daily/"+url.PathEscape(symbol)+"/prices", from, to, nil)
	if err != nil {
		return nil, err
	}
	out := make([]Price, 0, len(rows))
	for _, r := range rows {
		if r.Close == nil || !r.Close.IsPositive() {
			continue
		}
		out = append(out, Price{Market: "US", Symbol: symbol, Date: r.Date, Close: *r.Close, Source: "tiingo"})
	}
	return out, nil
}

// FxDaily 取 USD/TWD 日匯率 close。
func (c Tiingo) FxDaily(ctx context.Context, from, to string) ([]Rate, error) {
	rows, err := c.fetch(ctx, "/tiingo/fx/usdtwd/prices", from, to, url.Values{"resampleFreq": {"1day"}})
	if err != nil {
		return nil, err
	}
	out := make([]Rate, 0, len(rows))
	for _, r := range rows {
		if r.Close == nil || !r.Close.IsPositive() {
			continue
		}
		out = append(out, Rate{Pair: "USDTWD", Date: r.Date, Rate: *r.Close, Source: "tiingo"})
	}
	return out, nil
}

func (c Tiingo) fetch(ctx context.Context, path, from, to string, extra url.Values) ([]tiingoRow, error) {
	if c.Token == "" {
		return nil, ErrNoToken
	}
	base := c.BaseURL
	if base == "" {
		base = defaultTiingoBaseURL
	}
	q := url.Values{"startDate": {from}, "endDate": {to}}
	for k, v := range extra {
		q[k] = v
	}
	var rows []tiingoRow
	if err := getJSON(ctx, c.Client, base+path+"?"+q.Encode(), c.Token, &rows); err != nil {
		return nil, err
	}
	for i := range rows {
		if len(rows[i].Date) < 10 {
			return nil, fmt.Errorf("%w: 日期格式錯誤", ErrParse)
		}
		rows[i].Date = rows[i].Date[:10]
	}
	return rows, nil
}

// getJSON 發出 GET（30 秒逾時）並解碼 JSON；非 200 回傳 *HTTPError，錯誤不含回應內容。
func getJSON(ctx context.Context, client *http.Client, rawURL, token string, v any) error {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Token "+token)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &HTTPError{Status: resp.StatusCode}
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return ErrParse
	}
	return nil
}
