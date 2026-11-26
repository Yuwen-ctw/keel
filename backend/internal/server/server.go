// Package server 組裝路由與中介層。
package server

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/agent"
	"keel/internal/analytics/metrics"
	"keel/internal/analytics/networth"
	"keel/internal/analytics/nutrition"
	"keel/internal/analytics/pivot"
	"keel/internal/auth"
	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/core/recurring"
	"keel/internal/diet"
	"keel/internal/finance"
	"keel/internal/finance/accounts"
	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/finance/expenses"
	"keel/internal/finance/incomes"
	"keel/internal/finance/investments"
	"keel/internal/finance/prices"
	"keel/internal/finance/reports"
	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
	"keel/internal/platform/ratelimit"
	"keel/internal/platform/version"
	"keel/internal/settingsdraft"
)

// 速率限制（每分鐘）。服務直接面對網際網路、前面沒有 WAF，這些是唯一的濫用防護。
const (
	unauthPerIPPerMinute   = 30  // 未登入與 token 驗證失敗的請求，依用戶端 IP
	anyPerIPPerMinute      = 600 // 所有 /api 請求，依用戶端 IP（NAT 友善的寬鬆上限）
	authedPerUserPerMinute = 120 // 已登入請求，依使用者
	heavyPerUserPerMinute  = 10  // 對話送出與上傳，依使用者
)

// heavyPatterns 是會觸發模型或寫入檔案的昂貴路由，另有較嚴格的每人限制。
const uploadPattern = "POST /v1/attachments"

var heavyPatterns = map[string]bool{
	"POST /v1/conversations/{id}/messages": true,
	uploadPattern:                          true,
}

// Router 以單一 ServeMux 註冊路由；後續任務透過 Public／Authed 掛上自己的路由。
type Router struct {
	mux     *http.ServeMux
	auth    func(http.Handler) http.Handler
	ip      *ratelimit.Limiter // 嚴格：未登入與驗證失敗，每 IP
	ipLoose *ratelimit.Limiter // 寬鬆：所有 /api 請求，每 IP
	user    *ratelimit.Limiter // 已登入：每使用者
	heavy   *ratelimit.Limiter // 對話送出與上傳：每使用者

	heavyRegistered map[string]bool // 已註冊的昂貴路由，用來在啟動時檢查 heavyPatterns 沒有漏掛
}

func NewRouter(pool *pgxpool.Pool, v auth.Verifier) *Router {
	return &Router{
		mux:             http.NewServeMux(),
		auth:            auth.Middleware(v, pool),
		ip:              ratelimit.New(unauthPerIPPerMinute, time.Minute, time.Now).Named("ip").EvictWhenFull(),
		ipLoose:         ratelimit.New(anyPerIPPerMinute, time.Minute, time.Now).Named("ip_loose").EvictWhenFull(),
		user:            ratelimit.New(authedPerUserPerMinute, time.Minute, time.Now).Named("user"),
		heavy:           ratelimit.New(heavyPerUserPerMinute, time.Minute, time.Now).Named("heavy"),
		heavyRegistered: map[string]bool{},
	}
}

// Public 註冊免驗證的路由。
func (r *Router) Public(pattern string, h http.Handler) { r.mux.Handle(pattern, h) }

// Authed 註冊需要驗證的路由。
func (r *Router) Authed(pattern string, h http.Handler) {
	if heavyPatterns[pattern] {
		h = r.limitUser(r.heavy, h)
		r.heavyRegistered[pattern] = true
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

// limitIP 依用戶端 IP 計數，套在驗證之前；/healthz 不受限。
//   - 所有 /api 請求先計入寬鬆的每 IP 上限（600/min，NAT 友善）。
//   - 沒帶 Authorization 的請求，以及 token 驗證失敗（驗證中介層回 401）或帳號不在允許名單（回 403）的請求，另計入嚴格的每 IP 30/min。
//     沒帶 token 時在進入前就檢查；帶 token 時要驗證過才知道是否有效，所以驗證失敗那一刻才扣額度，
//     額度已用完則改回 429。有效 token 不受嚴格額度影響，只受每人限制。
func (r *Router) limitIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/healthz" {
			next.ServeHTTP(w, req)
			return
		}
		ip := ratelimit.ClientIP(req)
		if allowed, retry := r.ipLoose.Allow(ip); !allowed {
			tooMany(w, retry)
			return
		}
		if req.Header.Get("Authorization") == "" {
			if allowed, retry := r.ip.Allow(ip); !allowed {
				tooMany(w, retry)
				return
			}
			next.ServeHTTP(w, req)
			return
		}
		next.ServeHTTP(&authFailGuard{ResponseWriter: w, strict: r.ip, ip: ip}, req)
	})
}

// authFailGuard 攔截驗證失敗的 401 與不在名單的 403：從嚴格的每 IP 額度扣一次，額度用完就改回 429。
type authFailGuard struct {
	http.ResponseWriter
	strict  *ratelimit.Limiter
	ip      string
	swallow bool
}

func (g *authFailGuard) WriteHeader(code int) {
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		if allowed, retry := g.strict.Allow(g.ip); !allowed {
			g.Header().Del("Content-Length")
			tooMany(g.ResponseWriter, retry)
			g.swallow = true
			return
		}
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *authFailGuard) Write(b []byte) (int, error) {
	if g.swallow {
		return len(b), nil
	}
	return g.ResponseWriter.Write(b)
}

// Unwrap 讓 http.NewResponseController 找得到底層的 Flusher（SSE 需要）。
func (g *authFailGuard) Unwrap() http.ResponseWriter { return g.ResponseWriter }

// tooMany 回 429，Retry-After 為無條件進位的整數秒。
func tooMany(w http.ResponseWriter, retry time.Duration) {
	secs := int(math.Ceil(retry.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	httpx.WriteError(w, apperr.RateLimited())
}

// Handler 回傳完整的 handler：存取日誌在最外層（IP 限速與驗證失敗轉成的 429 也會記錄），再依 IP 限速；未匹配的路徑或方法回 JSON 404。
func (r *Router) Handler() http.Handler {
	return httpx.Logging(r.limitIP(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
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
	blob       blob.Store
	agent      *agent.Service
	authConfig *auth.Config
	modelNames []string
}

// WithBlob 指定附件的檔案儲存；未指定時不掛附件路由。
func WithBlob(b blob.Store) Option { return func(o *options) { o.blob = b } }

// WithAgent 指定 AI 代理服務；未指定或沒有模型時，對話端點回「AI 服務未設定」。
func WithAgent(a *agent.Service) Option { return func(o *options) { o.agent = a } }

// WithModelNames 指定可選的模型名稱（第一個為預設）；未指定時用 agent.ModelNamesFromEnv 的預設值。
func WithModelNames(names []string) Option { return func(o *options) { o.modelNames = names } }

// WithAuthConfig 指定前端用的公開驗證設定；有設定時掛上免驗證的 GET /v1/auth/config。
func WithAuthConfig(c auth.Config) Option { return func(o *options) { o.authConfig = &c } }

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
	if o.authConfig != nil {
		r.Public("GET /v1/auth/config", auth.ConfigHandler(*o.authConfig))
	}
	// 版本資訊免登入：設定頁用來比對畫面與伺服器是否同一版。
	r.Public("GET /v1/version", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, version.Info())
	}))
	r.Authed("GET /v1/ping", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		p, _ := auth.FromContext(req.Context())
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"user_id": p.UserID.String()})
	}))
	(&categories.Handler{Svc: &categories.Service{Pool: pool}}).Register(r.Authed)
	(&accounts.Handler{Svc: &accounts.Service{Pool: pool}}).Register(r.Authed)
	modelNames := o.modelNames
	if len(modelNames) == 0 {
		modelNames = agent.ModelNamesFromEnv(func(string) string { return "" })
	}
	(&chat.Handler{Svc: &chat.Service{Pool: pool}, ModelNames: func() []string { return modelNames }}).Register(r.Authed)
	(&agent.Handler{Svc: o.agent}).Register(r.Authed)
	if o.blob != nil {
		(&chat.AttachmentHandler{Svc: &chat.AttachmentService{Pool: pool, Blob: o.blob}}).Register(r.Authed)
	}
	(&investments.Handler{Svc: &investments.Service{Pool: pool}}).Register(r.Authed)
	(&budgetrules.Handler{Svc: &budgetrules.Service{Pool: pool}}).Register(r.Authed)
	(&prices.Handler{Svc: &prices.Service{Pool: pool}}).Register(r.Authed)
	evSvc := &events.Service{Pool: pool, Modules: EventModules(pool)}
	(&events.Handler{Svc: evSvc}).Register(r.Authed)
	(&diet.Handler{Pool: pool, Foods: &diet.FoodService{Pool: pool}, Targets: &diet.TargetService{Pool: pool},
		Meals: &diet.MealService{Pool: pool}, Events: evSvc}).Register(r.Authed)
	(&nutrition.Handler{Svc: &nutrition.Service{Pool: pool}}).Register(r.Authed)
	(&recurring.Handler{Svc: &recurring.Service{Pool: pool, Events: evSvc}}).Register(r.Authed)
	(&reports.Handler{Svc: &reports.Service{Pool: pool}}).Register(r.Authed)
	(&expenses.Handler{Svc: &expenses.Service{Pool: pool}}).Register(r.Authed)
	(&incomes.Handler{Svc: &incomes.Service{Pool: pool}}).Register(r.Authed)
	(&metrics.Handler{Svc: &metrics.Service{Pool: pool}}).Register(r.Authed)
	(&pivot.Handler{Svc: &pivot.Service{Pool: pool}}).Register(r.Authed)
	(&networth.Handler{Svc: &networth.Service{Pool: pool, Valuer: &reports.Service{Pool: pool}}}).Register(r.Authed)
	// 路由樣式改動時，嚴格限制若悄悄失效會是安全漏洞：啟動即失敗。
	for p := range heavyPatterns {
		if p == uploadPattern && o.blob == nil {
			continue // 未設定儲存時不掛附件路由
		}
		if !r.heavyRegistered[p] {
			panic("server: 昂貴路由未註冊，限速不會生效: " + p)
		}
	}
	return r.Handler()
}

// Flush 讓 SSE 串流經過本包裝層後仍能送出（內層的日誌包裝以 http.Flusher 斷言找 Flush）。
func (g *authFailGuard) Flush() { _ = http.NewResponseController(g.ResponseWriter).Flush() }

// EventModules 是掛進事件生命週期的業務模組：財務明細、分析層的快照修正、設定變更與飲食紀錄。
func EventModules(pool *pgxpool.Pool) []events.Module {
	return []events.Module{
		finance.Module{},
		networth.RevisionModule{Valuer: &reports.Service{Pool: pool}},
		settingsdraft.Module{Categories: &categories.Service{Pool: pool}, BudgetRules: &budgetrules.Service{Pool: pool}},
		diet.Module{},
	}
}
