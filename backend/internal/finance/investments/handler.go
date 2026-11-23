package investments

import (
	"net/http"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Handler 提供投資標的的 HTTP 端點。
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
		Symbol     string `json:"symbol"`
		Market     string `json:"market"`
		Currency   string `json:"currency"`
		AssetClass string `json:"asset_class"`
		Name       string `json:"name"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	i, err := h.Svc.Create(r.Context(), u, Instrument{Symbol: body.Symbol, Market: body.Market, Currency: body.Currency, AssetClass: body.AssetClass, Name: body.Name})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, i)
}

// Patch 只接受 name、asset_class、status；其他欄位（含 symbol、market、currency）會被拒絕。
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
		Name       *string `json:"name"`
		AssetClass *string `json:"asset_class"`
		Status     *string `json:"status"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	i, err := h.Svc.Update(r.Context(), u, id, body.Name, body.AssetClass, body.Status)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, i)
}

// Register 掛上投資標的與投資總覽路由。
func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("GET /v1/instruments", http.HandlerFunc(h.List))
	authed("GET /v1/instruments/{id}", http.HandlerFunc(h.Get))
	authed("POST /v1/instruments", http.HandlerFunc(h.Create))
	authed("PATCH /v1/instruments/{id}", http.HandlerFunc(h.Patch))
	authed("GET /v1/investments/summary", http.HandlerFunc(h.Summary))
	authed("GET /v1/investments/holdings", http.HandlerFunc(h.Holdings))
	authed("GET /v1/investments/trades", http.HandlerFunc(h.Trades))
}

// Summary 回傳投資總覽；as_of 必填（YYYY-MM-DD）。
func (h *Handler) Summary(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.Svc.Summary(r.Context(), u, r.URL.Query().Get("as_of"))
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

// Holdings 回傳持股明細；as_of 必填（YYYY-MM-DD）。
func (h *Handler) Holdings(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	holdings := h.Svc.Holdings
	if r.URL.Query().Get("include_closed") == "1" {
		holdings = h.Svc.HoldingsIncludingClosed
	}
	res, err := holdings(r.Context(), u, r.URL.Query().Get("as_of"))
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

// Trades 列出某標的的交易；instrument_id 必填。
func (h *Handler) Trades(w http.ResponseWriter, r *http.Request) {
	u, err := uid(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := uuid.Parse(r.URL.Query().Get("instrument_id"))
	if err != nil {
		httpx.WriteError(w, apperr.Invalid("instrument_id", "標的 ID 格式不正確"))
		return
	}
	items, err := h.Svc.Trades(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteList(w, items, "")
}
