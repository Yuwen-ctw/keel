package networth

import (
	"net/http"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供淨值的 HTTP 端點。
type Handler struct{ Svc *Service }

func (h *Handler) serve(w http.ResponseWriter, r *http.Request, run func(p auth.Principal) (any, error)) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	res, err := run(p)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) NetWorth(w http.ResponseWriter, r *http.Request) {
	h.serve(w, r, func(p auth.Principal) (any, error) {
		return h.Svc.At(r.Context(), p.UserID, r.URL.Query().Get("as_of"))
	})
}

func (h *Handler) Series(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	h.serve(w, r, func(p auth.Principal) (any, error) {
		return h.Svc.Series(r.Context(), p.UserID, q.Get("from"), q.Get("to"), q.Get("interval"))
	})
}

func (h *Handler) Change(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	h.serve(w, r, func(p auth.Principal) (any, error) {
		return h.Svc.Change(r.Context(), p.UserID, q.Get("from"), q.Get("to"))
	})
}

func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("GET /v1/reports/net-worth", http.HandlerFunc(h.NetWorth))
	authed("GET /v1/reports/net-worth/series", http.HandlerFunc(h.Series))
	authed("GET /v1/reports/net-worth-change", http.HandlerFunc(h.Change))
}
