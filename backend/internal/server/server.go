// Package server 組裝路由與中介層。
package server

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/agent"
	"keel/internal/auth"
	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/core/recurring"
	"keel/internal/finance"
	"keel/internal/finance/accounts"
	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/finance/investments"
	"keel/internal/finance/metrics"
	"keel/internal/finance/reports"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

// Router 以單一 ServeMux 註冊路由；後續任務透過 Public／Authed 掛上自己的路由。
type Router struct {
	mux  *http.ServeMux
	auth func(http.Handler) http.Handler
}

func NewRouter(pool *pgxpool.Pool, v auth.Verifier) *Router {
	return &Router{mux: http.NewServeMux(), auth: auth.Middleware(v, pool)}
}

// Public 註冊免驗證的路由。
func (r *Router) Public(pattern string, h http.Handler) { r.mux.Handle(pattern, h) }

// Authed 註冊需要驗證的路由。
func (r *Router) Authed(pattern string, h http.Handler) { r.mux.Handle(pattern, r.auth(h)) }

// Handler 回傳完整的 handler：未匹配的路徑或方法回 JSON 404，並套用存取日誌。
func (r *Router) Handler() http.Handler {
	return httpx.Logging(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if _, pattern := r.mux.Handler(req); pattern == "" {
			httpx.WriteError(w, apperr.NotFound("找不到此路徑"))
			return
		}
		r.mux.ServeHTTP(w, req)
	}))
}

// Option 調整 New 組裝的相依物件。
type Option func(*options)

type options struct {
	blob  blob.Store
	agent *agent.Service
}

// WithBlob 指定附件的檔案儲存；未指定時不掛附件路由。
func WithBlob(b blob.Store) Option { return func(o *options) { o.blob = b } }

// WithAgent 指定 AI 代理服務；未指定或沒有模型時，對話端點回「AI 服務未設定」。
func WithAgent(a *agent.Service) Option { return func(o *options) { o.agent = a } }

// New 建立 HTTP handler：/healthz 免驗證，/v1/ 底下全部需要驗證。
func New(pool *pgxpool.Pool, v auth.Verifier, opts ...Option) http.Handler {
	var o options
	for _, f := range opts {
		f(&o)
	}
	r := NewRouter(pool, v)
	r.Public("GET /healthz", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	r.Authed("GET /v1/ping", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		p, _ := auth.FromContext(req.Context())
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"user_id": p.UserID.String()})
	}))
	(&categories.Handler{Svc: &categories.Service{Pool: pool}}).Register(r.Authed)
	(&accounts.Handler{Svc: &accounts.Service{Pool: pool}}).Register(r.Authed)
	(&chat.Handler{Svc: &chat.Service{Pool: pool}}).Register(r.Authed)
	(&agent.Handler{Svc: o.agent}).Register(r.Authed)
	if o.blob != nil {
		(&chat.AttachmentHandler{Svc: &chat.AttachmentService{Pool: pool, Blob: o.blob}}).Register(r.Authed)
	}
	(&investments.Handler{Svc: &investments.Service{Pool: pool}}).Register(r.Authed)
	(&budgetrules.Handler{Svc: &budgetrules.Service{Pool: pool}}).Register(r.Authed)
	evSvc := &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}}
	(&events.Handler{Svc: evSvc}).Register(r.Authed)
	(&recurring.Handler{Svc: &recurring.Service{Pool: pool, Events: evSvc}}).Register(r.Authed)
	(&reports.Handler{Svc: &reports.Service{Pool: pool}}).Register(r.Authed)
	(&metrics.Handler{Svc: &metrics.Service{Pool: pool}}).Register(r.Authed)
	return r.Handler()
}
