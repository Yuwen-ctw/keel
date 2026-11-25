// Package authtest 提供只給測試用的驗證器，正式程式不可使用。
package authtest

import (
	"context"
	"errors"
	"strings"

	"keel/internal/auth"
)

// Verifier 接受 "test:<subject>"（通過）與 "test-denied:<subject>"（回 auth.ErrNotAllowed）、
// "test-unavailable:<subject>"（回 auth.ErrUnavailable）。
type Verifier struct{}

func (Verifier) Verify(_ context.Context, token string) (auth.Identity, error) {
	if s, ok := strings.CutPrefix(token, "test:"); ok && s != "" {
		return auth.Identity{Subject: s, Email: s + "@example.com", EmailVerified: true}, nil
	}
	if s, ok := strings.CutPrefix(token, "test-denied:"); ok && s != "" {
		return auth.Identity{}, auth.ErrNotAllowed
	}
	if s, ok := strings.CutPrefix(token, "test-unavailable:"); ok && s != "" {
		return auth.Identity{}, auth.ErrUnavailable
	}
	return auth.Identity{}, errors.New("無效的測試權杖")
}
