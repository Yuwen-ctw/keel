package blob_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/storage"
	"github.com/google/uuid"

	"keel/internal/blob"
)

// newTestGCS 連到 STORAGE_EMULATOR_HOST 指定的 fake-gcs-server，並建立一個新的 bucket；
// 未設定該變數時略過測試。
func newTestGCS(t *testing.T) blob.GCS {
	t.Helper()
	if os.Getenv("STORAGE_EMULATOR_HOST") == "" {
		t.Skip("未設定 STORAGE_EMULATOR_HOST，略過 GCS 整合測試")
	}
	ctx := context.Background()
	client, err := storage.NewClient(ctx)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	name := "keel-test-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	if err := client.Bucket(name).Create(ctx, "test-project", nil); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	return blob.GCS{Bucket: name, Client: client}
}

func readAll(t *testing.T, s blob.Store, key string) string {
	t.Helper()
	rc, err := s.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(b)
}

func TestGCS_RejectsBadKey(t *testing.T) {
	g := blob.GCS{Bucket: "x"} // Client 為 nil：key 驗證必須在使用 Client 之前
	ctx := context.Background()
	bad := []string{"../x", strings.ToUpper(blob.NewKey(uuid.New())), ""}
	for _, k := range bad {
		if err := g.Put(ctx, k, "image/png", bytes.NewReader([]byte("a"))); err == nil {
			t.Errorf("Put(%q) should fail", k)
		}
		if _, err := g.Get(ctx, k); err == nil {
			t.Errorf("Get(%q) should fail", k)
		}
	}
	if err := g.Put(ctx, uuid.NewString(), "image/png", bytes.NewReader([]byte("a"))); err == nil {
		t.Error("Put of legacy key should fail")
	}
}

func TestGCS_PutGet(t *testing.T) {
	g := newTestGCS(t)
	key := blob.NewKey(uuid.New())
	if err := g.Put(context.Background(), key, "image/png", strings.NewReader("hello")); err != nil {
		t.Fatalf("put: %v", err)
	}
	if got := readAll(t, g, key); got != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestGCS_GetMissing(t *testing.T) {
	g := newTestGCS(t)
	if _, err := g.Get(context.Background(), blob.NewKey(uuid.New())); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestGCS_PutExistingKeyFails(t *testing.T) {
	g := newTestGCS(t)
	ctx := context.Background()
	key := blob.NewKey(uuid.New())
	if err := g.Put(ctx, key, "image/png", strings.NewReader("a")); err != nil {
		t.Fatalf("first put: %v", err)
	}
	if err := g.Put(ctx, key, "image/png", strings.NewReader("b")); err == nil {
		t.Fatal("second put should fail")
	}
	if got := readAll(t, g, key); got != "a" {
		t.Fatalf("content changed to %q", got)
	}
}

// failingReader 先吐出 data，再回傳錯誤。
type failingReader struct {
	data []byte
	done bool
}

func (r *failingReader) Read(p []byte) (int, error) {
	if !r.done {
		r.done = true
		return copy(p, r.data), nil
	}
	return 0, fmt.Errorf("boom")
}

func TestGCS_PutReaderErrorLeavesNothing(t *testing.T) {
	g := newTestGCS(t)
	ctx := context.Background()
	key := blob.NewKey(uuid.New())
	if err := g.Put(ctx, key, "image/png", &failingReader{data: []byte("abc")}); err == nil {
		t.Fatal("put should fail")
	}
	if _, err := g.Get(ctx, key); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("want ErrNotFound after failed put, got %v", err)
	}
}

func TestGCS_PutSetsContentType(t *testing.T) {
	g := newTestGCS(t)
	ctx := context.Background()
	key := blob.NewKey(uuid.New())
	if err := g.Put(ctx, key, "image/jpeg", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	attrs, err := g.Client.Bucket(g.Bucket).Object(blob.GCSPrefix + key).Attrs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if attrs.ContentType != "image/jpeg" {
		t.Fatalf("ContentType = %q", attrs.ContentType)
	}
}

func TestGCS_DeleteIsIdempotent(t *testing.T) {
	checkDeleteIsIdempotent(t, newTestGCS(t))
}

func TestGCS_ListSkipsMarker(t *testing.T) {
	g := newTestGCS(t)
	ctx := context.Background()
	want := []string{blob.NewKey(uuid.New()), blob.NewKey(uuid.New())}
	for _, k := range want {
		if err := g.Put(ctx, k, "image/png", strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.WriteMarker(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	if got := listKeys(t, g); !slices.Equal(got, want) {
		t.Fatalf("List = %v, want %v", got, want)
	}
}

func TestGCS_Marker(t *testing.T) {
	checkMarker(t, newTestGCS(t))
}

// 附件存在 attachments/<user_id>/<id>；List 遞迴列出 attachments/ 下所有物件（含舊格式與其他名稱，皆屬本程式），不列出前綴以外的物件。
func TestGCS_ListRecursesUserDirs(t *testing.T) {
	g := newTestGCS(t)
	ctx := context.Background()
	uid := uuid.New()
	key := blob.NewKey(uid)
	if err := g.Put(ctx, key, "image/png", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Client.Bucket(g.Bucket).Object(blob.GCSPrefix + uid.String() + "/" + key[len(uid.String())+1:]).Attrs(ctx); err != nil {
		t.Fatalf("object should be stored under %q: %v", blob.GCSPrefix+uid.String()+"/", err)
	}
	flat := uuid.NewString()
	for _, name := range []string{"other.txt", blob.GCSPrefix + flat, blob.GCSPrefix + "sub/x", blob.GCSPrefix + "folder/"} {
		w := g.Client.Bucket(g.Bucket).Object(name).NewWriter(ctx)
		w.Write([]byte("x"))
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{flat, key, "sub/x"}
	slices.Sort(want)
	if got := listKeys(t, g); !slices.Equal(got, want) {
		t.Fatalf("List = %v, want %v", got, want)
	}
	for _, k := range want {
		if err := g.Delete(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	if got := listKeys(t, g); len(got) != 0 {
		t.Fatalf("left after delete: %v", got)
	}
}

func TestGCS_URI(t *testing.T) {
	key := blob.NewKey(uuid.New())
	if got := (blob.GCS{Bucket: "b"}).URI(key); got != "gs://b/attachments/"+key {
		t.Fatalf("URI = %q", got)
	}
}

func TestGCS_LegacyKeyReadOnly(t *testing.T) {
	g := newTestGCS(t)
	ctx := context.Background()
	legacy := uuid.NewString()
	w := g.Client.Bucket(g.Bucket).Object(blob.GCSPrefix + legacy).NewWriter(ctx)
	w.Write([]byte("old"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rc, err := g.Get(ctx, legacy)
	if err != nil {
		t.Fatalf("get legacy: %v", err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "old" {
		t.Fatalf("got %q", b)
	}
}
