package blob

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"cloud.google.com/go/storage"
)

// Open 依 BLOB_BUCKET／BLOB_DIR 建立附件儲存，API 與排程共用：設定 BLOB_BUCKET 時用 GCS（優先），
// 否則用本機目錄 BLOB_DIR（預設 ./var/blobs）。desc 用於啟動日誌；closeFn 在結束時呼叫。
// 不在啟動時讀取 bucket 屬性：roles/storage.objectUser 沒有 storage.buckets.get。
func Open(ctx context.Context, getenv func(string) string) (store Store, desc string, closeFn func() error, err error) {
	if bucket := getenv("BLOB_BUCKET"); bucket != "" {
		if strings.HasPrefix(bucket, "gs://") {
			return nil, "", nil, errors.New("BLOB_BUCKET 只填值區名稱，不含 gs://")
		}
		client, err := storage.NewClient(ctx)
		if err != nil {
			return nil, "", nil, fmt.Errorf("建立 GCS client: %w", err)
		}
		return GCS{Bucket: bucket, Client: client}, "gcs bucket " + bucket, client.Close, nil
	}
	dir := getenv("BLOB_DIR")
	if dir == "" {
		dir = "./var/blobs"
	}
	return Local{Dir: dir}, "local dir " + dir, func() error { return nil }, nil
}
