package nutrition

import (
	"net/http"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供營養彙總的 HTTP 端點。
type Handler struct{ Svc *Service }

// Summary 回傳營養彙總；period 必填，必須是 day、week 或 month。
func (h *Handler) Summary(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	q := r.URL.Query()
	switch q.Get("period") {
	case "day", "week", "month":
	default:
		httpx.WriteError(w, apperr.Invalid("period", "週期必須是 day、week 或 month"))
		return
	}
	res, err := h.Svc.Summary(r.Context(), p.UserID, Query{From: q.Get("from"), To: q.Get("to"), Period: q.Get("period")})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

// Register 掛上營養彙總路由。
func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("GET /v1/nutrition/summary", http.HandlerFunc(h.Summary))
}
