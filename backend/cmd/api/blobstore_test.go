package main

import (
	"context"
	"testing"

	"keel/internal/blob"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestNewBlobStore_DefaultLocal(t *testing.T) {
	store, desc, closeFn, err := newBlobStore(context.Background(), envOf(nil))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := store.(blob.Local); !ok || got.Dir != "./var/blobs" {
		t.Fatalf("store = %#v", store)
	}
	if desc != "local dir ./var/blobs" {
		t.Fatalf("desc = %q", desc)
	}
	if err := closeFn(); err != nil {
		t.Fatal(err)
	}
}

func TestNewBlobStore_BlobDir(t *testing.T) {
	store, _, _, err := newBlobStore(context.Background(), envOf(map[string]string{"BLOB_DIR": "/tmp/x"}))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := store.(blob.Local); !ok || got.Dir != "/tmp/x" {
		t.Fatalf("store = %#v", store)
	}
}

func TestNewBlobStore_BucketWins(t *testing.T) {
	// 模擬器模式下建立 client 不需要憑證，也不會連線。
	t.Setenv("STORAGE_EMULATOR_HOST", "localhost:1")
	store, desc, closeFn, err := newBlobStore(context.Background(),
		envOf(map[string]string{"BLOB_BUCKET": "b", "BLOB_DIR": "/tmp/x"}))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := store.(blob.GCS); !ok || got.Bucket != "b" || got.Client == nil {
		t.Fatalf("store = %#v", store)
	}
	if desc != "gcs bucket b" {
		t.Fatalf("desc = %q", desc)
	}
	if err := closeFn(); err != nil {
		t.Fatal(err)
	}
}
