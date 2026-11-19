package auth

import (
	"context"
	"errors"
	"strings"
)

// DevVerifier 只供本機開發：接受 "dev:<subject>"。
type DevVerifier struct{}

func (DevVerifier) Verify(_ context.Context, token string) (string, error) {
	subject, ok := strings.CutPrefix(token, "dev:")
	if !ok || subject == "" {
		return "", errors.New("invalid dev token")
	}
	return subject, nil
}
