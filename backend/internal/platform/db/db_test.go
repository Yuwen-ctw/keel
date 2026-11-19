package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ledger/internal/platform/db"
	"ledger/internal/platform/testdb"
)

func TestWithUserTx_RLSIsolatesUsers(t *testing.T) {
	pool := testdb.New(t)
	a, b := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	ctx := context.Background()
	var id uuid.UUID
	err := db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO core.events(user_id,kind,status,occurred_on)
			VALUES ($1,'general','draft','2026-11-01') RETURNING id`, a).Scan(&id)
	})
	testdb.Require(t, err == nil, "insert: %v", err)
	var n int
	_ = db.WithUserTx(ctx, pool, b, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM core.events WHERE id=$1`, id).Scan(&n)
	})
	testdb.Require(t, n == 0, "user B saw %d rows of user A", n)
}

func TestWithUserTx_CannotInsertForAnotherUser(t *testing.T) {
	pool := testdb.New(t)
	a, b := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	ctx := context.Background()
	err := db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO core.events(user_id,kind,status,occurred_on)
			VALUES ($1,'general','draft','2026-11-01')`, b)
		return err
	})
	testdb.Require(t, err != nil, "expected RLS error inserting for another user")
}

func TestWithUserTx_RollsBackOnError(t *testing.T) {
	pool := testdb.New(t)
	a := testdb.NewUser(t, pool)
	ctx := context.Background()
	boom := errors.New("boom")
	var id uuid.UUID
	err := db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO core.events(user_id,kind,status,occurred_on)
			VALUES ($1,'general','draft','2026-11-01') RETURNING id`, a).Scan(&id); err != nil {
			return err
		}
		return boom
	})
	testdb.Require(t, errors.Is(err, boom), "err = %v, want boom", err)
	var n int
	err = db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM core.events WHERE id=$1`, id).Scan(&n)
	})
	testdb.Require(t, err == nil && n == 0, "row exists after rollback: n=%d err=%v", n, err)
}
