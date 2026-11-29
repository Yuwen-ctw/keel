package chat

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/blob"
)

// CleanupGrace 是清理的寬限期：建立時間在此之內的附件與檔案一律不動，
// 保護剛上傳、使用者還在輸入訊息的附件與進行中的上傳。
const CleanupGrace = 24 * time.Hour

// cleanupBatch 是每次向資料庫確認 key 是否存在的數量。
const cleanupBatch = 500

type CleanupResult struct {
	StaleRows, OrphanObjects, Failed int
	OwnerMismatch                    bool
}

// OK 回報清理是否完全成功：歸屬一致且沒有任何檔案刪除失敗。
func (r CleanupResult) OK() bool { return !r.OwnerMismatch && r.Failed == 0 }

// Cleaner 每日對帳附件：刪除未引用的舊附件，以及儲存區裡沒有資料列的舊檔案。
type Cleaner struct {
	Pool  *pgxpool.Pool
	Blob  blob.Store
	Batch int // 步驟 1 每次最多刪除的列數；0 表示 cleanupBatch
}

// Run 執行步驟 1（未引用附件）與步驟 2（無資料列檔案）；now 由呼叫端傳入以便測試。
// 回傳的 error 只代表查詢或列舉本身失敗；單一檔案刪除失敗計入 Failed。
func (c *Cleaner) Run(ctx context.Context, now time.Time) (CleanupResult, error) {
	var res CleanupResult
	cutoff := now.Add(-CleanupGrace)
	// 步驟 1 失敗時步驟 2 仍執行：兩者互不依賴，不能讓一邊卡住另一邊。
	err := errors.Join(c.deleteStale(ctx, cutoff, &res), c.deleteOrphans(ctx, cutoff, &res))
	log.Printf("cleanup: stale_rows=%d orphan_objects=%d failed=%d", res.StaleRows, res.OrphanObjects, res.Failed)
	return res, err
}

// deleteStale 先刪資料列再刪檔案：檔案刪除失敗時成為無資料列的檔案，由步驟 2 或下次執行清除。
// 分批執行：每批是獨立的交易，一次持有的鎖有上限，進度也不會因後面的批次失敗而回滾。
func (c *Cleaner) deleteStale(ctx context.Context, cutoff time.Time, res *CleanupResult) error {
	batch := c.Batch
	if batch <= 0 {
		batch = cleanupBatch
	}
	for {
		rows, err := c.Pool.Query(ctx, `SELECT * FROM chat.delete_stale_attachments($1, $2)`, cutoff, batch)
		if err != nil {
			return err
		}
		keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		res.StaleRows += len(keys)
		for _, k := range keys {
			if err := c.Blob.Delete(ctx, k); err != nil {
				res.Failed++
			}
		}
		if len(keys) < batch {
			return nil
		}
	}
}

// ErrStorageOwnerMismatch 表示儲存區的歸屬標記屬於另一個資料庫。
var ErrStorageOwnerMismatch = errors.New("附件儲存區屬於另一個資料庫（keel-storage-owner 不符），請確認 BLOB_BUCKET／BLOB_DIR 設定")

// ClaimStorage 確認儲存區屬於本資料庫；沒有標記時寫入本資料庫的識別碼。
// API 啟動時呼叫，使實際上傳檔案的環境最先取得歸屬，設定錯的環境無法使用別人的儲存區；
// 每日清理刪除無資料列檔案前也會再確認。不一致時回 ErrStorageOwnerMismatch。
func ClaimStorage(ctx context.Context, pool *pgxpool.Pool, store blob.Store) error {
	var id string
	if err := pool.QueryRow(ctx, `SELECT id::text || '/' || current_database() FROM chat.storage_owner`).Scan(&id); err != nil {
		return err
	}
	v, ok, err := store.ReadMarker(ctx)
	if err != nil {
		return err
	}
	if !ok {
		err := store.WriteMarker(ctx, id)
		if !errors.Is(err, blob.ErrMarkerExists) {
			return err
		}
		// 同時有別的程序寫入：以實際寫入的值為準。
		if v, _, err = store.ReadMarker(ctx); err != nil {
			return err
		}
	}
	if v != id {
		return ErrStorageOwnerMismatch
	}
	return nil
}

func (c *Cleaner) deleteOrphans(ctx context.Context, cutoff time.Time, res *CleanupResult) error {
	err := ClaimStorage(ctx, c.Pool, c.Blob)
	if err != nil && !errors.Is(err, ErrStorageOwnerMismatch) {
		return err
	}
	if err != nil {
		res.OwnerMismatch = true
		log.Printf("cleanup: storage owner mismatch，略過無資料列檔案的清理")
		return nil
	}
	var batch []string
	remove := func(name string) {
		if err := c.Blob.Delete(ctx, name); err != nil {
			res.Failed++
			return
		}
		res.OrphanObjects++
	}
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		rows, err := c.Pool.Query(ctx, `SELECT * FROM chat.storage_keys_exist($1)`, batch)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		exists := make(map[string]bool, len(found))
		for _, k := range found {
			exists[k] = true
		}
		for _, k := range batch {
			if !exists[k] {
				remove(k)
			}
		}
		batch = batch[:0]
		return nil
	}
	err = c.Blob.List(ctx, func(o blob.Object) error {
		if o.Created.IsZero() || !o.Created.Before(cutoff) { // 建立時間不明時不當成舊檔
			return nil
		}
		if !blob.ValidKey(o.Key) && !blob.LegacyKey(o.Key) {
			remove(o.Key) // 不是附件 key（例如中止留下的 .tmp-*），一定沒有資料列
			return nil
		}
		// 新格式與舊格式（部署空窗內舊版 API 寫入的）都向資料庫確認，沒有資料列才刪除。
		batch = append(batch, o.Key)
		if len(batch) >= cleanupBatch {
			return flush()
		}
		return nil
	})
	if err != nil {
		return err
	}
	return flush()
}
