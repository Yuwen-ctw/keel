package chat_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"keel/internal/chat"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

// uploadAtt 上傳一張圖並回傳附件與其 storage_key。
func uploadAtt(t *testing.T, s *chat.AttachmentService, uid uuid.UUID) (chat.Attachment, string) {
	t.Helper()
	a, err := s.Upload(context.Background(), uid, bytes.NewReader(pngBytes))
	testdb.Require(t, err == nil, "upload: %v", err)
	var key string
	err = db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT storage_key FROM chat.attachments WHERE id = $1`, a.ID).Scan(&key)
	})
	testdb.Require(t, err == nil, "storage_key: %v", err)
	return a, key
}

// referenceAtt 建立一則引用附件的使用者訊息。
func referenceAtt(t *testing.T, s *chat.AttachmentService, uid, attID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	conv, err := (&chat.Service{Pool: s.Pool}).CreateConversation(ctx, uid, "scripted")
	testdb.Require(t, err == nil, "conversation: %v", err)
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		_, err := chat.AppendMessage(ctx, tx, uid, conv.ID, "user", "看圖", []uuid.UUID{attID}, nil, "")
		return err
	})
	testdb.Require(t, err == nil, "append: %v", err)
}

// ageAtt 以管理者連線把附件的建立時間改到 hours 小時前。
func ageAtt(t *testing.T, s *chat.AttachmentService, id uuid.UUID, hours int) {
	t.Helper()
	su := testdb.Superuser(t, s.Pool)
	_, err := su.Exec(context.Background(),
		`UPDATE chat.attachments SET created_at = now() - make_interval(hours => $2) WHERE id = $1`, id, hours)
	testdb.Require(t, err == nil, "age: %v", err)
}

func deleteAsApp(s *chat.AttachmentService, uid, id uuid.UUID) error {
	return db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `DELETE FROM chat.attachments WHERE id = $1`, id)
		return err
	})
}

func TestAttachments_NoUpdateButDeleteUnreferenced(t *testing.T) {
	s, uid, _ := attSetup(t)
	a, _ := uploadAtt(t, s, uid)
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE chat.attachments SET sha256 = 'x'`)
		return err
	})
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "update: want 42501, got %v", err)
	testdb.Require(t, deleteAsApp(s, uid, a.ID) == nil, "delete unreferenced should succeed")
}

func TestAttachments_DeleteReferencedRejected(t *testing.T) {
	s, uid, _ := attSetup(t)
	a, _ := uploadAtt(t, s, uid)
	referenceAtt(t, s, uid, a.ID)
	err := deleteAsApp(s, uid, a.ID)
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "23503", "want 23503, got %v", err)
}

func staleKeys(t *testing.T, s *chat.AttachmentService) []string {
	t.Helper()
	rows, err := s.Pool.Query(context.Background(), `SELECT * FROM chat.delete_stale_attachments(now() - interval '24 hours', 1000)`)
	testdb.Require(t, err == nil, "call: %v", err)
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	testdb.Require(t, err == nil, "collect: %v", err)
	slices.Sort(keys)
	return keys
}

func attExists(t *testing.T, s *chat.AttachmentService, id uuid.UUID) bool {
	t.Helper()
	var n int
	err := testdb.Superuser(t, s.Pool).QueryRow(context.Background(), `SELECT count(*) FROM chat.attachments WHERE id = $1`, id).Scan(&n)
	testdb.Require(t, err == nil, "count: %v", err)
	return n == 1
}

func TestDeleteStaleAttachments(t *testing.T) {
	s, a, b := attSetup(t)
	oldA, keyOldA := uploadAtt(t, s, a)
	ageAtt(t, s, oldA.ID, 25)
	refA, _ := uploadAtt(t, s, a)
	referenceAtt(t, s, a, refA.ID)
	ageAtt(t, s, refA.ID, 25)
	newA, _ := uploadAtt(t, s, a)
	oldB, keyOldB := uploadAtt(t, s, b)
	ageAtt(t, s, oldB.ID, 25)

	want := []string{keyOldA, keyOldB}
	slices.Sort(want)
	got := staleKeys(t, s)
	testdb.Require(t, slices.Equal(got, want), "got %v, want %v", got, want)
	testdb.Require(t, !attExists(t, s, oldA.ID) && !attExists(t, s, oldB.ID), "stale rows should be gone")
	testdb.Require(t, attExists(t, s, refA.ID) && attExists(t, s, newA.ID), "referenced and recent rows should stay")
}

func TestDeleteStaleAttachments_TriggerStillGuards(t *testing.T) {
	s, uid, _ := attSetup(t)
	a, _ := uploadAtt(t, s, uid)
	referenceAtt(t, s, uid, a.ID)
	ageAtt(t, s, a.ID, 48)
	testdb.Require(t, len(staleKeys(t, s)) == 0, "referenced attachment must not be returned")
	testdb.Require(t, attExists(t, s, a.ID), "referenced attachment must stay")
}

func TestStorageKeysExist(t *testing.T) {
	s, a, b := attSetup(t)
	_, keyA := uploadAtt(t, s, a)
	_, keyB := uploadAtt(t, s, b)
	missing := uuid.NewString()
	rows, err := s.Pool.Query(context.Background(), `SELECT * FROM chat.storage_keys_exist($1)`, []string{keyA, missing, keyB})
	testdb.Require(t, err == nil, "call: %v", err)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	testdb.Require(t, err == nil, "collect: %v", err)
	slices.Sort(got)
	want := []string{keyA, keyB}
	slices.Sort(want)
	testdb.Require(t, slices.Equal(got, want), "got %v, want %v", got, want)
}

func TestStorageOwner_OneRow(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	var n int
	err := pool.QueryRow(ctx, `SELECT count(*) FROM chat.storage_owner`).Scan(&n)
	testdb.Require(t, err == nil && n == 1, "count=%d err=%v", n, err)
	_, err = pool.Exec(ctx, `INSERT INTO chat.storage_owner DEFAULT VALUES`)
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "insert: want 42501, got %v", err)
}

func TestAttachments_StorageKeyUnique(t *testing.T) {
	s, uid, _ := attSetup(t)
	_, key := uploadAtt(t, s, uid)
	_, err := testdb.Superuser(t, s.Pool).Exec(context.Background(),
		`INSERT INTO chat.attachments (user_id, content_type, size_bytes, sha256, storage_key) VALUES ($1, 'image/png', 1, 'x', $2)`, uid, key)
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "23505", "duplicate storage_key: want 23505, got %v", err)
}

func TestDeleteStaleAttachments_GraceEnforcedInDB(t *testing.T) {
	s, uid, _ := attSetup(t)
	a, _ := uploadAtt(t, s, uid)
	ageAtt(t, s, a.ID, 1)
	// 呼叫端傳入未來的截止時間，資料庫仍只刪超過 24 小時的附件。
	rows, err := s.Pool.Query(context.Background(), `SELECT * FROM chat.delete_stale_attachments(now() + interval '1 day', 1000)`)
	testdb.Require(t, err == nil, "call: %v", err)
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	testdb.Require(t, err == nil && len(keys) == 0, "keys=%v err=%v", keys, err)
	testdb.Require(t, attExists(t, s, a.ID), "recent attachment must stay")
}
