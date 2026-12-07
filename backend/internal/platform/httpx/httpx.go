// Package httpx 提供 JSON 回應、錯誤對應、請求解碼與存取日誌。
package httpx

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"reflect"
	"sync"
	"time"

	"keel/internal/platform/apperr"
	"keel/internal/platform/jsonx"
)

const maxBodyBytes = 1 << 20

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write json: %v", err)
	}
}

type errBody struct {
	Error errPayload `json:"error"`
}

type errPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

var statusByCode = map[string]int{
	"invalid":      http.StatusBadRequest,
	"not_found":    http.StatusNotFound,
	"conflict":     http.StatusConflict,
	"unauthorized": http.StatusUnauthorized,
	"forbidden":    http.StatusForbidden,
	"rate_limited": http.StatusTooManyRequests,
	"unavailable":  http.StatusServiceUnavailable,
	"internal":     http.StatusInternalServerError, // 訊息為已寫好的繁體中文，可直接回給呼叫端
}

// WriteError 將 *apperr.Error 依 code 轉成對應狀態碼；其他錯誤一律回 500。
func WriteError(w http.ResponseWriter, err error) {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		if status, ok := statusByCode[ae.Code]; ok {
			WriteJSON(w, status, errBody{errPayload{ae.Code, ae.Message, ae.Field}})
			return
		}
	}
	log.Printf("internal error: %v", err)
	WriteJSON(w, http.StatusInternalServerError, errBody{errPayload{Code: "internal", Message: "系統錯誤"}})
}

// DecodeJSON 解碼請求本文，拒絕未知欄位與多餘內容，本文上限 1 MiB；
// 錯誤指出欄位（語法錯誤為 body，其餘為本文內路徑）。
func DecodeJSON(r *http.Request, v any) error {
	return jsonx.Decode(http.MaxBytesReader(nil, r.Body, maxBodyBytes), v, "")
}

// ReadBody 讀出請求本文供呼叫端先整理再交給 jsonx 解碼；上限與超過時的錯誤和 DecodeJSON 相同。
func ReadBody(r *http.Request) ([]byte, error) {
	return jsonx.Read(http.MaxBytesReader(nil, r.Body, maxBodyBytes), "")
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// logThrottle 限制 429 存取日誌的量（被洪水攻擊時避免日誌費用暴增）：每秒最多一筆，
// 被抑制的筆數每分鐘以一行摘要回報。
type logThrottle struct {
	now         func() time.Time
	mu          sync.Mutex
	lastLine    time.Time
	lastSummary time.Time
	suppressed  int
}

var throttle429 = &logThrottle{now: time.Now}

// check 回傳這一筆 429 是否要記錄，以及（每分鐘一次）需要回報的被抑制筆數。
func (t *logThrottle) check() (logIt bool, summary int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if t.lastSummary.IsZero() {
		t.lastSummary = now
	}
	if now.Sub(t.lastSummary) >= time.Minute {
		summary, t.suppressed, t.lastSummary = t.suppressed, 0, now
	}
	if now.Sub(t.lastLine) >= time.Second {
		t.lastLine = now
		return true, summary
	}
	t.suppressed++
	return false, summary
}

// Logging 只記錄方法、路徑樣式、狀態碼與耗時，不記錄請求或回應內容。
func Logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if sw.status == http.StatusTooManyRequests {
			logIt, summary := throttle429.check()
			if summary > 0 {
				log.Printf("429 已抑制 %d 筆（每秒最多記錄一筆 429）", summary)
			}
			if !logIt {
				return
			}
		}
		log.Printf("%s %s %d %s", r.Method, r.Pattern, sw.status, time.Since(start))
	})
}

// Flush 讓 SSE 等串流回應能送出已寫入的資料。
func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap 讓 http.ResponseController 找到底層的 ResponseWriter。
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

type listBody struct {
	Items any    `json:"items"`
	Next  string `json:"next,omitempty"`
}

// WriteList 以 {"items": [...]} 回應列表；items 為 nil（含 nil 切片）時輸出 []，next 為空時省略。
func WriteList(w http.ResponseWriter, items any, next string) {
	if v := reflect.ValueOf(items); items == nil || (v.Kind() == reflect.Slice && v.IsNil()) {
		items = []any{}
	}
	WriteJSON(w, http.StatusOK, listBody{Items: items, Next: next})
}
