// Package apperr 定義對外回應的應用程式錯誤。
package apperr

// Error 是會原樣回給呼叫端的錯誤；Message 為繁體中文。
type Error struct {
	Code    string
	Message string
	Field   string
	// Cause 是轉成本錯誤前的原始錯誤，只供日誌判斷錯誤類型；不回給呼叫端，也不出現在 Error()。
	Cause error
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func (e *Error) Unwrap() error { return e.Cause }

func NotFound(msg string) *Error { return &Error{Code: "not_found", Message: msg} }

func Invalid(field, msg string) *Error {
	return &Error{Code: "invalid", Message: msg, Field: field}
}

func Conflict(msg string) *Error { return &Error{Code: "conflict", Message: msg} }

func Unauthorized() *Error { return &Error{Code: "unauthorized", Message: "未授權"} }

func RateLimited() *Error {
	return &Error{Code: "rate_limited", Message: "請求太頻繁，請稍後再試"}
}

func Unavailable() *Error {
	return &Error{Code: "unavailable", Message: "登入服務暫時無法使用，請稍後再試"}
}

func Forbidden() *Error {
	return &Error{Code: "forbidden", Message: "此 Google 帳號沒有使用權限"}
}
