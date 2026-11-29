package blob_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/blob"
)

func TestLocal_PutGetAndRejectsBadKey(t *testing.T) {
	l := blob.Local{Dir: filepath.Join(t.TempDir(), "nested")}
	ctx := context.Background()
	key := blob.NewKey(uuid.New())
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
	if err := l.Put(ctx, uuid.NewString(), "image/png", bytes.NewReader(nil)); err == nil {
		t.Fatal("flat (old) key put should fail")
	}
	if err := l.Put(ctx, "../x", "image/png", bytes.NewReader(nil)); err == nil {
		t.Fatal("bad key put should fail")
	}
	if _, err := l.Get(ctx, "../x"); err == nil {
		t.Fatal("bad key get should fail")
	}
	if _, err := l.Get(ctx, blob.NewKey(uuid.New())); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestLocal_DeleteIsIdempotent(t *testing.T) {
	checkDeleteIsIdempotent(t, blob.Local{Dir: t.TempDir()})
}

func TestLocal_DeleteStaysInDir(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "blobs")
	if err := os.MkdirAll(filepath.Join(dir, "u"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	l := blob.Local{Dir: dir}
	ctx := context.Background()
	for _, name := range []string{"../outside.txt", "u/../../outside.txt", outside, "u/../x/../../outside.txt", "..", "."} {
		if err := l.Delete(ctx, name); err != nil {
			t.Fatalf("delete %q: %v", name, err)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("file outside dir was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "u")); err != nil {
		t.Fatalf("user dir was removed: %v", err)
	}
}

// List 列出的名稱都能刪除：使用者資料夾內的附件、根目錄的暫存檔與舊格式檔案、資料夾內的其他檔案。
func TestLocal_DeleteListedNames(t *testing.T) {
	dir := t.TempDir()
	l := blob.Local{Dir: dir}
	ctx := context.Background()
	key := blob.NewKey(uuid.New())
	if err := l.Put(ctx, key, "image/png", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".tmp-x", uuid.NewString(), filepath.Join("sub", "y")} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("t"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range listKeys(t, l) {
		if err := l.Delete(ctx, name); err != nil {
			t.Fatalf("delete %q: %v", name, err)
		}
	}
	if got := listKeys(t, l); len(got) != 0 {
		t.Fatalf("left after delete: %v", got)
	}
}

// 列出根目錄的一般檔案（暫存檔、舊格式檔案）與各使用者資料夾內的檔案；不含標記，不再往下遞迴。
func TestLocal_ListRecursesUserDirs(t *testing.T) {
	dir := t.TempDir()
	l := blob.Local{Dir: dir}
	ctx := context.Background()
	k1, k2 := blob.NewKey(uuid.New()), blob.NewKey(uuid.New())
	for _, k := range []string{k1, k2} {
		if err := l.Put(ctx, k, "image/png", strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
	flat := uuid.NewString()
	for _, name := range []string{".tmp-x", flat} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("t"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "deep", "x"), []byte("t"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := l.WriteMarker(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	got := listKeys(t, l)
	want := []string{".tmp-x", flat, k1, k2}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("List = %v, want %v", got, want)
	}
}

func TestLocal_Marker(t *testing.T) {
	checkMarker(t, blob.Local{Dir: filepath.Join(t.TempDir(), "nested")})
}

// 舊格式（單一 UUID）的 key 只能讀取，不能寫入。
func TestLocal_LegacyKeyReadOnly(t *testing.T) {
	dir := t.TempDir()
	l := blob.Local{Dir: dir}
	legacy := uuid.NewString()
	if err := os.WriteFile(filepath.Join(dir, legacy), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	rc, err := l.Get(context.Background(), legacy)
	if err != nil {
		t.Fatalf("get legacy: %v", err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "old" {
		t.Fatalf("got %q", b)
	}
	if err := l.Put(context.Background(), uuid.NewString(), "image/png", strings.NewReader("x")); err == nil {
		t.Fatal("legacy key put should fail")
	}
}

// List 列出的名稱都要刪得掉：Linux 檔名可以含 : 與 \，不能因此被 Delete 拒絕而每天重複算成孤兒。
func TestLocal_DeleteNamesLegalOnLinux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 檔名不能含 : 與 \\")
	}
	dir := t.TempDir()
	l := blob.Local{Dir: dir}
	for _, name := range []string{"a:b", `a\b`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("t"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range listKeys(t, l) {
		if err := l.Delete(context.Background(), name); err != nil {
			t.Fatalf("delete %q: %v", name, err)
		}
	}
	if got := listKeys(t, l); len(got) != 0 {
		t.Fatalf("left after delete: %v", got)
	}
}
