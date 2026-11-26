package diet_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func TestSchema_PostedViewUsesTaipeiDate(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	eatenAt := time.Date(2026, 11, 26, 16, 30, 0, 0, time.UTC)

	var evID uuid.UUID
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on)
			VALUES ($1, 'meal', 'draft', '2026-11-27') RETURNING id`, uid).Scan(&evID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO diet.meal_entries (user_id, event_id, eaten_at, name, energy, source)
			VALUES ($1, $2, $3, '宵夜', 300, 'user')`, uid, evID, eatenAt)
		return err
	})
	testdb.Require(t, err == nil, "insert draft: %v", err)

	count := func() int {
		var n int
		err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM diet.posted_meal_entries`).Scan(&n)
		})
		testdb.Require(t, err == nil, "count: %v", err)
		return n
	}
	testdb.Require(t, count() == 0, "草稿不應出現在 view")

	err = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE core.events SET status = 'confirmed', confirmed_at = now() WHERE id = $1`, evID)
		return err
	})
	testdb.Require(t, err == nil, "confirm: %v", err)

	var day time.Time
	err = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT eaten_on FROM diet.posted_meal_entries WHERE event_id = $1`, evID).Scan(&day)
	})
	testdb.Require(t, err == nil, "select view: %v", err)
	testdb.Require(t, day.Format("2006-01-02") == "2026-11-27", "eaten_on = %s", day)
}

func TestSchema_RLSIsolatesUsers(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	a := testdb.NewUser(t, pool)
	b := testdb.NewUser(t, pool)

	err := db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
			VALUES ($1, 'packaged', '燕麥', 100, 'g', 'label')`, a)
		return err
	})
	testdb.Require(t, err == nil, "insert: %v", err)

	count := func(uid uuid.UUID) int {
		var n int
		err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM diet.foods`).Scan(&n)
		})
		testdb.Require(t, err == nil, "count: %v", err)
		return n
	}
	testdb.Require(t, count(a) == 1 && count(b) == 0, "a=%d b=%d", count(a), count(b))

	err = db.WithUserTx(ctx, pool, b, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
			VALUES ($1, 'packaged', '偷寫', 100, 'g', 'label')`, a)
		return err
	})
	testdb.Require(t, err != nil, "B 不可替 A 寫入")
}

func TestSchema_TargetMinMaxCheck(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	insert := func(nutrient, min, max string) error {
		return db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO diet.nutrient_targets (user_id, nutrient, min, max)
				VALUES ($1, $2, NULLIF($3, '')::numeric, NULLIF($4, '')::numeric)`, uid, nutrient, min, max)
			return err
		})
	}
	testdb.Require(t, insert("sodium", "100", "50") != nil, "min > max 應失敗")
	testdb.Require(t, insert("sugar", "", "") != nil, "兩者皆空應失敗")
	testdb.Require(t, insert("protein", "50", "") == nil, "只設下限應成功")
}

func TestSchema_UnitCannotEqualBaseUnit(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		var id uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
			VALUES ($1, 'packaged', '罐頭', 100, 'g', 'label') RETURNING id`, uid).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO diet.food_units (food_id, user_id, name, amount) VALUES ($1, $2, 'g', 1)`, id, uid)
		return err
	})
	testdb.Require(t, err != nil, "單位等於基準單位應失敗")
}

func TestSchema_MealEntryDeleteDraftOnly(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	var evID uuid.UUID
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on)
			VALUES ($1, 'meal', 'draft', '2026-11-27') RETURNING id`, uid).Scan(&evID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO diet.meal_entries (user_id, event_id, eaten_at, name, source)
			VALUES ($1, $2, now(), '飯', 'user')`, uid, evID)
		return err
	})
	testdb.Require(t, err == nil, "insert: %v", err)
	err = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE core.events SET status = 'confirmed', confirmed_at = now() WHERE id = $1`, evID)
		return err
	})
	testdb.Require(t, err == nil, "confirm: %v", err)
	var n int64
	err = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM diet.meal_entries WHERE event_id = $1`, evID)
		n = tag.RowsAffected()
		return err
	})
	testdb.Require(t, err == nil && n == 0, "已確認的列不可刪除: n=%d err=%v", n, err)
}
