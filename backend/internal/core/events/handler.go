package events

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供事件與草稿的 HTTP 端點。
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

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var in CreateInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		httpx.WriteError(w, err)
		return
	}
	ev, err := h.Svc.CreateDraft(r.Context(), u, in)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, ev)
}

// CreateManual 手動新增：ID 由前端產生，一次建立並確認事件；同 ID 重送回 200。
func (h *Handler) CreateManual(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var in struct {
		ID string `json:"id"`
		CreateInput
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := uuid.Parse(in.ID)
	if err != nil {
		httpx.WriteError(w, apperr.Invalid("id", "id 必須是 UUID"))
		return
	}
	ev, created, err := h.Svc.CreateConfirmed(r.Context(), u, id, in.CreateInput)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, map[string]any{"created": created, "event": ev})
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	q := r.URL.Query()
	f := ListFilter{Status: q.Get("status"), Kind: q.Get("kind")}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			httpx.WriteError(w, apperr.Invalid("limit", "limit 必須是正整數"))
			return
		}
		f.Limit = n
	}
	if v := q.Get("before"); v != "" {
		c, err := ParseCursor(v)
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		f.Before = c
	}
	list, err := h.Svc.List(r.Context(), u, f)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	// 整頁都滿時可能還有更舊的事件，next 為這頁最後一筆的游標。
	next := ""
	if len(list) == EffectiveLimit(f.Limit) {
		last := list[len(list)-1]
		next = Cursor{CreatedAt: last.CreatedAt, ID: last.ID}.String()
	}
	httpx.WriteList(w, list, next)
}

// Summary 回傳草稿摘要；目前只支援 status=draft。
func (h *Handler) Summary(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if r.URL.Query().Get("status") != "draft" {
		httpx.WriteError(w, apperr.Invalid("status", "目前只支援 status=draft"))
		return
	}
	sum, err := h.Svc.DraftSummary(r.Context(), u)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sum)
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
	ev, err := h.Svc.Get(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ev)
}

func (h *Handler) Replace(w http.ResponseWriter, r *http.Request) {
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
	var in CreateInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		httpx.WriteError(w, err)
		return
	}
	ev, err := h.Svc.ReplaceDraft(r.Context(), u, id, in)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ev)
}

func (h *Handler) Discard(w http.ResponseWriter, r *http.Request) {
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
	if err := h.Svc.Discard(r.Context(), u, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) Confirm(w http.ResponseWriter, r *http.Request) {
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
	ev, err := h.Svc.Confirm(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ev)
}

// Register 掛上所有事件路由。
func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("POST /v1/events", http.HandlerFunc(h.Create))
	authed("POST /v1/events/manual", http.HandlerFunc(h.CreateManual))
	authed("GET /v1/events", http.HandlerFunc(h.List))
	authed("GET /v1/events/summary", http.HandlerFunc(h.Summary))
	authed("GET /v1/events/{id}", http.HandlerFunc(h.Get))
	authed("PUT /v1/events/{id}", http.HandlerFunc(h.Replace))
	authed("POST /v1/events/{id}/discard", http.HandlerFunc(h.Discard))
	authed("POST /v1/events/{id}/confirm", http.HandlerFunc(h.Confirm))
}
