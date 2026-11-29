package blob_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/blob"
)

// 以下為 Local 與 GCS 共用的行為測試。

func checkDeleteIsIdempotent(t *testing.T, s blob.Store) {
	t.Helper()
	ctx := context.Background()
	key := blob.NewKey(uuid.New())
	if err := s.Put(ctx, key, "image/png", strings.NewReader("x")); err != nil {
		t.Fatalf("put: %v", err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := s.Get(ctx, key); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("want ErrNotFound after delete, got %v", err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Fatalf("second delete should be nil, got %v", err)
	}
}

func listKeys(t *testing.T, s blob.Store) []string {
	t.Helper()
	var keys []string
	err := s.List(context.Background(), func(o blob.Object) error {
		if o.Created.IsZero() {
			t.Errorf("object %q has zero Created", o.Key)
		}
		keys = append(keys, o.Key)
		return nil
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	slices.Sort(keys)
	return keys
}

func checkMarker(t *testing.T, s blob.Store) {
	t.Helper()
	ctx := context.Background()
	if _, ok, err := s.ReadMarker(ctx); err != nil || ok {
		t.Fatalf("ReadMarker on empty store: ok=%v err=%v", ok, err)
	}
	if err := s.WriteMarker(ctx, "a"); err != nil {
		t.Fatalf("WriteMarker: %v", err)
	}
	if v, ok, err := s.ReadMarker(ctx); err != nil || !ok || v != "a" {
		t.Fatalf("ReadMarker = %q %v %v", v, ok, err)
	}
	if err := s.WriteMarker(ctx, "b"); !errors.Is(err, blob.ErrMarkerExists) {
		t.Fatalf("second WriteMarker: want ErrMarkerExists, got %v", err)
	}
	if v, _, _ := s.ReadMarker(ctx); v != "a" {
		t.Fatalf("marker changed to %q", v)
	}
}

func TestValidKey(t *testing.T) {
	if !blob.ValidKey(blob.NewKey(uuid.New())) {
		t.Fatal("NewKey should be valid")
	}
	u, v := uuid.NewString(), uuid.NewString()
	bad := []string{"", "../x", ".tmp-1", blob.MarkerName, u, u + "/" + v + "/" + u, u + "/", "/" + u,
		u + "/../" + v, strings.ToUpper(u) + "/" + strings.ToUpper(v), u + "\\" + v}
	for _, k := range bad {
		if blob.ValidKey(k) {
			t.Errorf("%q should be invalid", k)
		}
	}
}

func TestNewKey_UserPrefix(t *testing.T) {
	uid := uuid.New()
	k := blob.NewKey(uid)
	if !strings.HasPrefix(k, uid.String()+"/") || k == blob.NewKey(uid) {
		t.Fatalf("NewKey = %q", k)
	}
}
