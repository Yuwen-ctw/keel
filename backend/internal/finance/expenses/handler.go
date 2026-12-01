package expenses

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
	"keel/internal/platform/upcoming"
)

// Handler 提供消費紀錄的 HTTP 端點。
type Handler struct{ Svc *Service }

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, apperr.Unauthorized())
		return
	}
	v := r.URL.Query()
	q := Query{From: v.Get("from"), To: v.Get("to"), Q: v.Get("q")}
	if s := v.Get("category_ids"); s != "" {
		for _, part := range strings.Split(s, ",") {
			id, err := uuid.Parse(strings.TrimSpace(part))
			if err != nil {
				httpx.WriteError(w, apperr.Invalid("category_ids", "category_ids 必須是以逗號分隔的 uuid"))
				return
			}
			q.CategoryIDs = append(q.CategoryIDs, id)
		}
	}
	switch v.Get("direct") {
	case "", "false":
	case "true":
		q.Direct = true
	default:
		httpx.WriteError(w, apperr.Invalid("direct", "direct 必須是 true 或 false"))
		return
	}
	if s := v.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 || n > maxLimit {
			httpx.WriteError(w, apperr.Invalid("limit", "limit 必須介於 1 到 500"))
			return
		}
		q.Limit = n
	}
	q.Sort = v.Get("sort")
	if s := v.Get("before"); s != "" {
		var err error
		if q.Sort == "amount" {
			q.BeforeAmount, err = ParseAmountCursor(s)
		} else {
			q.Before, err = ParseCursor(s)
		}
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
	}
	up, err := upcoming.Parse(v)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	q.Upcoming = up
	res, err := h.Svc.List(r.Context(), p.UserID, q)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) Register(authed func(pattern string, handler http.Handler)) {
	authed("GET /v1/expenses", http.HandlerFunc(h.List))
}
