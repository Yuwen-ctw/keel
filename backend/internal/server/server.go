// Package server 組裝路由與中介層。
package server

import (
	"math"
	"net/http"
	"strconv"
	"time"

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
	"keel/internal/platform/ratelimit"
)

// 速率限制（每分鐘）。服務直接面對網際網路、前面沒有 WAF，這些是唯一的濫用防護。
const (
	unauthPerIPPerMinute   = 30  // 驗證之前的所有 /api 請求，依用戶端 IP
	authedPerUserPerMinute = 120 // 已登入請求，依使用者
	heavyPerUserPerMinute  = 10  // 對話送出與上傳，依使用者
)

// heavyPatterns 是會觸發模型或寫入檔案的昂貴路由，另有較嚴格的每人限制。
var heavyPatterns = map[string]bool{
	"POST /v1/conversations/{id}/messages": true,
	"POST /v1/attachments":                 true,
}

// Router 以單一 ServeMux 註冊路由；後續任務透過 Public／Authed 掛上自己的路由。
type Router struct {
	mux   *http.ServeMux
	auth  func(http.Handler) http.Handler
	ip    *ratelimit.Limiter // 未登入：每 IP
	user  *ratelimit.Limiter // 已登入：每使用者
	heavy *ratelimit.Limiter // 對話送出與上傳：每使用者
}

func NewRouter(pool *pgxpool.Pool, v auth.Verifier) *Router {
	return &Router{
		mux:   http.NewServeMux(),
		auth:  auth.Middleware(v, pool),
		ip:    ratelimit.New(unauthPerIPPerMinute, time.Minute, time.Now),
		user:  ratelimit.New(authedPerUserPerMinute, time.Minute, time.Now),
		heavy: ratelimit.New(heavyPerUserPerMinute, time.Minute, time.Now),
	}
}

// Public 註冊免驗證的路由。
func (r *Router) Public(pattern string, h http.Handler) { r.mux.Handle(pattern, h) }

// Authed 註冊需要驗證的路由。
func (r *Router) Authed(pattern string, h http.Handler) {
	if heavyPatterns[pattern] {
		h = r.limitUser(r.heavy, h)
	}
	r.mux.Handle(pattern, r.auth(r.limitUser(r.user, h)))
}

// limitUser 依已驗證的使用者計數；必須放在驗證之後。
func (r *Router) limitUser(l *ratelimit.Limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if p, ok := auth.FromContext(req.Context()); ok {
			if allowed, retry := l.Allow(p.UserID.String()); !allowed {
				tooMany(w, retry)
				return
			}
		}
		next.ServeHTTP(w, req)
	})
}

// limitIP 依用戶端 IP 計數，套在驗證之前，只計沒帶 Authorization 的（未登入）請求；/healthz 不受限。
// 帶 token 的請求改由驗證後的每人限制管：同一個 NAT 後的已登入使用者不該共用每 IP 30 次。
func (r *Router) limitIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/healthz" && req.Header.Get("Authorization") == "" {
			if allowed, retry := r.ip.Allow(ratelimit.ClientIP(req)); !allowed {
				tooMany(w, retry)
				return
			}
		}
		next.ServeHTTP(w, req)
	})
}

// tooMany 回 429，Retry-After 為無條件進位的整數秒。
func tooMany(w http.ResponseWriter, retry time.Duration) {
	secs := int(math.Ceil(retry.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	httpx.WriteError(w, apperr.RateLimited())
}

// Handler 回傳完整的 handler：先依 IP 限速（僅未登入請求），再套用存取日誌；未匹配的路徑或方法回 JSON 404。
func (r *Router) Handler() http.Handler {
	return r.limitIP(httpx.Logging(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if _, pattern := r.mux.Handler(req); pattern == "" {
			httpx.WriteError(w, apperr.NotFound("找不到此路徑"))
			return
		}
		r.mux.ServeHTTP(w, req)
	})))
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
