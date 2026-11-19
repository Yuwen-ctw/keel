// Package server 組裝路由與中介層。
package server

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/auth"
	"keel/internal/platform/httpx"
)

// New 建立 HTTP handler：/healthz 免驗證，/v1/ 底下全部需要驗證。
func New(pool *pgxpool.Pool, v auth.Verifier) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	api := http.NewServeMux()
	api.HandleFunc("GET /v1/ping", func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.FromContext(r.Context())
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"user_id": p.UserID.String()})
	})
	mux.Handle("/v1/", auth.Middleware(v, pool)(api))

	return httpx.Logging(mux)
}
