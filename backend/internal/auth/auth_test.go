package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"keel/internal/auth"
	"keel/internal/auth/authtest"
	"keel/internal/platform/testdb"
)

func newHandler(t *testing.T, got *uuid.UUID) http.Handler {
	pool := testdb.New(t)
	mw := auth.Middleware(authtest.Verifier{}, pool)
	return mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth.FromContext(r.Context())
		if !ok {
			t.Error("principal missing")
		}
		*got = p.UserID
	}))
}

func call(h http.Handler, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/v1/ping", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMiddleware_RejectsMissingToken(t *testing.T) {
	var id uuid.UUID
	rec := call(newHandler(t, &id), "")
	if rec.Code != 401 {
		t.Fatalf("status = %d", rec.Code)
	}
	var body struct{ Error struct{ Code string } }
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Error.Code != "unauthorized" {
		t.Fatalf("code = %q", body.Error.Code)
	}
}

func TestMiddleware_RejectsBadToken(t *testing.T) {
	var id uuid.UUID
	if rec := call(newHandler(t, &id), "garbage"); rec.Code != 401 {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestMiddleware_SameSubjectSameUser(t *testing.T) {
	var id uuid.UUID
	h := newHandler(t, &id)
	call(h, "test:alice")
	first := id
	call(h, "test:alice")
	if first == uuid.Nil || first != id {
		t.Fatalf("ids differ: %v %v", first, id)
	}
}

func TestMiddleware_DifferentSubjectsDifferentUsers(t *testing.T) {
	var id uuid.UUID
	h := newHandler(t, &id)
	call(h, "test:alice")
	a := id
	call(h, "test:bob")
	if a == id {
		t.Fatalf("same user for different subjects")
	}
}

func TestMiddleware_NotAllowedIs403WithoutCreatingUser(t *testing.T) {
	pool := testdb.New(t)
	h := auth.Middleware(authtest.Verifier{}, pool)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("不應進入下一層")
	}))
	rec := call(h, "test-denied:mallory")
	if rec.Code != 403 {
		t.Fatalf("status = %d", rec.Code)
	}
	var body struct{ Error struct{ Code string } }
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Error.Code != "forbidden" {
		t.Fatalf("code = %q", body.Error.Code)
	}
	var n int
	err := testdb.Superuser(t, pool).QueryRow(context.Background(), `SELECT count(*) FROM core.users WHERE subject = 'mallory'`).Scan(&n)
	if err != nil || n != 0 {
		t.Fatalf("users = %d, err = %v", n, err)
	}
}

func TestMiddleware_UnavailableIs503WithoutCreatingUser(t *testing.T) {
	pool := testdb.New(t)
	h := auth.Middleware(authtest.Verifier{}, pool)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("不應進入下一層")
	}))
	rec := call(h, "test-unavailable:carol")
	if rec.Code != 503 {
		t.Fatalf("status = %d", rec.Code)
	}
	var body struct{ Error struct{ Code string } }
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Error.Code != "unavailable" {
		t.Fatalf("code = %q", body.Error.Code)
	}
	var n int
	err := testdb.Superuser(t, pool).QueryRow(context.Background(), `SELECT count(*) FROM core.users WHERE subject = 'carol'`).Scan(&n)
	if err != nil || n != 0 {
		t.Fatalf("users = %d, err = %v", n, err)
	}
}
