package main

import (
	"context"
	"fmt"

	"cloud.google.com/go/storage"

	"keel/internal/blob"
)

// newBlobStore 依 BLOB_BUCKET／BLOB_DIR 建立附件儲存：設定 BLOB_BUCKET 時用 GCS（優先），
// 否則用本機目錄 BLOB_DIR（預設 ./var/blobs）。desc 用於啟動日誌；closeFn 在關機時呼叫。
// 不在啟動時讀取 bucket 屬性：roles/storage.objectUser 沒有 storage.buckets.get。
func newBlobStore(ctx context.Context, getenv func(string) string) (store blob.Store, desc string, closeFn func() error, err error) {
	if bucket := getenv("BLOB_BUCKET"); bucket != "" {
		client, err := storage.NewClient(ctx)
		if err != nil {
			return nil, "", nil, fmt.Errorf("建立 GCS client: %w", err)
		}
		return blob.GCS{Bucket: bucket, Client: client}, "gcs bucket " + bucket, client.Close, nil
	}
	dir := getenv("BLOB_DIR")
	if dir == "" {
		dir = "./var/blobs"
	}
	return blob.Local{Dir: dir}, "local dir " + dir, func() error { return nil }, nil
}
