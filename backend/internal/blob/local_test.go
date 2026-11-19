package blob_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"keel/internal/blob"
)

func TestLocal_PutGetAndRejectsBadKey(t *testing.T) {
	l := blob.Local{Dir: filepath.Join(t.TempDir(), "nested")}
	ctx := context.Background()
	key := uuid.NewString()
	if err := l.Put(ctx, key, bytes.NewReader([]byte("hello"))); err != nil {
		t.Fatalf("put: %v", err)
	}
	rc, err := l.Get(ctx, key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer rc.Close()
	b, _ := io.ReadAll(rc)
	if string(b) != "hello" {
		t.Fatalf("got %q", b)
	}
	if err := l.Put(ctx, "../x", bytes.NewReader(nil)); err == nil {
		t.Fatal("bad key put should fail")
	}
	if _, err := l.Get(ctx, "../x"); err == nil {
		t.Fatal("bad key get should fail")
	}
	if _, err := l.Get(ctx, uuid.NewString()); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}
