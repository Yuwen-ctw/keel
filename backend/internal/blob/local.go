package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// Local 把內容存在本機目錄；key 只能是 uuid 字串，避免路徑穿越。
type Local struct{ Dir string }

// validKey 只接受正規格式（小寫、含連字號）的 UUID 字串，避免路徑穿越與重複命名。
func validKey(key string) error {
	id, err := uuid.Parse(key)
	if err != nil || id.String() != key {
		return fmt.Errorf("blob: invalid key")
	}
	return nil
}

func (l Local) path(key string) (string, error) {
	if err := validKey(key); err != nil {
		return "", err
	}
	return filepath.Join(l.Dir, key), nil
}

// Put 先寫入同目錄的暫存檔，成功後再改名，避免讀到寫到一半的檔案。
func (l Local) Put(_ context.Context, key string, r io.Reader) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(l.Dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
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
