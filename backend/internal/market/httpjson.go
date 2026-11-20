package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// ErrParse 表示外部 API 回應內容無法解析。
var ErrParse = errors.New("market: 回應 JSON 解析失敗")

// HTTPError 表示外部 API 回應非 200；不含回應內容。
type HTTPError struct{ Status int }

func (e *HTTPError) Error() string { return fmt.Sprintf("market: 外部 API 回應 HTTP %d", e.Status) }

const browserUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36"

// getJSON 發出 GET（30 秒逾時）並解碼 JSON；非 200 回傳 *HTTPError，錯誤不含回應內容。
func getJSON(ctx context.Context, client *http.Client, rawURL string, v any) error {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", browserUserAgent)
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
