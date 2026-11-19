package agent

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/chat"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// streamErrorMessage 是串流開始後的錯誤訊息；不透露內部錯誤。
const streamErrorMessage = "AI 服務暫時無法回應，請稍後再試"

// Handler 以 Server-Sent Events 提供對話回覆。Svc 為 nil 或沒有設定模型時，端點回 internal「AI 服務未設定」。
type Handler struct{ Svc *Service }

func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("POST /v1/conversations/{id}/messages", http.HandlerFunc(h.PostMessage))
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
	if h.Svc == nil || h.Svc.Model == nil {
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
	send := func(event string, data any) {
		b, err := json.Marshal(data) // 單行
		if err != nil {
			return
		}
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		_ = rc.Flush()
	}
	start := func() {
		hd := w.Header()
		hd.Set("Content-Type", "text/event-stream")
		hd.Set("Cache-Control", "no-cache")
		hd.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		started = true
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
			httpx.WriteError(w, err) // 驗證錯誤或使用者訊息保存失敗
			return
		}
		send("error", map[string]any{"error": map[string]string{"code": "internal", "message": streamErrorMessage}})
		return
	}
	ids := res.AssistantMessage.EventIDs
	if ids == nil {
		ids = []uuid.UUID{}
	}
	send("done", map[string]any{"message": res.AssistantMessage, "event_ids": ids})
}
