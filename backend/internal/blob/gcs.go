package blob

import (
	"context"
	"errors"
	"io"

	"cloud.google.com/go/storage"
)

// GCS 把內容存在 GCS bucket，物件名稱等於 key（放在 bucket 根目錄）。
type GCS struct {
	Bucket string
	Client *storage.Client
}

// Put 只在物件不存在時寫入；讀取來源失敗時以取消 context 中止上傳，不留下半截物件。
func (g GCS) Put(ctx context.Context, key string, r io.Reader) error {
	if err := validKey(key); err != nil {
		return err
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := g.Client.Bucket(g.Bucket).Object(key).If(storage.Conditions{DoesNotExist: true}).NewWriter(cctx)
	if _, err := io.Copy(w, r); err != nil {
		cancel() // 中止上傳；不可呼叫 Close，Close 會提交已寫入的部分
		return err
	}
	return w.Close()
}

func (g GCS) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := validKey(key); err != nil {
		return nil, err
	}
	rc, err := g.Client.Bucket(g.Bucket).Object(key).NewReader(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return rc, nil
}
