package chat

import (
	"regexp"
	"strings"
)

// price 是每百萬 token 的美金單價。
type price struct{ Input, CachedInput, Output float64 }

// prices 依模型名稱對應 Vertex AI Global 區域、≤200K 輸入的標準價（2026-11-25 查證官方價格頁）。
// 思考 token 按輸出價格計算。
var prices = map[string]price{
	"gemini-3.5-flash": {Input: 1.50, CachedInput: 0.15, Output: 9.00},
}

var versionSuffix = regexp.MustCompile(`-\d{3}$`)

func priceFor(model string) (price, bool) {
	name := versionSuffix.ReplaceAllString(strings.TrimPrefix(model, "models/"), "")
	p, ok := prices[name]
	return p, ok
}

// CostUSD 估算一次模型呼叫的美金金額；模型沒有價格時回傳 false。
func CostUSD(c LLMCall) (float64, bool) {
	p, ok := priceFor(c.Model)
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
