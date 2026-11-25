package blob_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/blob"
)

func TestLocal_PutGetAndRejectsBadKey(t *testing.T) {
	l := blob.Local{Dir: filepath.Join(t.TempDir(), "nested")}
	ctx := context.Background()
	key := uuid.NewString()
	if err := l.Put(ctx, key, "image/png", bytes.NewReader([]byte("hello"))); err != nil {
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
	if err := l.Put(ctx, "../x", "image/png", bytes.NewReader(nil)); err == nil {
		t.Fatal("bad key put should fail")
	}
	if _, err := l.Get(ctx, "../x"); err == nil {
		t.Fatal("bad key get should fail")
	}
	if _, err := l.Get(ctx, uuid.NewString()); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestLocal_DeleteIsIdempotent(t *testing.T) {
	checkDeleteIsIdempotent(t, blob.Local{Dir: t.TempDir()})
}

func TestLocal_DeleteStaysInDir(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "blobs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (blob.Local{Dir: dir}).Delete(context.Background(), "../outside.txt"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("file outside dir was removed: %v", err)
	}
}

func TestLocal_ListSkipsDirsAndMarker(t *testing.T) {
	dir := t.TempDir()
	l := blob.Local{Dir: dir}
	ctx := context.Background()
	key := uuid.NewString()
	if err := l.Put(ctx, key, "image/png", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".tmp-x"), []byte("t"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := l.WriteMarker(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	got := listKeys(t, l)
	want := []string{".tmp-x", key}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("List = %v, want %v", got, want)
	}
}

func TestLocal_Marker(t *testing.T) {
	checkMarker(t, blob.Local{Dir: filepath.Join(t.TempDir(), "nested")})
}
