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
	Pool *pgxpool.Pool
	Blob blob.Store
}

// Run 執行步驟 1（未引用附件）與步驟 2（無資料列檔案）；now 由呼叫端傳入以便測試。
// 回傳的 error 只代表查詢或列舉本身失敗；單一檔案刪除失敗計入 Failed。
func (c *Cleaner) Run(ctx context.Context, now time.Time) (CleanupResult, error) {
	var res CleanupResult
	cutoff := now.Add(-CleanupGrace)
	err := c.deleteStale(ctx, cutoff, &res)
	if err == nil {
		err = c.deleteOrphans(ctx, cutoff, &res)
	}
	log.Printf("cleanup: stale_rows=%d orphan_objects=%d failed=%d", res.StaleRows, res.OrphanObjects, res.Failed)
	return res, err
}

// deleteStale 先刪資料列再刪檔案：檔案刪除失敗時成為無資料列的檔案，由步驟 2 或下次執行清除。
func (c *Cleaner) deleteStale(ctx context.Context, cutoff time.Time, res *CleanupResult) error {
	rows, err := c.Pool.Query(ctx, `SELECT * FROM chat.delete_stale_attachments($1)`, cutoff)
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	res.StaleRows = len(keys)
	for _, k := range keys {
		if err := c.Blob.Delete(ctx, k); err != nil {
			res.Failed++
		}
	}
	return nil
}

// checkOwner 確認儲存區屬於本資料庫；沒有標記時寫入本資料庫的識別碼。
func (c *Cleaner) checkOwner(ctx context.Context) (bool, error) {
	var id string
	if err := c.Pool.QueryRow(ctx, `SELECT id::text || '/' || current_database() FROM chat.storage_owner`).Scan(&id); err != nil {
		return false, err
	}
	v, ok, err := c.Blob.ReadMarker(ctx)
	if err != nil {
		return false, err
	}
	if !ok {
		err := c.Blob.WriteMarker(ctx, id)
		if errors.Is(err, blob.ErrMarkerExists) {
			// 同時有別的程序寫入：以實際寫入的值為準。
			if v, _, err = c.Blob.ReadMarker(ctx); err != nil {
				return false, err
			}
			return v == id, nil
		}
		return err == nil, err
	}
	return v == id, nil
}

func (c *Cleaner) deleteOrphans(ctx context.Context, cutoff time.Time, res *CleanupResult) error {
	same, err := c.checkOwner(ctx)
	if err != nil {
		return err
	}
	if !same {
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
		if !o.Created.Before(cutoff) {
			return nil
		}
		if !blob.ValidKey(o.Key) {
			remove(o.Key) // 不是附件 key（例如中止留下的 .tmp-*），一定沒有資料列
			return nil
		}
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
