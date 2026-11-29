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

// Local 把內容存在本機目錄的 <user_id>/<uuid>；key 只能是 NewKey 的格式，避免路徑穿越。
type Local struct{ Dir string }

func (l Local) path(key string) (string, error) {
	if err := validKey(key); err != nil {
		return "", err
	}
	return filepath.Join(l.Dir, filepath.FromSlash(key)), nil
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
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Get 讀取新格式或舊格式（LegacyKey）的 key。
func (l Local) Get(_ context.Context, key string) (io.ReadCloser, error) {
	if err := readableKey(key); err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(l.Dir, filepath.FromSlash(key)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// Delete 刪除 List 列出的名稱：根目錄的檔名，或「資料夾/檔名」；其他形式（含 ..、絕對路徑、更多層）不刪除任何檔案。
// 不存在時回 nil。
func (l Local) Delete(_ context.Context, name string) error {
	if !listedName(name) || name == MarkerName {
		return nil
	}
	err := os.Remove(filepath.Join(l.Dir, filepath.FromSlash(name)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// listedName 回報 name 是否為一或兩段、每段都是單純檔名（不含本機的路徑分隔字元與磁碟代號、不是 . 或 ..）的名稱。
// List 列出的名稱都符合；Windows 的 \ 與 C: 由 filepath.Base 與 IsLocal 擋下，Linux 上它們是合法檔名字元。
func listedName(name string) bool {
	parts := strings.Split(name, "/")
	if len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || filepath.Base(p) != p || !filepath.IsLocal(p) {
			return false
		}
	}
	return true
}

// List 列出根目錄的一般檔案（不含歸屬標記）與每個子資料夾內的一般檔案（Key 為「資料夾/檔名」，不再往下）；
// 目錄不存在時視為空。
func (l Local) List(_ context.Context, fn func(Object) error) error {
	return l.list("", fn)
}

func (l Local) list(sub string, fn func(Object) error) error {
	entries, err := os.ReadDir(filepath.Join(l.Dir, sub))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() && sub == "" {
			if err := l.list(e.Name(), fn); err != nil {
				return err
			}
			continue
		}
		if !e.Type().IsRegular() || (sub == "" && e.Name() == MarkerName) {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue // 列舉期間被刪除
		}
		if err != nil {
			return err
		}
		key := e.Name()
		if sub != "" {
			key = sub + "/" + key
		}
		if err := fn(Object{Key: key, Created: info.ModTime()}); err != nil {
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
