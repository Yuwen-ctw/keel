package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"ledger/internal/platform/db"
	"ledger/internal/platform/testdb"
)

const insertEvent = `INSERT INTO core.events(user_id,kind,status,occurred_on)
	VALUES ($1,'general','draft','2026-11-01') RETURNING id`

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// seedEvent 為使用者 u 建立一筆事件，並回傳 id。
func seedEvent(t *testing.T, pool *pgxpool.Pool, u uuid.UUID) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	err := db.WithUserTx(ctx, pool, u, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, insertEvent, u).Scan(&id)
	})
	testdb.Require(t, err == nil, "insert: %v", err)
	return id
}

func countEvents(ctx context.Context, pool *pgxpool.Pool, u, id uuid.UUID) (int, error) {
	var n int
	err := db.WithUserTx(ctx, pool, u, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM core.events WHERE id=$1`, id).Scan(&n)
	})
	return n, err
}

func TestWithUserTx_RLSIsolatesUsers(t *testing.T) {
	pool := testdb.New(t)
	a, b := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	ctx := context.Background()
	id := seedEvent(t, pool, a)

	n, err := countEvents(ctx, pool, a, id)
	testdb.Require(t, err == nil && n == 1, "user A should see own row: n=%d err=%v", n, err)

	n, err = countEvents(ctx, pool, b, id)
	testdb.Require(t, err == nil, "user B query: %v", err)
	testdb.Require(t, n == 0, "user B saw %d rows of user A", n)
}

func TestWithUserTx_CannotInsertForAnotherUser(t *testing.T) {
	pool := testdb.New(t)
	a, b := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	ctx := context.Background()
	err := db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, insertEvent, b)
		return err
	})
	testdb.Require(t, err != nil, "expected RLS error inserting for another user")
	testdb.Require(t, pgCode(err) == "42501" && strings.Contains(err.Error(), "row-level security"),
		"expected RLS violation 42501, got: %v", err)
}

func TestWithUserTx_RollsBackOnError(t *testing.T) {
	pool := testdb.New(t)
	a := testdb.NewUser(t, pool)
	ctx := context.Background()
	boom := errors.New("boom")
	var id uuid.UUID
	err := db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, insertEvent, a).Scan(&id); err != nil {
			return err
		}
		return boom
	})
	testdb.Require(t, errors.Is(err, boom), "err = %v, want boom", err)
	n, err := countEvents(ctx, pool, a, id)
	testdb.Require(t, err == nil && n == 0, "row exists after rollback: n=%d err=%v", n, err)
}

func TestFailClosed_NoUserContext(t *testing.T) {
	pool := testdb.New(t)
	a := testdb.NewUser(t, pool)
	seedEvent(t, pool, a)
	var n int
	err := pool.QueryRow(context.Background(), `SELECT count(*) FROM core.events`).Scan(&n)
	testdb.Require(t, err != nil || n == 0, "query without app.user_id returned %d rows", n)
}

func TestAppRole_CannotDelete(t *testing.T) {
	pool := testdb.New(t)
	a := testdb.NewUser(t, pool)
	ctx := context.Background()
	id := seedEvent(t, pool, a)
	for _, tbl := range []string{"core.events", "core.record_changes"} {
		err := db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `DELETE FROM `+tbl)
			return err
		})
		testdb.Require(t, pgCode(err) == "42501", "DELETE %s: want 42501, got %v", tbl, err)
	}
	n, err := countEvents(ctx, pool, a, id)
	testdb.Require(t, err == nil && n == 1, "event should remain: n=%d err=%v", n, err)
}

func TestAppRole_CannotReadUsers(t *testing.T) {
	pool := testdb.New(t)
	testdb.NewUser(t, pool)
	var n int
	err := pool.QueryRow(context.Background(), `SELECT count(*) FROM core.users`).Scan(&n)
	testdb.Require(t, pgCode(err) == "42501", "SELECT core.users: want 42501, got %v", err)
}

func TestAppRole_CannotUpdateRecordChanges(t *testing.T) {
	pool := testdb.New(t)
	a := testdb.NewUser(t, pool)
	ctx := context.Background()
	id := seedEvent(t, pool, a)
	err := db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO core.record_changes(user_id,event_id,target_table,target_id)
			VALUES ($1,$2,'t',$3)`, a, id, uuid.New())
		return err
	})
	testdb.Require(t, err == nil, "insert record_changes: %v", err)
	err = db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE core.record_changes SET target_table='x'`)
		return err
	})
	testdb.Require(t, pgCode(err) == "42501", "UPDATE record_changes: want 42501, got %v", err)
}
