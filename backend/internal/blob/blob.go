// Package blob 提供檔案內容的儲存介面；目前只有本機磁碟實作。
package blob

import (
	"context"
	"errors"
	"io"
)

// ErrNotFound 表示指定的 key 沒有對應的內容。
var ErrNotFound = errors.New("blob: not found")

type Store interface {
	Put(ctx context.Context, key string, r io.Reader) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
}
