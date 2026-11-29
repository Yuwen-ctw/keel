// Package blob 提供檔案內容的儲存介面，有本機磁碟（Local）與 GCS 兩種實作。
package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound 表示指定的 key 沒有對應的內容。
var ErrNotFound = errors.New("blob: not found")

// ErrMarkerExists 表示歸屬標記已存在，WriteMarker 不會覆寫。
var ErrMarkerExists = errors.New("blob: marker exists")

// MarkerName 是儲存區根目錄的歸屬標記檔名，記錄此儲存區屬於哪個資料庫；List 不回傳它。
const MarkerName = "keel-storage-owner"

// Object 是 List 列出的一個物件。Key 可能不是合法 key（例如 .tmp-* 暫存檔）。
type Object struct {
	Key     string
	Created time.Time // GCS 為建立時間；本機為檔案修改時間
}

type Store interface {
	// Put 只在物件不存在時寫入；contentType 只有 GCS 會記錄。
	Put(ctx context.Context, key, contentType string, r io.Reader) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// Delete 刪除 List 列出的任何名稱；不存在時回 nil。
	Delete(ctx context.Context, name string) error
	// List 依序回呼每個物件（不含歸屬標記）；fn 回錯誤時停止並回傳該錯誤。
	List(ctx context.Context, fn func(Object) error) error
	ReadMarker(ctx context.Context) (value string, ok bool, err error)
	// WriteMarker 只在標記不存在時寫入；已存在回 ErrMarkerExists。
	WriteMarker(ctx context.Context, value string) error
}

// NewKey 回傳使用者 uid 的新附件 key：<user_id>/<uuid>，附件依使用者分資料夾，刪除使用者時可整個資料夾刪除。
func NewKey(uid uuid.UUID) string {
	return uid.String() + "/" + uuid.NewString()
}

// ValidKey 回報 key 是否為 NewKey 的格式：兩段正規格式（小寫、含連字號）的 UUID，以一個 / 分隔。
func ValidKey(key string) bool {
	user, id, ok := strings.Cut(key, "/")
	return ok && canonicalUUID(user) && canonicalUUID(id)
}

// LegacyKey 回報 key 是否為改為使用者資料夾前的舊格式（單一 UUID）。舊格式只能讀取，不能寫入；
// 部署空窗內舊版 API 仍可能寫入這種 key，所以讀取與對帳都要認得它。
func LegacyKey(key string) bool { return canonicalUUID(key) }

// readableKey 檢查讀取用的 key：新格式或舊格式。
func readableKey(key string) error {
	if ValidKey(key) || LegacyKey(key) {
		return nil
	}
	return fmt.Errorf("blob: invalid key")
}

func canonicalUUID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id.String() == s
}

func validKey(key string) error {
	if !ValidKey(key) {
		return fmt.Errorf("blob: invalid key")
	}
	return nil
}

// URIer 由能讓模型直接讀取物件的儲存區實作（GCS），回傳 key 對應的物件位置。
type URIer interface {
	URI(key string) string
}
