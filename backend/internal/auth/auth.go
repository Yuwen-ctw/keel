// Package auth 負責驗證 bearer token 並把使用者身分放進 context。
package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

type Principal struct {
	UserID uuid.UUID
}

type ctxKey struct{}

func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// Verifier 驗證 bearer token 並回傳身分主體（subject）。
type Verifier interface {
	Verify(ctx context.Context, bearerToken string) (subject string, err error)
}

func Middleware(v Verifier, pool *pgxpool.Pool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || token == "" {
				httpx.WriteError(w, apperr.Unauthorized())
				return
			}
			subject, err := v.Verify(r.Context(), token)
			if err != nil {
				httpx.WriteError(w, apperr.Unauthorized())
				return
			}
			var id uuid.UUID
			if err := pool.QueryRow(r.Context(), `SELECT core.ensure_user($1)`, subject).Scan(&id); err != nil {
				httpx.WriteError(w, err)
				return
			}
			ctx := context.WithValue(r.Context(), ctxKey{}, Principal{UserID: id})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
