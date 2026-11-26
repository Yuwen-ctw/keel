package chat

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供對話與使用者指示的 HTTP 端點；訊息只能由代理程式端點新增。
type Handler struct {
	Svc *Service
	// ModelNames 回傳可選的模型名稱，第一個為新對話的預設模型。
	ModelNames func() []string
}

func uidOf(r *http.Request) (uuid.UUID, error) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		return uuid.Nil, apperr.Unauthorized()
	}
	return p.UserID, nil
}

func idOf(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, apperr.Invalid("id", "ID 格式不正確")
	}
	return id, nil
}

func queryInt(r *http.Request, key string) (int, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, apperr.Invalid(key, "數值格式不正確")
	}
	return n, nil
}

func (h *Handler) ListConversations(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	list, err := h.Svc.ListConversations(r.Context(), u)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteList(w, list, "")
}

func (h *Handler) CreateConversation(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	c, err := h.Svc.CreateConversation(r.Context(), u, h.defaultModel())
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, c)
}

func (h *Handler) GetConversation(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := idOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	c, err := h.Svc.GetConversation(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (h *Handler) PatchConversation(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := idOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		Title *string `json:"title"`
		Model *string `json:"model"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if body.Model != nil && !slices.Contains(h.ModelNames(), *body.Model) {
		httpx.WriteError(w, apperr.Invalid("model", "不支援的模型"))
		return
	}
	c, err := h.Svc.UpdateConversation(r.Context(), u, id, body.Title, body.Model)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

// DeleteConversation 刪除對話與其訊息；還有草稿時回 409。
func (h *Handler) DeleteConversation(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := idOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.Svc.DeleteConversation(r.Context(), u, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) ListMessages(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := idOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	before, err := queryInt(r, "before")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	limit, err := queryInt(r, "limit")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	limit = clampMessageLimit(limit)
	list, err := h.Svc.ListMessages(r.Context(), u, id, int64(before), limit)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	// 訊息由新到舊；整頁都滿時可能還有更舊的，next 為這頁最舊一筆的 seq。
	next := ""
	if len(list) == limit {
		next = strconv.FormatInt(list[len(list)-1].Seq, 10)
	}
	httpx.WriteList(w, list, next)
}

func (h *Handler) ListInstructions(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	list, err := h.Svc.ListInstructions(r.Context(), u, r.URL.Query().Get("include_archived") == "true")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteList(w, list, "")
}

func (h *Handler) GetInstruction(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := idOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	v, err := h.Svc.GetInstruction(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (h *Handler) CreateInstruction(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	in, err := h.Svc.CreateInstruction(r.Context(), u, body.Text)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, in)
}

func (h *Handler) PatchInstruction(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := idOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		Text   *string `json:"text"`
		Status *string `json:"status"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	in, err := h.Svc.UpdateInstruction(r.Context(), u, id, body.Text, body.Status)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, in)
}

// ListModels 回傳可選模型與預設模型。
func (h *Handler) ListModels(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": h.ModelNames(), "default": h.defaultModel()})
}

// ConversationStats 回傳對話資訊（訊息數、累計 token 與各模型明細）。
func (h *Handler) ConversationStats(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := idOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	v, err := h.Svc.ConversationStats(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

// defaultModel 回傳新對話的預設模型（清單第一個）；Register 已確保清單不為空。
func (h *Handler) defaultModel() string { return h.ModelNames()[0] }

// Register 掛上所有對話與指示路由；模型清單未設定或為空時直接 panic，讓設定錯誤在啟動時就發現。
func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	if h.ModelNames == nil || len(h.ModelNames()) == 0 {
		panic("chat: Handler.ModelNames 必須回傳至少一個模型")
	}
	authed("GET /v1/models", http.HandlerFunc(h.ListModels))
	authed("GET /v1/conversations", http.HandlerFunc(h.ListConversations))
	authed("POST /v1/conversations", http.HandlerFunc(h.CreateConversation))
	authed("GET /v1/conversations/{id}", http.HandlerFunc(h.GetConversation))
	authed("PATCH /v1/conversations/{id}", http.HandlerFunc(h.PatchConversation))
	authed("DELETE /v1/conversations/{id}", http.HandlerFunc(h.DeleteConversation))
	authed("GET /v1/conversations/{id}/stats", http.HandlerFunc(h.ConversationStats))
	authed("GET /v1/conversations/{id}/messages", http.HandlerFunc(h.ListMessages))
	authed("GET /v1/instructions", http.HandlerFunc(h.ListInstructions))
	authed("GET /v1/instructions/{id}", http.HandlerFunc(h.GetInstruction))
	authed("POST /v1/instructions", http.HandlerFunc(h.CreateInstruction))
	authed("PATCH /v1/instructions/{id}", http.HandlerFunc(h.PatchInstruction))
}
