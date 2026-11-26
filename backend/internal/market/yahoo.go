package market

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"
	_ "time/tzdata" // 容器或 Windows 沒有系統時區資料時，America/New_York 等仍可載入

	"github.com/shopspring/decimal"
)

const defaultYahooBaseURL = "https://query1.finance.yahoo.com"

// Yahoo 為 Yahoo Finance chart 端點用戶端（美股收盤價與 USD/TWD 匯率），不需要金鑰。
type Yahoo struct {
	BaseURL string
	Client  *http.Client
}

type yahooResponse struct {
	Chart struct {
		Result []struct {
			Meta struct {
				ExchangeTimezoneName string `json:"exchangeTimezoneName"`
			} `json:"meta"`
			Timestamp  []int64 `json:"timestamp"`
			Indicators struct {
				Quote []struct {
					Close []*float64 `json:"close"`
				} `json:"quote"`
			} `json:"indicators"`
		} `json:"result"`
		Error any `json:"error"`
	} `json:"chart"`
}

type yahooPoint struct {
	date  string
	close decimal.Decimal
}

// DailyClose 取收盤價 close（不用 adjclose，避免股息重複計算）。
func (c Yahoo) DailyClose(ctx context.Context, symbol, from, to string) ([]Price, error) {
	pts, err := c.fetch(ctx, symbol, from, to)
	if err != nil {
		return nil, err
	}
	out := make([]Price, 0, len(pts))
	for _, p := range pts {
		out = append(out, Price{Market: "US", Symbol: symbol, Date: p.date, Close: p.close, Source: "yahoo"})
	}
	return out, nil
}

// FxDaily 取 USD/TWD 日匯率 close（Yahoo 代號 TWD=X）。
func (c Yahoo) FxDaily(ctx context.Context, from, to string) ([]Rate, error) {
	pts, err := c.fetch(ctx, "TWD=X", from, to)
	if err != nil {
		return nil, err
	}
	out := make([]Rate, 0, len(pts))
	for _, p := range pts {
		out = append(out, Rate{Pair: "USDTWD", Date: p.date, Rate: p.close, Source: "yahoo"})
	}
	return out, nil
}

func (c Yahoo) fetch(ctx context.Context, symbol, from, to string) ([]yahooPoint, error) {
	base := c.BaseURL
	if base == "" {
		base = defaultYahooBaseURL
	}
	f, err := time.Parse(dateFmt, from)
	if err != nil {
		return nil, fmt.Errorf("%w: 起日格式錯誤", ErrParse)
	}
	t, err := time.Parse(dateFmt, to)
	if err != nil {
		return nil, fmt.Errorf("%w: 迄日格式錯誤", ErrParse)
	}
	q := url.Values{
		"interval": {"1d"},
		"period1":  {strconv.FormatInt(f.Unix(), 10)},
		"period2":  {strconv.FormatInt(t.AddDate(0, 0, 1).Unix(), 10)},
	}
	var resp yahooResponse
	if err := getJSON(ctx, c.Client, base+"/v8/finance/chart/"+url.PathEscape(symbol)+"?"+q.Encode(), &resp); err != nil {
		return nil, err
	}
	if resp.Chart.Error != nil || len(resp.Chart.Result) == 0 {
		return nil, fmt.Errorf("%w: yahoo 回應無資料或含錯誤", ErrParse)
	}
	r := resp.Chart.Result[0]
	if len(r.Timestamp) == 0 {
		return nil, nil // 區間內沒有交易日
	}
	if len(r.Indicators.Quote) == 0 || len(r.Indicators.Quote[0].Close) != len(r.Timestamp) {
		return nil, fmt.Errorf("%w: yahoo 時間戳與收盤價長度不符", ErrParse)
	}
	if r.Meta.ExchangeTimezoneName == "" {
		return nil, fmt.Errorf("%w: yahoo 缺少交易所時區", ErrParse)
	}
	loc, err := time.LoadLocation(r.Meta.ExchangeTimezoneName)
	if err != nil {
		return nil, fmt.Errorf("%w: yahoo 交易所時區無法辨識", ErrParse)
	}
	closes := r.Indicators.Quote[0].Close
	out := make([]yahooPoint, 0, len(closes))
	for i, v := range closes {
		if v == nil {
			continue
		}
		// 來源本身是 JSON 數字，這是唯一接觸浮點數之處；經最短十進位字串轉 decimal 後取 6 位。
		d, err := decimal.NewFromString(strconv.FormatFloat(*v, 'f', -1, 64))
		if err != nil {
			// 單一列收盤價異常只略過該列並記錄。
			log.Printf("market: 略過收盤價格式異常的列 source=yahoo symbol=%s", symbol)
			continue
		}
		d = d.Round(6)
		if !d.IsPositive() {
			continue
		}
		out = append(out, yahooPoint{date: time.Unix(r.Timestamp[i], 0).In(loc).Format(dateFmt), close: d})
	}
	return out, nil
}
