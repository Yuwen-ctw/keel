package blob

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Local 把內容存在本機目錄；key 只能是 uuid 字串，避免路徑穿越。
type Local struct{ Dir string }

func (l Local) path(key string) (string, error) {
	if err := validKey(key); err != nil {
		return "", err
	}
	return filepath.Join(l.Dir, key), nil
}

// writeTemp 把 r 寫入同目錄的暫存檔並回傳路徑；呼叫端負責改名或刪除。
func (l Local) writeTemp(r io.Reader) (string, error) {
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(l.Dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

// Put 先寫入同目錄的暫存檔，成功後再改名，避免讀到寫到一半的檔案。本機不記錄 contentType。
func (l Local) Put(_ context.Context, key, _ string, r io.Reader) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	tmp, err := l.writeTemp(r)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, p)
}

func (l Local) Get(_ context.Context, key string) (io.ReadCloser, error) {
	p, err := l.path(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// Delete 只取名稱的最後一段，不會刪到目錄以外的檔案；不存在時回 nil。
func (l Local) Delete(_ context.Context, name string) error {
	base := filepath.Base(name)
	if base == "." || base == ".." || base == string(filepath.Separator) {
		return nil
	}
	err := os.Remove(filepath.Join(l.Dir, base))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// List 列出目錄內的一般檔案（不遞迴，不含歸屬標記）；目錄不存在時視為空。
func (l Local) List(_ context.Context, fn func(Object) error) error {
	entries, err := os.ReadDir(l.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || e.Name() == MarkerName {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue // 列舉期間被刪除
		}
		if err != nil {
			return err
		}
		if err := fn(Object{Key: e.Name(), Created: info.ModTime()}); err != nil {
			return err
		}
	}
	return nil
}

func (l Local) ReadMarker(_ context.Context) (string, bool, error) {
	b, err := os.ReadFile(filepath.Join(l.Dir, MarkerName))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(b), true, nil
}

// WriteMarker 先寫暫存檔再以硬連結建立標記，標記已存在時連結失敗，不會覆寫。
func (l Local) WriteMarker(_ context.Context, value string) error {
	tmp, err := l.writeTemp(strings.NewReader(value))
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	err = os.Link(tmp, filepath.Join(l.Dir, MarkerName))
	if errors.Is(err, fs.ErrExist) {
		return ErrMarkerExists
	}
	return err
}
