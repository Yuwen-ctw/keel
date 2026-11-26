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

// userCheckTTL 是帳號狀態（未停用、撤銷時間）查詢結果的快取時間。
const userCheckTTL = 5 * time.Minute

// googleProvider 是唯一接受的登入方式（firebase.sign_in_provider）。
const googleProvider = "google.com"

// TokenClient 是驗證所需的 Firebase Admin SDK 子集；*fbauth.Client 滿足它。
type TokenClient interface {
	VerifyIDToken(ctx context.Context, idToken string) (*fbauth.Token, error)
	GetUser(ctx context.Context, uid string) (*fbauth.UserRecord, error)
}

var _ TokenClient = (*fbauth.Client)(nil)

// userCheck 是一次 GetUser 的快取結果：帳號未停用，以及當時的撤銷時間。
type userCheck struct {
	at               time.Time
	validAfterMillis int64
}

// FirebaseVerifier 以 Firebase ID 權杖驗證身分。
type FirebaseVerifier struct {
	client  TokenClient
	allowed Allowlist
	now     func() time.Time

	mu      sync.Mutex
	checked map[string]userCheck // uid -> 確認未停用的時間與撤銷時間
}

func NewFirebaseVerifier(c TokenClient, allowed Allowlist, now func() time.Time) *FirebaseVerifier {
	return &FirebaseVerifier{client: c, allowed: allowed, now: now, checked: map[string]userCheck{}}
}

// NewFirebaseClient 建立 Auth client；設定 FIREBASE_AUTH_EMULATOR_HOST 時 SDK 會自動改連模擬器。
func NewFirebaseClient(ctx context.Context, projectID string) (*fbauth.Client, error) {
	app, err := firebase.NewApp(ctx, &firebase.Config{ProjectID: projectID})
	if err != nil {
		return nil, err
	}
	return app.Auth(ctx)
}

// Verify 驗證權杖：只接受以 Google 登入、不屬於任何 tenant 的權杖，email 須在允許名單內，
// 帳號未停用，且登入時間（auth_time）不早於帳號的撤銷時間。
func (v *FirebaseVerifier) Verify(ctx context.Context, bearerToken string) (Identity, error) {
	tok, err := v.client.VerifyIDToken(ctx, bearerToken)
	if err != nil {
		return Identity{}, fmt.Errorf("權杖無效：%w", err)
	}
	if tok.Firebase.Tenant != "" {
		return Identity{}, errors.New("權杖無效：不接受 tenant 權杖")
	}
	if tok.Firebase.SignInProvider != googleProvider {
		return Identity{}, fmt.Errorf("權杖無效：只接受 Google 登入，此權杖為 %q", tok.Firebase.SignInProvider)
	}
	id := Identity{Subject: tok.UID}
	id.Email, _ = tok.Claims["email"].(string)
	id.EmailVerified, _ = tok.Claims["email_verified"].(bool)
	if !v.allowed.Allows(id) {
		return Identity{}, ErrNotAllowed
	}
	uc, err := v.checkUser(ctx, id.Subject)
	if err != nil {
		return Identity{}, err
	}
	// TokensValidAfterMillis 以秒為單位記錄，與 auth_time（秒）同一秒視為撤銷後登入
	if tok.AuthTime*1000 < uc.validAfterMillis {
		return Identity{}, errors.New("權杖已撤銷：登入時間早於撤銷時間，請重新登入")
	}
	return id, nil
}

// checkUser 確認帳號存在且未停用，回傳帳號的撤銷時間；成功結果快取 userCheckTTL。
func (v *FirebaseVerifier) checkUser(ctx context.Context, uid string) (userCheck, error) {
	now := v.now()
	v.mu.Lock()
	c, ok := v.checked[uid]
	v.mu.Unlock()
	if ok && now.Sub(c.at) < userCheckTTL {
		return c, nil
	}
	u, err := v.client.GetUser(ctx, uid)
	if fbauth.IsUserNotFound(err) {
		return userCheck{}, fmt.Errorf("帳號不存在：%w", err)
	}
	if err != nil {
		// 網路錯誤、5xx 等暫時性失敗：回 503 而非 401，避免前端把使用者登出；失敗不快取
		return userCheck{}, fmt.Errorf("%w：%w", ErrUnavailable, err)
	}
	if u.Disabled {
		return userCheck{}, errors.New("帳號已停用")
	}
	c = userCheck{at: now, validAfterMillis: u.TokensValidAfterMillis}
	v.mu.Lock()
	v.checked[uid] = c
	v.mu.Unlock()
	return c, nil
}
