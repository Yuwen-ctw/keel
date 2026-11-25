// Package auth 負責驗證 bearer token 並把使用者身分放進 context。
package auth

import (
	"context"
	"errors"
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

// Identity 是驗證通過的身分資訊。
type Identity struct {
	Subject       string
	Email         string
	EmailVerified bool
}

// ErrNotAllowed 表示權杖有效但帳號不在允許名單內；中介層回 403。
var ErrNotAllowed = errors.New("帳號不在允許名單內")

// ErrUnavailable 表示暫時無法向身分服務確認帳號（網路錯誤、5xx）；中介層回 503，前端不會因此登出。
var ErrUnavailable = errors.New("身分服務暫時無法使用")

// Verifier 驗證 bearer token 並回傳身分資訊；帳號不在名單內時回 ErrNotAllowed。
type Verifier interface {
	Verify(ctx context.Context, bearerToken string) (Identity, error)
}

func Middleware(v Verifier, pool *pgxpool.Pool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || token == "" {
				httpx.WriteError(w, apperr.Unauthorized())
				return
			}
			ident, err := v.Verify(r.Context(), token)
			if errors.Is(err, ErrNotAllowed) {
				httpx.WriteError(w, apperr.Forbidden())
				return
			}
			if errors.Is(err, ErrUnavailable) {
				httpx.WriteError(w, apperr.Unavailable())
				return
			}
			if err != nil {
				httpx.WriteError(w, apperr.Unauthorized())
				return
			}
			var id uuid.UUID
			if err := pool.QueryRow(r.Context(), `SELECT core.ensure_user($1)`, ident.Subject).Scan(&id); err != nil {
				httpx.WriteError(w, err)
				return
			}
			ctx := context.WithValue(r.Context(), ctxKey{}, Principal{UserID: id})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
