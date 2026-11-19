package budgetrules

import (
	"net/http"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供預算對應規則的 HTTP 端點。
type Handler struct{ Svc *Service }

func uid(r *http.Request) (uuid.UUID, error) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		return uuid.Nil, apperr.Unauthorized()
	}
	return p.UserID, nil
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	list, err := h.Svc.List(r.Context(), u)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteList(w, list, "")
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, apperr.Invalid("id", "ID 格式不正確"))
		return
	}
	v, err := h.Svc.Get(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		ExpenseCategoryID uuid.UUID `json:"expense_category_id"`
		BudgetID          uuid.UUID `json:"budget_id"`
		EffectiveFrom     string    `json:"effective_from"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	rule, err := h.Svc.Create(r.Context(), u, body.ExpenseCategoryID, body.BudgetID, body.EffectiveFrom)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, rule)
}

// Register 掛上預算規則路由。
func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("GET /v1/budget-rules", http.HandlerFunc(h.List))
	authed("GET /v1/budget-rules/{id}", http.HandlerFunc(h.Get))
	authed("POST /v1/budget-rules", http.HandlerFunc(h.Create))
}
