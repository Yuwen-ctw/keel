package blob

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"cloud.google.com/go/storage"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"
)

// chunkSize 略大於附件單檔上限（10 MiB），讓附件一次上傳完畢，又不像預設的 16 MiB 多配置緩衝；
// 不可設為 0，否則失去自動重試。
const chunkSize = 10<<20 + 256<<10

// GCS 把內容存在 GCS bucket，物件名稱等於 key（放在 bucket 根目錄）。
type GCS struct {
	Bucket string
	Client *storage.Client
}

func (g GCS) obj(name string) *storage.ObjectHandle {
	return g.Client.Bucket(g.Bucket).Object(name)
}

// put 只在物件不存在時寫入；讀取來源失敗時以取消 context 中止上傳，不留下半截物件。
func (g GCS) put(ctx context.Context, name, contentType string, r io.Reader) error {
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := g.obj(name).If(storage.Conditions{DoesNotExist: true}).NewWriter(cctx)
	w.ChunkSize = chunkSize
	w.ContentType = contentType
	if _, err := io.Copy(w, r); err != nil {
		cancel() // 中止上傳；不可呼叫 Close，Close 會提交已寫入的部分
		return err
	}
	return w.Close()
}

func (g GCS) Put(ctx context.Context, key, contentType string, r io.Reader) error {
	if err := validKey(key); err != nil {
		return err
	}
	return g.put(ctx, key, contentType, r)
}

func (g GCS) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := validKey(key); err != nil {
		return nil, err
	}
	rc, err := g.obj(key).NewReader(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return rc, nil
}

func (g GCS) Delete(ctx context.Context, name string) error {
	err := g.obj(name).Delete(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil
	}
	return err
}

func (g GCS) List(ctx context.Context, fn func(Object) error) error {
	it := g.Client.Bucket(g.Bucket).Objects(ctx, nil)
	for {
		attrs, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return nil
		}
		if err != nil {
			return err
		}
		if attrs.Name == MarkerName {
			continue
		}
		if err := fn(Object{Key: attrs.Name, Created: attrs.Created}); err != nil {
			return err
		}
	}
}

func (g GCS) ReadMarker(ctx context.Context) (string, bool, error) {
	rc, err := g.obj(MarkerName).NewReader(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		return "", false, err
	}
	return string(b), true, nil
}

func (g GCS) WriteMarker(ctx context.Context, value string) error {
	err := g.put(ctx, MarkerName, "text/plain; charset=utf-8", strings.NewReader(value))
	var ge *googleapi.Error
	if errors.As(err, &ge) && ge.Code == http.StatusPreconditionFailed {
		return ErrMarkerExists
	}
	return err
}
