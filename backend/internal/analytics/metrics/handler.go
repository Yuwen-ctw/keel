package metrics

import (
	"net/http"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供指標定義的 HTTP 端點。
type Handler struct{ Svc *Service }

func uid(r *http.Request) (uuid.UUID, error) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		return uuid.Nil, apperr.Unauthorized()
	}
	return p.UserID, nil
}

func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, apperr.Invalid("id", "ID 格式不正確")
	}
	return id, nil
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
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, err)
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
	var d Definition
	if err := httpx.DecodeJSON(r, &d); err != nil {
		httpx.WriteError(w, err)
		return
	}
	out, err := h.Svc.Create(r.Context(), u, d)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var d Definition
	if err := httpx.DecodeJSON(r, &d); err != nil {
		httpx.WriteError(w, err)
		return
	}
	out, err := h.Svc.Update(r.Context(), u, id, d)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) Archive(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	out, err := h.Svc.Archive(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) Evaluate(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var q EvalQuery
	if err := httpx.DecodeJSON(r, &q); err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.Svc.Evaluate(r.Context(), u, id, q)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

// Register 掛上所有指標定義路由。
func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("GET /v1/metrics", http.HandlerFunc(h.List))
	authed("GET /v1/metrics/{id}", http.HandlerFunc(h.Get))
	authed("POST /v1/metrics", http.HandlerFunc(h.Create))
	authed("PUT /v1/metrics/{id}", http.HandlerFunc(h.Update))
	authed("POST /v1/metrics/{id}/archive", http.HandlerFunc(h.Archive))
	authed("POST /v1/metrics/{id}/evaluate", http.HandlerFunc(h.Evaluate))
}
