package chat_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jackc/pgx/v5"

	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

// cleanSetup 回傳共用同一個本機目錄的附件服務與清理器。
func cleanSetup(t *testing.T) (*chat.AttachmentService, *chat.Cleaner, string, uuid.UUID) {
	t.Helper()
	s, uid, _ := attSetup(t)
	dir := s.Blob.(blob.Local).Dir
	return s, &chat.Cleaner{Pool: s.Pool, Blob: s.Blob}, dir, uid
}

// ageFile 把檔案修改時間改到 hours 小時前。
func ageFile(t *testing.T, dir, name string, hours int) {
	t.Helper()
	old := time.Now().Add(-time.Duration(hours) * time.Hour)
	testdb.Require(t, os.Chtimes(filepath.Join(dir, name), old, old) == nil, "chtimes %s", name)
}

func fileExists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func writeFile(t *testing.T, dir, name string) {
	t.Helper()
	testdb.Require(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755) == nil, "mkdir")
	testdb.Require(t, os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644) == nil, "write %s", name)
}

func runCleaner(t *testing.T, c *chat.Cleaner) chat.CleanupResult {
	t.Helper()
	res, err := c.Run(context.Background(), time.Now())
	testdb.Require(t, err == nil, "run: %v", err)
	return res
}

func TestCleaner_DeletesStaleUnreferenced(t *testing.T) {
	s, c, dir, uid := cleanSetup(t)
	a, key := uploadAtt(t, s, uid)
	ageAtt(t, s, a.ID, 25)
	ageFile(t, dir, key, 25)
	res := runCleaner(t, c)
	testdb.Require(t, res.StaleRows == 1 && res.OK(), "res = %+v", res)
	testdb.Require(t, !attExists(t, s, a.ID) && !fileExists(dir, key), "row and file should be gone")
}

func TestCleaner_KeepsReferenced(t *testing.T) {
	s, c, dir, uid := cleanSetup(t)
	a, key := uploadAtt(t, s, uid)
	referenceAtt(t, s, uid, a.ID)
	ageAtt(t, s, a.ID, 25)
	ageFile(t, dir, key, 25)
	res := runCleaner(t, c)
	testdb.Require(t, res.StaleRows == 0 && res.OrphanObjects == 0 && res.OK(), "res = %+v", res)
	testdb.Require(t, attExists(t, s, a.ID) && fileExists(dir, key), "referenced row and file should stay")
}

func TestCleaner_KeepsRecent(t *testing.T) {
	s, c, dir, uid := cleanSetup(t)
	a, key := uploadAtt(t, s, uid)
	ageAtt(t, s, a.ID, 1)
	ageFile(t, dir, key, 1)
	orphan := uuid.NewString()
	writeFile(t, dir, orphan)
	ageFile(t, dir, orphan, 1)
	res := runCleaner(t, c)
	testdb.Require(t, res.StaleRows == 0 && res.OrphanObjects == 0, "res = %+v", res)
	testdb.Require(t, attExists(t, s, a.ID) && fileExists(dir, key) && fileExists(dir, orphan), "recent items should stay")
}

func TestCleaner_DeletesOrphanObjects(t *testing.T) {
	_, c, dir, _ := cleanSetup(t)
	orphan := uuid.NewString()
	for _, n := range []string{orphan, ".tmp-x"} {
		writeFile(t, dir, n)
		ageFile(t, dir, n, 25)
	}
	res := runCleaner(t, c)
	testdb.Require(t, res.OrphanObjects == 2 && res.OK(), "res = %+v", res)
	testdb.Require(t, !fileExists(dir, orphan) && !fileExists(dir, ".tmp-x"), "orphans should be gone")
}

func TestCleaner_RowGoneFileRemains(t *testing.T) {
	s, c, dir, uid := cleanSetup(t)
	a, key := uploadAtt(t, s, uid)
	// 模擬步驟 1 刪掉資料列但刪檔失敗。
	_, err := testdb.Superuser(t, s.Pool).Exec(context.Background(), `DELETE FROM chat.attachments WHERE id = $1`, a.ID)
	testdb.Require(t, err == nil, "delete row: %v", err)
	ageFile(t, dir, key, 25)
	res := runCleaner(t, c)
	testdb.Require(t, res.OrphanObjects == 1 && !fileExists(dir, key), "res = %+v", res)
}

func ownerID(t *testing.T, c *chat.Cleaner) string {
	t.Helper()
	var id string
	err := c.Pool.QueryRow(context.Background(), `SELECT id::text || '/' || current_database() FROM chat.storage_owner`).Scan(&id)
	testdb.Require(t, err == nil, "owner id: %v", err)
	return id
}

func TestCleaner_WritesMarkerWhenMissing(t *testing.T) {
	_, c, _, _ := cleanSetup(t)
	runCleaner(t, c)
	v, ok, err := c.Blob.ReadMarker(context.Background())
	testdb.Require(t, err == nil && ok && v == ownerID(t, c), "marker = %q %v %v", v, ok, err)
}

func TestCleaner_OwnerMismatchSkipsOrphans(t *testing.T) {
	s, c, dir, uid := cleanSetup(t)
	testdb.Require(t, c.Blob.WriteMarker(context.Background(), "other/db") == nil, "write marker")
	orphan := uuid.NewString()
	writeFile(t, dir, orphan)
	ageFile(t, dir, orphan, 25)
	a, key := uploadAtt(t, s, uid)
	ageAtt(t, s, a.ID, 25)
	ageFile(t, dir, key, 25)
	res := runCleaner(t, c)
	testdb.Require(t, res.OwnerMismatch && !res.OK(), "res = %+v", res)
	testdb.Require(t, fileExists(dir, orphan), "orphan must stay when owner mismatches")
	testdb.Require(t, res.StaleRows == 1 && !attExists(t, s, a.ID), "step 1 still runs: %+v", res)
}

// failingDelete 包住 blob.Local，讓 Delete 一律失敗。
type failingDelete struct{ blob.Local }

func (failingDelete) Delete(context.Context, string) error { return errors.New("boom") }

func TestCleaner_DeleteFailureCounted(t *testing.T) {
	s, c, dir, _ := cleanSetup(t)
	c.Blob = failingDelete{s.Blob.(blob.Local)}
	orphan := uuid.NewString()
	writeFile(t, dir, orphan)
	ageFile(t, dir, orphan, 25)
	res, err := c.Run(context.Background(), time.Now())
	testdb.Require(t, err == nil, "run should not error: %v", err)
	testdb.Require(t, res.Failed > 0 && !res.OK(), "res = %+v", res)
}

func TestCleanupResult_OK(t *testing.T) {
	testdb.Require(t, (chat.CleanupResult{}).OK(), "empty should be OK")
	testdb.Require(t, !(chat.CleanupResult{Failed: 1}).OK(), "Failed should not be OK")
	testdb.Require(t, !(chat.CleanupResult{OwnerMismatch: true}).OK(), "mismatch should not be OK")
}

func TestClaimStorage(t *testing.T) {
	_, c, _, _ := cleanSetup(t)
	ctx := context.Background()
	testdb.Require(t, chat.ClaimStorage(ctx, c.Pool, c.Blob) == nil, "first claim should succeed")
	v, ok, _ := c.Blob.ReadMarker(ctx)
	testdb.Require(t, ok && v == ownerID(t, c), "marker = %q", v)
	testdb.Require(t, chat.ClaimStorage(ctx, c.Pool, c.Blob) == nil, "same owner should pass")
}

func TestClaimStorage_Mismatch(t *testing.T) {
	_, c, _, _ := cleanSetup(t)
	ctx := context.Background()
	testdb.Require(t, c.Blob.WriteMarker(ctx, "other/db") == nil, "write marker")
	err := chat.ClaimStorage(ctx, c.Pool, c.Blob)
	testdb.Require(t, errors.Is(err, chat.ErrStorageOwnerMismatch), "want mismatch, got %v", err)
}

func TestCleaner_DeletesStaleInBatches(t *testing.T) {
	s, c, _, uid := cleanSetup(t)
	c.Batch = 2
	for range 5 {
		a, _ := uploadAtt(t, s, uid)
		ageAtt(t, s, a.ID, 25)
	}
	res := runCleaner(t, c)
	testdb.Require(t, res.StaleRows == 5, "res = %+v", res)
}

func TestCleaner_OrphansRunEvenIfStaleFails(t *testing.T) {
	s, c, dir, _ := cleanSetup(t)
	_, err := testdb.Superuser(t, s.Pool).Exec(context.Background(),
		`REVOKE EXECUTE ON FUNCTION chat.delete_stale_attachments(timestamptz, integer) FROM keel_app`)
	testdb.Require(t, err == nil, "revoke: %v", err)
	orphan := uuid.NewString()
	writeFile(t, dir, orphan)
	ageFile(t, dir, orphan, 25)
	res, err := c.Run(context.Background(), time.Now())
	testdb.Require(t, err != nil, "step 1 failure should be reported")
	testdb.Require(t, res.OrphanObjects == 1 && !fileExists(dir, orphan), "step 2 should still run: %+v", res)
}

// zeroTimeList 包住 blob.Local，讓 List 回傳的建立時間都是零值。
type zeroTimeList struct{ blob.Local }

func (z zeroTimeList) List(ctx context.Context, fn func(blob.Object) error) error {
	return z.Local.List(ctx, func(o blob.Object) error { return fn(blob.Object{Key: o.Key}) })
}

func TestCleaner_SkipsZeroCreated(t *testing.T) {
	s, c, dir, _ := cleanSetup(t)
	c.Blob = zeroTimeList{s.Blob.(blob.Local)}
	orphan := uuid.NewString()
	writeFile(t, dir, orphan)
	ageFile(t, dir, orphan, 25)
	res := runCleaner(t, c)
	testdb.Require(t, res.OrphanObjects == 0 && fileExists(dir, orphan), "unknown creation time must not be treated as old: %+v", res)
}

func TestCleaner_WaitsForConcurrentSend(t *testing.T) {
	s, c, dir, uid := cleanSetup(t)
	a, key := uploadAtt(t, s, uid)
	ageAtt(t, s, a.ID, 25)
	ageFile(t, dir, key, 25)
	ctx := context.Background()
	conv, err := (&chat.Service{Pool: s.Pool}).CreateConversation(ctx, uid, "scripted")
	testdb.Require(t, err == nil, "conversation: %v", err)

	sent := make(chan struct{})
	release := make(chan struct{})
	sendDone := make(chan error, 1)
	go func() {
		sendDone <- db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
			_, err := chat.AppendMessage(ctx, tx, uid, conv.ID, "user", "看圖", []uuid.UUID{a.ID}, nil, "")
			close(sent)
			if err != nil {
				return err
			}
			<-release // 訊息已寫入但尚未提交
			return nil
		})
	}()
	<-sent
	released := false
	t.Cleanup(func() {
		if !released {
			close(release)
			<-sendDone
		}
	})

	cleanDone := make(chan error, 1)
	go func() {
		_, err := c.Run(ctx, time.Now())
		cleanDone <- err
	}()
	select {
	case err := <-cleanDone:
		t.Fatalf("cleanup should wait for the send transaction, returned %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	released = true
	testdb.Require(t, <-sendDone == nil, "send failed")
	<-cleanDone // 該批因附件已被引用而回錯，下一次執行會略過它
	testdb.Require(t, attExists(t, s, a.ID) && fileExists(dir, key), "referenced attachment and file must stay")
}

// 改為使用者資料夾後，根目錄的舊格式附件（單一 UUID）沒有資料列，超過寬限期即刪除；
// 新格式的孤兒同樣刪除，寬限期內的新檔案、有資料列的檔案與歸屬標記不動。
func TestCleaner_DeletesOldFlatKeys(t *testing.T) {
	s, c, dir, uid := cleanSetup(t)
	a, key := uploadAtt(t, s, uid)
	referenceAtt(t, s, uid, a.ID)
	ageAtt(t, s, a.ID, 25)
	ageFile(t, dir, key, 25)
	flat := uuid.NewString()
	writeFile(t, dir, flat)
	ageFile(t, dir, flat, 25)
	oldOrphan, newOrphan := blob.NewKey(uid), blob.NewKey(uid)
	for _, k := range []string{oldOrphan, newOrphan} {
		writeFile(t, dir, k)
	}
	ageFile(t, dir, oldOrphan, 25)
	ageFile(t, dir, newOrphan, 1)
	res := runCleaner(t, c)
	testdb.Require(t, res.OrphanObjects == 2 && res.OK(), "res = %+v", res)
	testdb.Require(t, !fileExists(dir, flat) && !fileExists(dir, oldOrphan), "old flat file and orphan should be gone")
	testdb.Require(t, fileExists(dir, key) && fileExists(dir, newOrphan) && fileExists(dir, blob.MarkerName), "referenced, recent and marker should stay")
}

// 部署空窗：migration 之後、新版 API 上線之前，舊版 API 仍可能寫入無前綴的 key。
// 有資料列的舊格式檔案不能當成孤兒刪除，讀取也要照常。
func TestCleaner_KeepsLegacyKeyWithRow(t *testing.T) {
	s, c, dir, uid := cleanSetup(t)
	legacy := uuid.NewString()
	writeFile(t, dir, legacy)
	ageFile(t, dir, legacy, 25)
	var id uuid.UUID
	err := testdb.Superuser(t, s.Pool).QueryRow(context.Background(), `INSERT INTO chat.attachments (user_id, content_type, size_bytes, sha256, storage_key)
		VALUES ($1, 'image/png', 1, 'x', $2) RETURNING id`, uid, legacy).Scan(&id)
	testdb.Require(t, err == nil, "insert: %v", err)
	referenceAtt(t, s, uid, id)
	res := runCleaner(t, c)
	testdb.Require(t, res.OrphanObjects == 0 && res.OK() && fileExists(dir, legacy), "legacy file with row should stay: %+v", res)
	_, rc, err := s.Open(context.Background(), uid, id)
	testdb.Require(t, err == nil, "open legacy: %v", err)
	rc.Close()
}
