package categories

import (
	"encoding/json"
	"net/http"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供分類的 HTTP 端點。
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
	kind := Kind(r.URL.Query().Get("kind"))
	if !kind.valid() {
		httpx.WriteError(w, apperr.Invalid("kind", "分類類型不正確"))
		return
	}
	list, err := h.Svc.List(r.Context(), u, kind)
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
	var body struct {
		Kind     Kind       `json:"kind"`
		Name     string     `json:"name"`
		ParentID *uuid.UUID `json:"parent_id"`
		Nature   *Nature    `json:"nature"`
		Currency *string    `json:"currency"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	c, err := h.Svc.Create(r.Context(), u, CreateInput{Kind: body.Kind, Name: body.Name, ParentID: body.ParentID, Nature: body.Nature, Currency: body.Currency})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, c)
}

// Patch 本文只能是 name、status 或 nature 其中之一。
func (h *Handler) Patch(w http.ResponseWriter, r *http.Request) {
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
	var body map[string]json.RawMessage
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	bad := apperr.Invalid("", "本文只能包含 name、status、nature 其中之一")
	if len(body) != 1 {
		httpx.WriteError(w, bad)
		return
	}
	var c Category
	switch {
	case body["name"] != nil:
		var name string
		if err = json.Unmarshal(body["name"], &name); err != nil {
			httpx.WriteError(w, apperr.Invalid("name", "名稱格式不正確"))
			return
		}
		c, err = h.Svc.Rename(r.Context(), u, id, name)
	case body["status"] != nil:
		var st string
		if err = json.Unmarshal(body["status"], &st); err != nil || (st != "archived" && st != "active") {
			httpx.WriteError(w, apperr.Invalid("status", "status 只能是 archived 或 active"))
			return
		}
		if st == "active" {
			c, err = h.Svc.Unarchive(r.Context(), u, id)
		} else {
			c, err = h.Svc.Archive(r.Context(), u, id)
		}
	case body["nature"] != nil:
		var n *Nature
		if err = json.Unmarshal(body["nature"], &n); err != nil {
			httpx.WriteError(w, apperr.Invalid("nature", "資金性質格式不正確"))
			return
		}
		c, err = h.Svc.SetNature(r.Context(), u, id, n)
	default:
		httpx.WriteError(w, bad)
		return
	}
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (h *Handler) Merge(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		Into uuid.UUID `json:"into"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	c, err := h.Svc.Merge(r.Context(), u, id, body.Into)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (h *Handler) Unmerge(w http.ResponseWriter, r *http.Request) {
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
	c, err := h.Svc.Unmerge(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

// Delete 刪除沒有被使用的分類。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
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
	if err := h.Svc.Delete(r.Context(), u, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Register 掛上所有分類路由。
func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("GET /v1/categories", http.HandlerFunc(h.List))
	authed("PUT /v1/categories/order", http.HandlerFunc(h.Order))
	authed("GET /v1/categories/{id}", http.HandlerFunc(h.Get))
	authed("POST /v1/categories", http.HandlerFunc(h.Create))
	authed("PATCH /v1/categories/{id}", http.HandlerFunc(h.Patch))
	authed("DELETE /v1/categories/{id}", http.HandlerFunc(h.Delete))
	authed("POST /v1/categories/{id}/merge", http.HandlerFunc(h.Merge))
	authed("POST /v1/categories/{id}/unmerge", http.HandlerFunc(h.Unmerge))
}

// Order 依本文的 ids 重排同層分類：{"kind": "expense", "parent_id": null, "ids": [...]}；成功回 204。
func (h *Handler) Order(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		Kind     Kind        `json:"kind"`
		ParentID *uuid.UUID  `json:"parent_id"`
		IDs      []uuid.UUID `json:"ids"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.Svc.Reorder(r.Context(), u, body.Kind, body.ParentID, body.IDs); err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
