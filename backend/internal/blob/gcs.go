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

// GCSPrefix 是附件物件的名稱前綴；歸屬標記放在 bucket 根目錄，不在前綴下。
const GCSPrefix = "attachments/"

// GCS 把附件存在 bucket 的 GCSPrefix 下，物件名稱為 GCSPrefix + key。
type GCS struct {
	Bucket string
	Client *storage.Client
}

// obj 回傳附件（或 List 列出的名稱）對應的物件。
func (g GCS) obj(name string) *storage.ObjectHandle {
	return g.Client.Bucket(g.Bucket).Object(GCSPrefix + name)
}

func (g GCS) marker() *storage.ObjectHandle {
	return g.Client.Bucket(g.Bucket).Object(MarkerName)
}

// put 只在物件不存在時寫入；讀取來源失敗時以取消 context 中止上傳，不留下半截物件。
func (g GCS) put(ctx context.Context, o *storage.ObjectHandle, contentType string, r io.Reader) error {
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := o.If(storage.Conditions{DoesNotExist: true}).NewWriter(cctx)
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
	return g.put(ctx, g.obj(key), contentType, r)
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

// List 只列出 GCSPrefix 下一層的物件（Delimiter 讓子資料夾只以前綴出現、不列出內容），Key 去掉前綴。
func (g GCS) List(ctx context.Context, fn func(Object) error) error {
	it := g.Client.Bucket(g.Bucket).Objects(ctx, &storage.Query{Prefix: GCSPrefix, Delimiter: "/"})
	for {
		attrs, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return nil
		}
		if err != nil {
			return err
		}
		if attrs.Name == "" || attrs.Name == GCSPrefix {
			continue // 子資料夾前綴，或資料夾佔位物件本身
		}
		if err := fn(Object{Key: strings.TrimPrefix(attrs.Name, GCSPrefix), Created: attrs.Created}); err != nil {
			return err
		}
	}
}

func (g GCS) ReadMarker(ctx context.Context) (string, bool, error) {
	rc, err := g.marker().NewReader(ctx)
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
	err := g.put(ctx, g.marker(), "text/plain; charset=utf-8", strings.NewReader(value))
	var ge *googleapi.Error
	if errors.As(err, &ge) && ge.Code == http.StatusPreconditionFailed {
		return ErrMarkerExists
	}
	return err
}

// URI 回傳附件物件的 gs:// 位置，供 Vertex AI 直接讀取。
func (g GCS) URI(key string) string {
	return "gs://" + g.Bucket + "/" + GCSPrefix + key
}
