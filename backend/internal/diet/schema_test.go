package diet_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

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
			VALUES ($1, 'food', '燕麥', 100, 'g', 'label')`, a)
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
			VALUES ($1, 'food', '偷寫', 100, 'g', 'label')`, a)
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
			VALUES ($1, 'food', '罐頭', 100, 'g', 'label') RETURNING id`, uid).Scan(&id); err != nil {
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

const insertTFDA = `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source, external_id)
	VALUES (NULL, 'food', $1, 100, 'g', 'tfda', $2) RETURNING id`

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func TestFoodsKindCheck(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	insert := func(kind string) error {
		return db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
				VALUES ($1, $2, '食品', 100, 'g', 'user')`, uid, kind)
			return err
		})
	}
	for _, k := range []string{"packaged", "dish"} {
		testdb.Require(t, pgCode(insert(k)) == "23514", "kind %s 應違反 CHECK", k)
	}
	testdb.Require(t, insert("food") == nil, "kind food 應成功")
	testdb.Require(t, insert("recipe") == nil, "kind recipe 應成功")
}

func TestTFDARowsReadOnlyForApp(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	a, b := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	su := testdb.Superuser(t, pool)
	var id uuid.UUID
	testdb.Require(t, su.QueryRow(ctx, insertTFDA, "高麗菜", "A001").Scan(&id) == nil, "insert tfda")

	for _, u := range []uuid.UUID{a, b} {
		var n int
		err := db.WithUserTx(ctx, pool, u, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM diet.foods WHERE id = $1`, id).Scan(&n)
		})
		testdb.Require(t, err == nil && n == 1, "使用者應看得到共用食品: %v n=%d", err, n)
	}
	err := db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE diet.foods SET name = '改' WHERE id = $1`, id)
		if err != nil {
			return err
		}
		testdb.Require(t, tag.RowsAffected() == 0, "UPDATE 應影響 0 列")
		tag, err = tx.Exec(ctx, `DELETE FROM diet.foods WHERE id = $1`, id)
		if err != nil {
			return err
		}
		testdb.Require(t, tag.RowsAffected() == 0, "DELETE 應影響 0 列")
		return nil
	})
	testdb.Require(t, err == nil, "update/delete: %v", err)
	err = db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
			VALUES (NULL, 'food', '偷寫', 100, 'g', 'tfda')`)
		return err
	})
	testdb.Require(t, pgCode(err) == "42501", "插入共用列應被 RLS 擋下: %v", err)
}

func TestOwnerCanWriteOnlySharedFoods(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	a := testdb.NewUser(t, pool)
	var mine uuid.UUID
	err := db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
			VALUES ($1, 'food', '我的', 100, 'g', 'user') RETURNING id`, a).Scan(&mine)
	})
	testdb.Require(t, err == nil, "insert mine: %v", err)

	o := testdb.Owner(t, pool)
	var id uuid.UUID
	testdb.Require(t, o.QueryRow(ctx, insertTFDA, "菠菜", "A002").Scan(&id) == nil, "owner insert shared")
	tag, err := o.Exec(ctx, `UPDATE diet.foods SET category = '蔬菜類' WHERE id = $1`, id)
	testdb.Require(t, err == nil && tag.RowsAffected() == 1, "owner update shared: %v", err)
	tag, err = o.Exec(ctx, `UPDATE diet.foods SET name = '被改' WHERE id = $1`, mine)
	testdb.Require(t, err == nil && tag.RowsAffected() == 0, "owner 不可改使用者的食品: %v", err)
	_, err = o.Exec(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
		VALUES ($1, 'food', '塞入', 100, 'g', 'user')`, a)
	testdb.Require(t, pgCode(err) == "42501", "owner 不可寫入使用者的列: %v", err)
}

func TestSourceOwnerConsistency(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	su := testdb.Superuser(t, pool)
	_, err := su.Exec(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
		VALUES ($1, 'food', 'x', 100, 'g', 'tfda')`, uid)
	testdb.Require(t, pgCode(err) == "23514", "有擁有者的 tfda 應失敗: %v", err)
	_, err = su.Exec(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
		VALUES (NULL, 'food', 'x', 100, 'g', 'label')`)
	testdb.Require(t, pgCode(err) == "23514", "共用列非 tfda 應失敗: %v", err)
}

// componentFixture 建立一筆紀錄與一列明細；confirmed 決定事件是否已確認。
func componentFixture(t *testing.T, pool *pgxpool.Pool, uid uuid.UUID, confirmed bool) (entryID, compID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		var evID uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on)
			VALUES ($1, 'meal', 'draft', '2026-11-27') RETURNING id`, uid).Scan(&evID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO diet.meal_entries (user_id, event_id, eaten_at, name, source)
			VALUES ($1, $2, now(), '便當', 'breakdown') RETURNING id`, uid, evID).Scan(&entryID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO diet.meal_entry_components (entry_id, user_id, position, name, quantity, unit, source)
			VALUES ($1, $2, 0, '白飯', 1, '碗', 'estimate') RETURNING id`, entryID, uid).Scan(&compID); err != nil {
			return err
		}
		if confirmed {
			_, err := tx.Exec(ctx, `UPDATE core.events SET status = 'confirmed', confirmed_at = now() WHERE id = $1`, evID)
			return err
		}
		return nil
	})
	testdb.Require(t, err == nil, "fixture: %v", err)
	return
}

func TestComponentsDeleteOnlyDraft(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	del := func(id uuid.UUID) int64 {
		var n int64
		err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `DELETE FROM diet.meal_entry_components WHERE id = $1`, id)
			n = tag.RowsAffected()
			return err
		})
		testdb.Require(t, err == nil, "delete: %v", err)
		return n
	}
	_, confirmed := componentFixture(t, pool, uid, true)
	_, draft := componentFixture(t, pool, uid, false)
	testdb.Require(t, del(confirmed) == 0, "已確認事件的明細不可刪")
	testdb.Require(t, del(draft) == 1, "草稿事件的明細可刪")
}

func TestComponentPositionUniqueAmongCurrent(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	entry, _ := componentFixture(t, pool, uid, false)
	add := func(replaced string) error {
		return db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO diet.meal_entry_components (entry_id, user_id, position, name, quantity, unit, source, replaced_at)
				VALUES ($1, $2, 0, '白飯', 1, '碗', 'estimate', `+replaced+`)`, entry, uid)
			return err
		})
	}
	testdb.Require(t, pgCode(add("NULL")) == "23505", "同位置兩列目前明細應違反唯一")
	testdb.Require(t, add("now()") == nil, "已取代的明細可與目前明細同位置")
}

// 外鍵檢查不受 RLS 限制，換算單位與組合的組成要由政策確認上層食品是自己的；組成的食材可以是衛福部食品。
func TestChildrenOfSharedFoodRejected(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	su := testdb.Superuser(t, pool)
	var shared uuid.UUID
	testdb.Require(t, su.QueryRow(ctx, insertTFDA, "甘藍", "B001").Scan(&shared) == nil, "insert tfda")
	exec := func(sql string, args ...any) error {
		return db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		})
	}
	err := exec(`INSERT INTO diet.food_units (food_id, user_id, name, amount) VALUES ($1, $2, '顆', 800)`, shared, uid)
	testdb.Require(t, pgCode(err) == "42501", "共用食品不可加換算單位: %v", err)

	var mine uuid.UUID
	err = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
			VALUES ($1, 'food', '我的', 100, 'g', 'user') RETURNING id`, uid).Scan(&mine)
	})
	testdb.Require(t, err == nil, "insert mine: %v", err)
	err = exec(`INSERT INTO diet.recipe_ingredients (recipe_id, user_id, position, ingredient_id, quantity, unit)
		VALUES ($1, $2, 0, $3, 100, 'g')`, shared, uid, mine)
	testdb.Require(t, pgCode(err) == "42501", "共用食品不可加組成: %v", err)

	var recipe uuid.UUID
	err = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
			VALUES ($1, 'recipe', '炒甘藍', 1, '盤', 'user') RETURNING id`, uid).Scan(&recipe)
	})
	testdb.Require(t, err == nil, "insert recipe: %v", err)
	err = exec(`INSERT INTO diet.recipe_ingredients (recipe_id, user_id, position, ingredient_id, quantity, unit)
		VALUES ($1, $2, 0, $3, 100, 'g')`, recipe, uid, shared)
	testdb.Require(t, err == nil, "自己的組合可以用共用食品當食材: %v", err)
	err = exec(`INSERT INTO diet.food_units (food_id, user_id, name, amount) VALUES ($1, $2, '包', 50)`, mine, uid)
	testdb.Require(t, err == nil, "自己的食品可加換算單位: %v", err)
}
