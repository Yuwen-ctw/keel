package recurring

import (
	"encoding/json"
	"net/http"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供週期性範本的 HTTP 端點。
type Handler struct{ Svc *Service }

func uid(r *http.Request) (uuid.UUID, error) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		return uuid.Nil, apperr.Unauthorized()
	}
	return p.UserID, nil
}

// decode 讀取修改的本文；id 由路徑決定，本文不接受 id。建立（POST）改用 FromDraftInput。
func decode(r *http.Request) (Template, error) {
	var body struct {
		Name        string                     `json:"name"`
		EventKind   string                     `json:"event_kind"`
		Payload     map[string]json.RawMessage `json:"payload"`
		EveryMonths int                        `json:"every_months"`
		DayOfMonth  int                        `json:"day_of_month"`
		NextOn      string                     `json:"next_on"`
		Status      string                     `json:"status"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return Template{}, err
	}
	return Template{Name: body.Name, EventKind: body.EventKind, Payload: body.Payload, EveryMonths: body.EveryMonths,
		DayOfMonth: body.DayOfMonth, NextOn: body.NextOn, Status: body.Status}, nil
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
	var in FromDraftInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		httpx.WriteError(w, err)
		return
	}
	out, err := h.Svc.CreateFromDraft(r.Context(), u, in)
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
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, apperr.Invalid("id", "ID 格式不正確"))
		return
	}
	t, err := decode(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	out, err := h.Svc.Update(r.Context(), u, id, t)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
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
	if err := h.Svc.Delete(r.Context(), u, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Register 掛上週期性範本路由。
func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("GET /v1/recurring", http.HandlerFunc(h.List))
	authed("GET /v1/recurring/{id}", http.HandlerFunc(h.Get))
	authed("POST /v1/recurring", http.HandlerFunc(h.Create))
	authed("PUT /v1/recurring/{id}", http.HandlerFunc(h.Update))
	authed("DELETE /v1/recurring/{id}", http.HandlerFunc(h.Delete))
}
