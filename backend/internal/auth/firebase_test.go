package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	fbauth "firebase.google.com/go/v4/auth"
)

type fakeClient struct {
	token    *fbauth.Token
	verr     error
	disabled bool
	// validAfterMillis 對應 UserRecord.TokensValidAfterMillis（撤銷時間）
	validAfterMillis int64
	getUsers         int
	// getUser 不為 nil 時改由它回應 GetUser（模擬查詢失敗）
	getUser func(ctx context.Context, uid string) (*fbauth.UserRecord, error)
}

func (f *fakeClient) VerifyIDToken(ctx context.Context, idToken string) (*fbauth.Token, error) {
	return f.token, f.verr
}

func (f *fakeClient) GetUser(ctx context.Context, uid string) (*fbauth.UserRecord, error) {
	f.getUsers++
	if f.getUser != nil {
		return f.getUser(ctx, uid)
	}
	return &fbauth.UserRecord{UserInfo: &fbauth.UserInfo{UID: uid}, Disabled: f.disabled, TokensValidAfterMillis: f.validAfterMillis}, nil
}

func tokenFor(email string, verified bool) *fbauth.Token {
	return &fbauth.Token{
		UID:      "uid1",
		AuthTime: 1_000_000,
		Firebase: fbauth.FirebaseInfo{SignInProvider: "google.com"},
		Claims:   map[string]any{"email": email, "email_verified": verified},
	}
}

func mustAllow(t *testing.T) Allowlist {
	t.Helper()
	a, err := ParseAllowlist("me@gmail.com")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestFirebaseVerifier_ReturnsIdentity(t *testing.T) {
	f := &fakeClient{token: tokenFor("me@gmail.com", true)}
	v := NewFirebaseVerifier(f, mustAllow(t), time.Now)
	id, err := v.Verify(context.Background(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	want := Identity{Subject: "uid1", Email: "me@gmail.com", EmailVerified: true}
	if id != want {
		t.Fatalf("id = %+v", id)
	}
}

func TestFirebaseVerifier_InvalidTokenIsNotErrNotAllowed(t *testing.T) {
	f := &fakeClient{verr: errors.New("bad token")}
	v := NewFirebaseVerifier(f, mustAllow(t), time.Now)
	_, err := v.Verify(context.Background(), "tok")
	if err == nil || errors.Is(err, ErrNotAllowed) {
		t.Fatalf("err = %v", err)
	}
	if f.getUsers != 0 {
		t.Fatalf("getUsers = %d", f.getUsers)
	}
}

func TestFirebaseVerifier_NotAllowedSkipsUserLookup(t *testing.T) {
	f := &fakeClient{token: tokenFor("other@gmail.com", true)}
	v := NewFirebaseVerifier(f, mustAllow(t), time.Now)
	_, err := v.Verify(context.Background(), "tok")
	if !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("err = %v", err)
	}
	if f.getUsers != 0 {
		t.Fatalf("getUsers = %d", f.getUsers)
	}
}

func TestFirebaseVerifier_DisabledUserRejected(t *testing.T) {
	f := &fakeClient{token: tokenFor("me@gmail.com", true), disabled: true}
	v := NewFirebaseVerifier(f, mustAllow(t), time.Now)
	_, err := v.Verify(context.Background(), "tok")
	if err == nil || errors.Is(err, ErrNotAllowed) {
		t.Fatalf("err = %v", err)
	}
	// 停用結果不快取：再驗一次仍會查詢。
	_, _ = v.Verify(context.Background(), "tok")
	if f.getUsers != 2 {
		t.Fatalf("getUsers = %d, want 2", f.getUsers)
	}
}

func TestFirebaseVerifier_CachesDisabledCheckFor5Minutes(t *testing.T) {
	f := &fakeClient{token: tokenFor("me@gmail.com", true)}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	v := NewFirebaseVerifier(f, mustAllow(t), func() time.Time { return now })
	ctx := context.Background()
	if _, err := v.Verify(ctx, "tok"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(4*time.Minute + 59*time.Second)
	if _, err := v.Verify(ctx, "tok"); err != nil {
		t.Fatal(err)
	}
	if f.getUsers != 1 {
		t.Fatalf("getUsers = %d, want 1", f.getUsers)
	}
	now = now.Add(2 * time.Second) // 距首次 5m01s
	if _, err := v.Verify(ctx, "tok"); err != nil {
		t.Fatal(err)
	}
	if f.getUsers != 2 {
		t.Fatalf("getUsers = %d, want 2", f.getUsers)
	}
}

func TestFirebaseVerifier_GetUserTransientErrorIsUnavailable(t *testing.T) {
	f := &fakeClient{token: tokenFor("me@gmail.com", true)}
	f.getUser = func(context.Context, string) (*fbauth.UserRecord, error) {
		return nil, errors.New("dial tcp: connection refused")
	}
	v := NewFirebaseVerifier(f, mustAllow(t), time.Now)
	_, err := v.Verify(context.Background(), "tok")
	if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotAllowed) {
		t.Fatalf("err = %v", err)
	}
	// 失敗不快取：再驗一次仍會查詢。
	_, _ = v.Verify(context.Background(), "tok")
	if f.getUsers != 2 {
		t.Fatalf("getUsers = %d, want 2", f.getUsers)
	}
}

func TestFirebaseVerifier_UserNotFoundIsNotUnavailable(t *testing.T) {
	// 以假的模擬器端點產生 SDK 真正的「使用者不存在」錯誤
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	t.Setenv("FIREBASE_AUTH_EMULATOR_HOST", strings.TrimPrefix(srv.URL, "http://"))
	real, err := NewFirebaseClient(context.Background(), "demo-test")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeClient{token: tokenFor("me@gmail.com", true), getUser: real.GetUser}
	v := NewFirebaseVerifier(f, mustAllow(t), time.Now)
	_, err = v.Verify(context.Background(), "tok")
	if err == nil || errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotAllowed) {
		t.Fatalf("err = %v", err)
	}
}

func TestFirebaseVerifier_RejectsNonGoogleProvider(t *testing.T) {
	for _, provider := range []string{"password", "anonymous", "custom", "phone", "github.com", ""} {
		tok := tokenFor("me@gmail.com", true)
		tok.Firebase.SignInProvider = provider
		f := &fakeClient{token: tok}
		v := NewFirebaseVerifier(f, mustAllow(t), time.Now)
		_, err := v.Verify(context.Background(), "tok")
		if err == nil || errors.Is(err, ErrNotAllowed) || errors.Is(err, ErrUnavailable) {
			t.Fatalf("provider %q: err = %v", provider, err)
		}
		if f.getUsers != 0 {
			t.Fatalf("provider %q: getUsers = %d", provider, f.getUsers)
		}
	}
}

func TestFirebaseVerifier_RejectsTenantToken(t *testing.T) {
	tok := tokenFor("me@gmail.com", true)
	tok.Firebase.Tenant = "tenant-1"
	f := &fakeClient{token: tok}
	v := NewFirebaseVerifier(f, mustAllow(t), time.Now)
	_, err := v.Verify(context.Background(), "tok")
	if err == nil || errors.Is(err, ErrNotAllowed) || errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if f.getUsers != 0 {
		t.Fatalf("getUsers = %d", f.getUsers)
	}
}

func TestFirebaseVerifier_RejectsTokenAuthenticatedBeforeRevocation(t *testing.T) {
	// auth_time = 1_000_000 秒，撤銷時間晚 1 秒
	f := &fakeClient{token: tokenFor("me@gmail.com", true), validAfterMillis: 1_000_001_000}
	v := NewFirebaseVerifier(f, mustAllow(t), time.Now)
	_, err := v.Verify(context.Background(), "tok")
	if err == nil || errors.Is(err, ErrNotAllowed) || errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if f.getUsers != 1 {
		t.Fatalf("getUsers = %d, want 1", f.getUsers)
	}
}

func TestFirebaseVerifier_AcceptsTokenAuthenticatedAtRevocationSecond(t *testing.T) {
	f := &fakeClient{token: tokenFor("me@gmail.com", true), validAfterMillis: 1_000_000_000}
	v := NewFirebaseVerifier(f, mustAllow(t), time.Now)
	if _, err := v.Verify(context.Background(), "tok"); err != nil {
		t.Fatal(err)
	}
}

func TestFirebaseVerifier_RevocationUsesCachedUserWithoutExtraRPC(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f := &fakeClient{token: tokenFor("me@gmail.com", true), validAfterMillis: 1_000_000_000}
	v := NewFirebaseVerifier(f, mustAllow(t), func() time.Time { return now })
	ctx := context.Background()
	if _, err := v.Verify(ctx, "tok"); err != nil {
		t.Fatal(err)
	}
	// 快取期間內，撤銷前登入的權杖以快取的撤銷時間判斷而被拒，不再呼叫 GetUser。
	old := tokenFor("me@gmail.com", true)
	old.AuthTime = 999_999
	f.token = old
	if _, err := v.Verify(ctx, "tok"); err == nil {
		t.Fatal("撤銷前登入的權杖應被拒絕")
	}
	if f.getUsers != 1 {
		t.Fatalf("getUsers = %d, want 1", f.getUsers)
	}
}
