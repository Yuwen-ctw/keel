package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	fbauth "firebase.google.com/go/v4/auth"
)

type fakeClient struct {
	token    *fbauth.Token
	verr     error
	disabled bool
	getUsers int
}

func (f *fakeClient) VerifyIDToken(ctx context.Context, idToken string) (*fbauth.Token, error) {
	return f.token, f.verr
}

func (f *fakeClient) GetUser(ctx context.Context, uid string) (*fbauth.UserRecord, error) {
	f.getUsers++
	return &fbauth.UserRecord{UserInfo: &fbauth.UserInfo{UID: uid}, Disabled: f.disabled}, nil
}

func tokenFor(email string, verified bool) *fbauth.Token {
	return &fbauth.Token{UID: "uid1", Claims: map[string]any{"email": email, "email_verified": verified}}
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
