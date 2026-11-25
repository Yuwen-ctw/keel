package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	firebase "firebase.google.com/go/v4"
	fbauth "firebase.google.com/go/v4/auth"
)

// disabledCheckTTL 是「確認帳號未停用」結果的快取時間。
const disabledCheckTTL = 5 * time.Minute

// TokenClient 是驗證所需的 Firebase Admin SDK 子集；*fbauth.Client 滿足它。
type TokenClient interface {
	VerifyIDToken(ctx context.Context, idToken string) (*fbauth.Token, error)
	GetUser(ctx context.Context, uid string) (*fbauth.UserRecord, error)
}

var _ TokenClient = (*fbauth.Client)(nil)

// FirebaseVerifier 以 Firebase ID 權杖驗證身分。
type FirebaseVerifier struct {
	client  TokenClient
	allowed Allowlist
	now     func() time.Time

	mu      sync.Mutex
	checked map[string]time.Time // uid -> 確認未停用的時間
}

func NewFirebaseVerifier(c TokenClient, allowed Allowlist, now func() time.Time) *FirebaseVerifier {
	return &FirebaseVerifier{client: c, allowed: allowed, now: now, checked: map[string]time.Time{}}
}

// NewFirebaseClient 建立 Auth client；設定 FIREBASE_AUTH_EMULATOR_HOST 時 SDK 會自動改連模擬器。
func NewFirebaseClient(ctx context.Context, projectID string) (*fbauth.Client, error) {
	app, err := firebase.NewApp(ctx, &firebase.Config{ProjectID: projectID})
	if err != nil {
		return nil, err
	}
	return app.Auth(ctx)
}

func (v *FirebaseVerifier) Verify(ctx context.Context, bearerToken string) (Identity, error) {
	tok, err := v.client.VerifyIDToken(ctx, bearerToken)
	if err != nil {
		return Identity{}, fmt.Errorf("權杖無效：%w", err)
	}
	id := Identity{Subject: tok.UID}
	id.Email, _ = tok.Claims["email"].(string)
	id.EmailVerified, _ = tok.Claims["email_verified"].(bool)
	if !v.allowed.Allows(id) {
		return Identity{}, ErrNotAllowed
	}
	if err := v.checkNotDisabled(ctx, id.Subject); err != nil {
		return Identity{}, err
	}
	return id, nil
}

func (v *FirebaseVerifier) checkNotDisabled(ctx context.Context, uid string) error {
	now := v.now()
	v.mu.Lock()
	t, ok := v.checked[uid]
	v.mu.Unlock()
	if ok && now.Sub(t) < disabledCheckTTL {
		return nil
	}
	u, err := v.client.GetUser(ctx, uid)
	if fbauth.IsUserNotFound(err) {
		return fmt.Errorf("帳號不存在：%w", err)
	}
	if err != nil {
		// 網路錯誤、5xx 等暫時性失敗：回 503 而非 401，避免前端把使用者登出；失敗不快取
		return fmt.Errorf("%w：%w", ErrUnavailable, err)
	}
	if u.Disabled {
		return errors.New("帳號已停用")
	}
	v.mu.Lock()
	v.checked[uid] = now
	v.mu.Unlock()
	return nil
}
