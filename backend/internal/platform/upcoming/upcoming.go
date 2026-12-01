// Package upcoming 解析列表端點的預排（未來日期紀錄）查詢參數。
package upcoming

import (
	"net/url"
	"time"

	"keel/internal/platform/apperr"
)

// Mode 是預排紀錄的納入方式。
type Mode int

const (
	Off  Mode = iota // 不含預排
	With             // 一般紀錄加上預排
	Only             // 只回傳預排
)

// Params 是 upcoming、upcoming_from、upcoming_to 三個查詢參數；From、To 可空。
type Params struct {
	Mode     Mode
	From, To string
}

const dateLayout = "2006-01-02"

// Parse 從查詢字串解析並驗證預排參數。
func Parse(v url.Values) (Params, error) {
	var p Params
	switch v.Get("upcoming") {
	case "", "false", "0":
		p.Mode = Off
	case "true", "1":
		p.Mode = With
	case "only":
		p.Mode = Only
	default:
		return Params{}, apperr.Invalid("upcoming", "upcoming 必須是 true、false、1、0 或 only")
	}
	p.From = v.Get("upcoming_from")
	p.To = v.Get("upcoming_to")
	if p.From != "" {
		if _, err := time.Parse(dateLayout, p.From); err != nil {
			return Params{}, apperr.Invalid("upcoming_from", "日期格式必須是 YYYY-MM-DD")
		}
	}
	if p.To != "" {
		if _, err := time.Parse(dateLayout, p.To); err != nil {
			return Params{}, apperr.Invalid("upcoming_to", "日期格式必須是 YYYY-MM-DD")
		}
	}
	// YYYY-MM-DD 的字串順序等於日期順序
	if p.From != "" && p.To != "" && p.From > p.To {
		return Params{}, apperr.Invalid("upcoming_from", "起始日期不得晚於結束日期")
	}
	return p, nil
}

// Bounds 回傳預排查詢的日期下限與上限（含）；empty 為 true 時不必查詢。
// 下限 = max(p.From, today 的隔天)；上限 = p.To（空字串為不設上限）。
func (p Params) Bounds(today string) (from, to string, empty bool) {
	t, err := time.Parse(dateLayout, today)
	if err != nil {
		return "", "", true
	}
	from = t.AddDate(0, 0, 1).Format(dateLayout)
	if p.From > from {
		from = p.From
	}
	if p.To != "" && p.To < from {
		return "", "", true
	}
	return from, p.To, false
}
