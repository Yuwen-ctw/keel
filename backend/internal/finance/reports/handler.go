package reports

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供報表的 HTTP 端點。
type Handler struct{ Svc *Service }

func (h *Handler) Budgets(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	res, err := h.Svc.BudgetBalancesPeriod(r.Context(), p.UserID, r.URL.Query().Get("as_of"), r.URL.Query().Get("month"), r.URL.Query().Get("year"))
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) BudgetEntries(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, apperr.NotFound("找不到此預算"))
		return
	}
	q := r.URL.Query()
	res, err := h.Svc.BudgetEntries(r.Context(), p.UserID, id, q.Get("from"), q.Get("to"))
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

// historyParams 解析 {id}、limit、before；id 不是 UUID 視為找不到帳戶，limit 不是正整數回 invalid limit。
func historyParams(r *http.Request) (id uuid.UUID, limit int, before string, err error) {
	id, perr := uuid.Parse(r.PathValue("id"))
	if perr != nil {
		return id, 0, "", apperr.NotFound("找不到此帳戶")
	}
	q := r.URL.Query()
	if v := q.Get("limit"); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n <= 0 {
			return id, 0, "", apperr.Invalid("limit", "invalid limit")
		}
		limit = n
	}
	return id, limit, q.Get("before"), nil
}

func (h *Handler) AccountSnapshots(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	id, limit, before, err := historyParams(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.Svc.AccountSnapshots(r.Context(), p.UserID, id, limit, before)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) AccountTransfers(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	id, limit, before, err := historyParams(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.Svc.AccountTransfers(r.Context(), p.UserID, id, limit, before)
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
	authed("GET /v1/budgets/{id}/entries", http.HandlerFunc(h.BudgetEntries))
	authed("GET /v1/reports/accounts", http.HandlerFunc(h.Accounts))
	authed("GET /v1/reports/unallocated", http.HandlerFunc(h.Unallocated))
	authed("GET /v1/accounts/{id}/snapshots", http.HandlerFunc(h.AccountSnapshots))
	authed("GET /v1/accounts/{id}/transfers", http.HandlerFunc(h.AccountTransfers))
}
