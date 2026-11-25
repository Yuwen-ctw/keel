package chat

import (
	"regexp"
	"strings"
	"time"
)

// price 是每百萬 token 的美金單價。
type price struct{ Input, CachedInput, Output float64 }

// priceRule 是某個模型在 Until 之前（不含）適用的單價；Until 為零值表示沒有截止。
// 同一模型依 Until 由早到晚排列，取第一條尚未截止的規則。
type priceRule struct {
	Until time.Time
	Price price
}

// introEnd 是 Gemini 3.6～3.8 Flash 優惠價的截止時間（2026-12-31 太平洋時間結束）。
var introEnd = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)

var (
	flashIntro    = price{Input: 0.75, CachedInput: 0.075, Output: 3.75}
	flashStandard = price{Input: 1.50, CachedInput: 0.15, Output: 7.50}
)

// prices 依模型名稱對應 Vertex AI Global 區域、≤200K 輸入的標準價（2026-11-25 查證官方價格頁）。
// 思考 token 按輸出價格計算。
var prices = map[string][]priceRule{
	"gemini-3.5-flash": {{Price: price{Input: 1.50, CachedInput: 0.15, Output: 9.00}}},
	"gemini-3.6-flash": {{Until: introEnd, Price: flashIntro}, {Price: flashStandard}},
	"gemini-3.7-flash": {{Until: introEnd, Price: flashIntro}, {Price: flashStandard}},
	"gemini-3.8-flash": {{Until: introEnd, Price: flashIntro}, {Price: flashStandard}},
}

var versionSuffix = regexp.MustCompile(`-\d{3}$`)

func priceFor(model string, at time.Time) (price, bool) {
	name := versionSuffix.ReplaceAllString(strings.TrimPrefix(model, "models/"), "")
	for _, r := range prices[name] {
		if r.Until.IsZero() || at.Before(r.Until) {
			return r.Price, true
		}
	}
	return price{}, false
}

// CostUSD 估算一次模型呼叫的美金金額，依呼叫時間 c.At 選價（零值時用現在時間）；模型沒有價格時回傳 false。
func CostUSD(c LLMCall) (float64, bool) {
	at := c.At
	if at.IsZero() {
		at = time.Now()
	}
	p, ok := priceFor(c.Model, at)
	if !ok {
		return 0, false
	}
	uncached := float64(c.PromptTokens - c.CachedTokens)
	cost := uncached*p.Input +
		float64(c.CachedTokens)*p.CachedInput +
		float64(c.OutputTokens+c.ThinkingTokens)*p.Output +
		float64(c.ToolPromptTokens)*p.Input
	return cost / 1e6, true
}
