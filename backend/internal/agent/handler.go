package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/genai"

	"keel/internal/auth"
	"keel/internal/chat"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// streamErrorMessage 是串流開始後的錯誤訊息；不透露內部錯誤。
const streamErrorMessage = "AI 服務暫時無法回應，請稍後再試"

// modelRejectedMessage 是模型拒絕這次請求（4xx，例如圖片太大或格式不支援）時的訊息。
const modelRejectedMessage = "AI 無法處理這則訊息（可能是圖片太大或格式不支援）"

// modelUnavailableFormat 是模型回 404（名稱錯誤或該區域沒有此模型）時的訊息，%s 為模型名稱。
const modelUnavailableFormat = "模型 %s 目前無法使用，請改選其他模型"

// Handler 以 Server-Sent Events 提供對話回覆。Svc 為 nil 或沒有設定模型時，端點回 internal「AI 服務未設定」。
// HeartbeatInterval 為 0 時用 15 秒；串流開始後以此間隔送出 SSE 註解行，避免閒置連線被中間層切斷。
type Handler struct {
	Svc               *Service
	HeartbeatInterval time.Duration
}

const defaultHeartbeat = 15 * time.Second

func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("POST /v1/conversations/{id}/messages", http.HandlerFunc(h.PostMessage))
	authed("GET /v1/ai/usage/today", http.HandlerFunc(h.GetTodayUsage))
}

// GetTodayUsage 回傳使用者今天的 AI 用量與每日上限（見 TodayUsage）。
func (h *Handler) GetTodayUsage(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	if h.Svc == nil {
		httpx.WriteError(w, &apperr.Error{Code: "internal", Message: "AI 服務未設定"})
		return
	}
	u, err := h.Svc.TodayUsage(r.Context(), p.UserID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, u)
}

type postMessageBody struct {
	Text          string      `json:"text"`
	AttachmentIDs []uuid.UUID `json:"attachment_ids"`
}

// PostMessage 先以一般 JSON 回應所有驗證錯誤；使用者訊息保存後才開始串流：
// user → delta… → done，或 user → delta… → error。
func (h *Handler) PostMessage(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	if h.Svc == nil || len(h.Svc.Models.Names()) == 0 {
		httpx.WriteError(w, &apperr.Error{Code: "internal", Message: "AI 服務未設定"})
		return
	}
	convID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, apperr.Invalid("id", "ID 格式不正確"))
		return
	}
	var body postMessageBody
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}

	rc := http.NewResponseController(w)
	started := false
	var mu sync.Mutex // 心跳與事件寫入都經過它，ResponseWriter 不會被並行寫入
	send := func(event string, data any) {
		b, err := json.Marshal(data) // 單行
		if err != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		_ = rc.Flush()
	}
	stopHeartbeat := make(chan struct{})
	var hb sync.WaitGroup
	defer func() { // 串流結束：停止心跳並等它離開，handler 才回傳
		close(stopHeartbeat)
		hb.Wait()
	}()
	interval := h.HeartbeatInterval
	if interval <= 0 {
		interval = defaultHeartbeat
	}
	startHeartbeat := func() {
		hb.Add(1)
		go func() {
			defer hb.Done()
			t := time.NewTicker(interval)
			defer t.Stop()
			for {
				select {
				case <-stopHeartbeat:
					return
				case <-t.C:
					mu.Lock()
					_, _ = fmt.Fprint(w, ": ping\n\n")
					_ = rc.Flush()
					mu.Unlock()
				}
			}
		}()
	}
	start := func() {
		hd := w.Header()
		hd.Set("Content-Type", "text/event-stream")
		hd.Set("Cache-Control", "no-cache")
		hd.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		started = true
		startHeartbeat()
	}

	res, err := h.Svc.ReplyStream(r.Context(), p.UserID, convID, body.Text, body.AttachmentIDs,
		func(m chat.Message) {
			start()
			send("user", map[string]any{"message": m})
		},
		func(d Delta) { send("delta", map[string]string{"text": d.Text}) },
	)
	if err != nil {
		if !started {
			// 每日用量上限：Retry-After 為到台北隔日 00:00 的秒數（無條件進位）。
			if d := RetryAfter(err); d > 0 {
				w.Header().Set("Retry-After", strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10))
			}
			httpx.WriteError(w, err) // 驗證錯誤、用量上限或使用者訊息保存失敗
			return
		}
		// 中途失敗時仍附上顯示與影響的事件 ID；有保存「回覆中斷」訊息時一併送出。
		data := map[string]any{
			"error":           map[string]string{"code": "internal", "message": streamErrorText(err, res.Model)},
			"event_ids":       idsOrEmpty(res.Affected),
			"shown_event_ids": idsOrEmpty(res.Shown),
		}
		if res.AssistantMessage.ID != uuid.Nil {
			data["message"] = res.AssistantMessage
		}
		send("error", data)
		return
	}
	send("done", map[string]any{"message": res.AssistantMessage, "event_ids": idsOrEmpty(res.Affected)})
}

func idsOrEmpty(ids []uuid.UUID) []uuid.UUID {
	if ids == nil {
		return []uuid.UUID{}
	}
	return ids
}

// streamErrorText 依錯誤類型選固定訊息，不含錯誤內容：模型不存在（404）時提示改選其他模型，
// 模型拒絕請求（其他 4xx）時提示可能是圖片問題，其他一律為暫時無法回應。model 是這次回覆使用的模型。
func streamErrorText(err error, model string) string {
	var api genai.APIError
	if errors.As(err, &api) {
		switch {
		case api.Code == http.StatusNotFound:
			return fmt.Sprintf(modelUnavailableFormat, model)
		case api.Code >= 400 && api.Code < 500 && api.Code != http.StatusTooManyRequests:
			return modelRejectedMessage
		}
	}
	return streamErrorMessage
}
