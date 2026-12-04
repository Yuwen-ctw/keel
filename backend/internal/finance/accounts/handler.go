package accounts

import (
	"net/http"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供帳戶的 HTTP 端點。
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
		Name        string  `json:"name"`
		Institution string  `json:"institution"`
		Type        Type    `json:"type"`
		Currency    string  `json:"currency"`
		BasketMode  *string `json:"basket_mode"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	a, err := h.Svc.Create(r.Context(), u, Account{Name: body.Name, Institution: body.Institution, Type: body.Type, Currency: body.Currency, BasketMode: body.BasketMode})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, a)
}

// Patch 只接受 name、institution、status；其他欄位（含 type、currency、basket_mode）會被拒絕。
func (h *Handler) Patch(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		Name        *string `json:"name"`
		Institution *string `json:"institution"`
		Status      *string `json:"status"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	a, err := h.Svc.Update(r.Context(), u, id, body.Name, body.Institution, body.Status)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, a)
}

// Register 掛上所有帳戶路由。
func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("GET /v1/accounts", http.HandlerFunc(h.List))
	authed("PUT /v1/accounts/order", http.HandlerFunc(h.Order))
	authed("GET /v1/accounts/{id}", http.HandlerFunc(h.Get))
	authed("POST /v1/accounts", http.HandlerFunc(h.Create))
	authed("PATCH /v1/accounts/{id}", http.HandlerFunc(h.Patch))
}

// Order 依本文的 ids 重排同類型帳戶：{"type": "cash", "ids": [...]}；成功回 204。
func (h *Handler) Order(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		Type Type        `json:"type"`
		IDs  []uuid.UUID `json:"ids"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.Svc.Reorder(r.Context(), u, body.Type, body.IDs); err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
