package reports

import (
	"net/http"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供報表的 HTTP 端點。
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

func (h *Handler) Budgets(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	res, err := h.Svc.BudgetBalances(r.Context(), p.UserID, r.URL.Query().Get("as_of"))
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) Accounts(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	res, err := h.Svc.LatestAccountBalances(r.Context(), p.UserID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) NetWorth(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	res, err := h.Svc.NetWorth(r.Context(), p.UserID, r.URL.Query().Get("as_of"))
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) NetWorthSeries(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	q := r.URL.Query()
	res, err := h.Svc.NetWorthSeries(r.Context(), p.UserID, q.Get("from"), q.Get("to"))
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) NetWorthChange(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	q := r.URL.Query()
	res, err := h.Svc.NetWorthChange(r.Context(), p.UserID, q.Get("from"), q.Get("to"))
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) Unallocated(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	res, err := h.Svc.Unallocated(r.Context(), p.UserID, r.URL.Query().Get("as_of"))
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("GET /v1/reports/budgets", http.HandlerFunc(h.Budgets))
	authed("GET /v1/reports/accounts", http.HandlerFunc(h.Accounts))
	authed("POST /v1/reports/pivot", http.HandlerFunc(h.Pivot))
	authed("GET /v1/reports/net-worth", http.HandlerFunc(h.NetWorth))
	authed("GET /v1/reports/net-worth/series", http.HandlerFunc(h.NetWorthSeries))
	authed("GET /v1/reports/net-worth-change", http.HandlerFunc(h.NetWorthChange))
	authed("GET /v1/reports/unallocated", http.HandlerFunc(h.Unallocated))
}
