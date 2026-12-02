package diet

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/auth"
	"keel/internal/core/events"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/httpx"
	"keel/internal/platform/upcoming"
)

const maxBodyBytes = 1 << 20

// Handler 提供飲食模組的 HTTP 端點。
type Handler struct {
	Pool    *pgxpool.Pool
	Foods   *FoodService
	Targets *TargetService
	Meals   *MealService
	Events  *events.Service
}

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

// userAndID 取出使用者與路徑上的食物 id；失敗時已寫出錯誤。
func userAndID(w http.ResponseWriter, r *http.Request) (u, id uuid.UUID, ok bool) {
	u, err := uid(r)
	if err == nil {
		id, err = pathID(r)
	}
	if err != nil {
		httpx.WriteError(w, err)
		return u, id, false
	}
	return u, id, true
}

// foodInputOf 讀取並解碼請求本文為 FoodInput。
func foodInputOf(r *http.Request) (FoodInput, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	if err != nil {
		return FoodInput{}, apperr.Invalid("body", "請求內容格式錯誤")
	}
	return DecodeFoodInput(raw, "")
}

func (h *Handler) ListFoods(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 {
			httpx.WriteError(w, apperr.Invalid("limit", "limit 必須是正整數"))
			return
		}
	}
	offset := 0
	if v := r.URL.Query().Get("offset"); v != "" {
		if offset, err = strconv.Atoi(v); err != nil || offset < 0 {
			httpx.WriteError(w, apperr.Invalid("offset", "offset 必須是不小於 0 的整數"))
			return
		}
	}
	q := r.URL.Query()
	scope := q.Get("scope")
	if scope != "" && !searchScopes[scope] {
		httpx.WriteError(w, apperr.Invalid("scope", "scope 必須是 mine、all 或 tfda"))
		return
	}
	var page FoodPage
	switch q.Get("archived") {
	case "", "0":
		page, err = h.Foods.SearchPage(r.Context(), u, q.Get("q"), limit, offset, scope, q.Get("tag"))
	case "1":
		// 已封存的只有我的食品可管理，範圍只能是 mine。
		if scope != "" && scope != "mine" {
			httpx.WriteError(w, apperr.Invalid("scope", "已封存的食品只能查 mine"))
			return
		}
		page, err = h.Foods.ListArchivedPage(r.Context(), u, q.Get("q"), limit, offset)
	default:
		httpx.WriteError(w, apperr.Invalid("archived", "archived 只能是 0 或 1"))
		return
	}
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"foods": page.Foods, "has_more": page.HasMore})
}

func (h *Handler) CreateFood(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	in, err := foodInputOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	f, err := h.Foods.Create(r.Context(), u, in)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, f)
}

// CreateFoodFromComponents 把拆解明細存成組合。
func (h *Handler) CreateFoodFromComponents(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var in FromComponentsInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&in); err != nil {
		httpx.WriteError(w, apperr.Invalid("body", "請求內容格式錯誤"))
		return
	}
	f, err := h.Foods.CreateFromComponents(r.Context(), u, in)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, f)
}

func (h *Handler) GetFood(w http.ResponseWriter, r *http.Request) {
	u, id, ok := userAndID(w, r)
	if !ok {
		return
	}
	f, err := h.Foods.Get(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, f)
}

func (h *Handler) UpdateFood(w http.ResponseWriter, r *http.Request) {
	u, id, ok := userAndID(w, r)
	if !ok {
		return
	}
	in, err := foodInputOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	f, err := h.Foods.Update(r.Context(), u, id, in)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, f)
}

// DeleteFood 刪除沒有被使用的食物。
func (h *Handler) DeleteFood(w http.ResponseWriter, r *http.Request) {
	u, id, ok := userAndID(w, r)
	if !ok {
		return
	}
	if err := h.Foods.Delete(r.Context(), u, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) UnarchiveFood(w http.ResponseWriter, r *http.Request) {
	u, id, ok := userAndID(w, r)
	if !ok {
		return
	}
	if err := h.Foods.Unarchive(r.Context(), u, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) ArchiveFood(w http.ResponseWriter, r *http.Request) {
	u, id, ok := userAndID(w, r)
	if !ok {
		return
	}
	if err := h.Foods.Archive(r.Context(), u, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// FoodUsage 回傳引用此食物的已入帳紀錄數；食物不存在、屬於他人或是衛福部食品回 404。
func (h *Handler) FoodUsage(w http.ResponseWriter, r *http.Request) {
	u, id, ok := userAndID(w, r)
	if !ok {
		return
	}
	n, err := h.Foods.EntriesUsing(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]int{"entries": n})
}

// ReapplyFood 建立 meal_amendment 草稿，讓引用此食物的過去紀錄以目前的食品資料庫重算。
func (h *Handler) ReapplyFood(w http.ResponseWriter, r *http.Request) {
	u, id, ok := userAndID(w, r)
	if !ok {
		return
	}
	var ev events.Event
	err := db.WithUserTx(r.Context(), h.Pool, u, func(tx pgx.Tx) error {
		// ReapplyInput 先確認是自己的食物（衛福部食品回 404）。
		in, err := ReapplyInput(r.Context(), tx, id, time.Now())
		if err != nil {
			return err
		}
		ev, err = h.Events.CreateDraftTx(r.Context(), tx, u, in)
		return err
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, ev)
}

func (h *Handler) ListTargets(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	list, err := h.Targets.List(r.Context(), u)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"targets": list})
}

// targetBound 解碼門檻的 min 或 max：鍵必須存在，值為十進位字串或 null。
func targetBound(raw json.RawMessage, field string) (*decimal.Decimal, error) {
	if len(raw) == 0 {
		return nil, apperr.Invalid(field, field+" 必填，可為字串或 null")
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, apperr.Invalid(field, field+" 必須是十進位字串或 null")
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return nil, apperr.Invalid(field, field+" 必須是數字")
	}
	return &d, nil
}

// SetTarget 設定單一營養素的門檻；min、max 都必須出現，為十進位字串或 null，兩者皆 null 即刪除。
func (h *Handler) SetTarget(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	if err != nil {
		httpx.WriteError(w, apperr.Invalid("body", "請求內容格式錯誤"))
		return
	}
	var body struct {
		Min json.RawMessage `json:"min"`
		Max json.RawMessage `json:"max"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || dec.More() {
		httpx.WriteError(w, apperr.Invalid("body", "請求內容格式錯誤"))
		return
	}
	t := Target{Nutrient: r.PathValue("nutrient")}
	if t.Min, err = targetBound(body.Min, "min"); err == nil {
		t.Max, err = targetBound(body.Max, "max")
	}
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.Targets.Set(r.Context(), u, t); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (h *Handler) ListMeals(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	q := r.URL.Query()
	mq := MealQuery{From: q.Get("from"), To: q.Get("to"), Q: q.Get("q")}
	switch q.Get("include_drafts") {
	case "", "false", "0":
	case "true", "1":
		mq.IncludeDrafts = true
	default:
		httpx.WriteError(w, apperr.Invalid("include_drafts", "include_drafts 必須是 true、false、1 或 0"))
		return
	}
	up, err := upcoming.Parse(q)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	list, err := h.Meals.ListWithUpcoming(r.Context(), u, mq, up)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, list)
}

func (h *Handler) DraftSummary(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	s, err := h.Meals.DraftSummary(r.Context(), u)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s)
}

// Register 掛上飲食路由。
func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("GET /v1/diet/foods", http.HandlerFunc(h.ListFoods))
	authed("POST /v1/diet/foods", http.HandlerFunc(h.CreateFood))
	authed("POST /v1/diet/foods/from-components", http.HandlerFunc(h.CreateFoodFromComponents))
	authed("GET /v1/diet/foods/{id}", http.HandlerFunc(h.GetFood))
	authed("PUT /v1/diet/foods/{id}", http.HandlerFunc(h.UpdateFood))
	authed("DELETE /v1/diet/foods/{id}", http.HandlerFunc(h.DeleteFood))
	authed("POST /v1/diet/foods/{id}/archive", http.HandlerFunc(h.ArchiveFood))
	authed("POST /v1/diet/foods/{id}/unarchive", http.HandlerFunc(h.UnarchiveFood))
	authed("GET /v1/diet/foods/{id}/usage", http.HandlerFunc(h.FoodUsage))
	authed("POST /v1/diet/foods/{id}/reapply", http.HandlerFunc(h.ReapplyFood))
	authed("GET /v1/diet/targets", http.HandlerFunc(h.ListTargets))
	authed("PUT /v1/diet/targets/{nutrient}", http.HandlerFunc(h.SetTarget))
	authed("GET /v1/diet/meals", http.HandlerFunc(h.ListMeals))
	authed("GET /v1/diet/drafts/summary", http.HandlerFunc(h.DraftSummary))
}
