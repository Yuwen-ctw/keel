package pivot

import (
	"net/http"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供樞紐查詢的 HTTP 端點。
type Handler struct{ Svc *Service }

func (h *Handler) Pivot(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	var q PivotQuery
	if err := httpx.DecodeJSON(r, &q); err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.Svc.Pivot(r.Context(), p.UserID, q)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("POST /v1/reports/pivot", http.HandlerFunc(h.Pivot))
}
