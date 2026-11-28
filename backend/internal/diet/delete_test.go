package diet_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/diet"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func wantFoodConflict(t *testing.T, err error, msg string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "conflict" && ae.Message == msg, "want conflict %q, got %v", msg, err)
}

func TestDeleteFood_Unused(t *testing.T) {
	e := newMealEnv(t)
	f := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	r := mustCreate(t, e.fs, e.ctx, e.uid, recipeIn("湯麵", "1", diet.Ingredient{FoodID: nd.ID, Quantity: dec("1"), Unit: "把"}))
	testdb.Require(t, e.fs.Delete(e.ctx, e.uid, f.ID) == nil, "delete packaged with units")
	testdb.Require(t, e.fs.Delete(e.ctx, e.uid, r.ID) == nil, "delete recipe with ingredients")
	_, err := e.fs.Get(e.ctx, e.uid, f.ID)
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "not_found", "after delete: %v", err)
	// 料理刪除後，原本的食材就沒有被使用
	testdb.Require(t, e.fs.Delete(e.ctx, e.uid, nd.ID) == nil, "delete former ingredient")

	other := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	err = e.fs.Delete(e.ctx, testdb.NewUser(t, e.pool), other.ID)
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "not_found", "other user: %v", err)
}

func TestDeleteFood_Blocked(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	mustCreate(t, e.fs, e.ctx, e.uid, recipeIn("湯麵", "1", diet.Ingredient{FoodID: nd.ID, Quantity: dec("1"), Unit: "把"}))
	wantFoodConflict(t, e.fs.Delete(e.ctx, e.uid, nd.ID), "有料理使用此食物，無法刪除")

	logged := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	ev := e.draft("meal", fmt.Sprintf(`{"entries":[%s]}`, entry(fmt.Sprintf(`"name":"罐頭","food_id":"%s","quantity":"1","unit":"罐"`, logged.ID))))
	wantFoodConflict(t, e.fs.Delete(e.ctx, e.uid, logged.ID), "有草稿使用此食物，請先確認或捨棄草稿")
	_, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	wantFoodConflict(t, e.fs.Delete(e.ctx, e.uid, logged.ID), "已有紀錄使用此食物，無法刪除")
}

func TestDeleteFood_DiscardedDraftDoesNotBlock(t *testing.T) {
	e := newMealEnv(t)
	f := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	ev := e.draft("meal", fmt.Sprintf(`{"entries":[%s]}`, entry(fmt.Sprintf(`"name":"罐頭","food_id":"%s","quantity":"1","unit":"罐"`, f.ID))))
	testdb.Require(t, e.ev.Discard(e.ctx, e.uid, ev.ID) == nil, "discard")
	testdb.Require(t, e.fs.Delete(e.ctx, e.uid, f.ID) == nil, "delete")
	var n int
	var nullFood bool
	err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT count(*), bool_and(food_id IS NULL AND energy > 0) FROM diet.meal_entries WHERE event_id=$1`, ev.ID).Scan(&n, &nullFood)
	})
	testdb.Require(t, err == nil && n == 1 && nullFood, "entry kept with null food: n=%d %v %v", n, nullFood, err)
}

// componentUsing 建立一筆事件（status 為 draft、confirmed 或 discarded）與紀錄，紀錄底下一列明細引用 foodID。
func componentUsing(t *testing.T, e *mealEnv, foodID uuid.UUID, status string) uuid.UUID {
	t.Helper()
	var compID uuid.UUID
	err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		var evID, entryID uuid.UUID
		if err := tx.QueryRow(e.ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on)
			VALUES ($1, 'meal', 'draft', '2026-11-27') RETURNING id`, e.uid).Scan(&evID); err != nil {
			return err
		}
		if err := tx.QueryRow(e.ctx, `INSERT INTO diet.meal_entries (user_id, event_id, eaten_at, name, energy, source)
			VALUES ($1, $2, now(), '便當', 357, 'breakdown') RETURNING id`, e.uid, evID).Scan(&entryID); err != nil {
			return err
		}
		if err := tx.QueryRow(e.ctx, `INSERT INTO diet.meal_entry_components (entry_id, user_id, position, name, food_id, quantity, unit, energy, source)
			VALUES ($1, $2, 0, '肉醬', $3, 1, '罐', 357, 'label') RETURNING id`, entryID, e.uid, foodID).Scan(&compID); err != nil {
			return err
		}
		switch status {
		case "confirmed":
			_, err := tx.Exec(e.ctx, `UPDATE core.events SET status = 'confirmed', confirmed_at = now() WHERE id = $1`, evID)
			return err
		case "discarded":
			_, err := tx.Exec(e.ctx, `UPDATE core.events SET status = 'discarded' WHERE id = $1`, evID)
			return err
		}
		return nil
	})
	testdb.Require(t, err == nil, "component fixture: %v", err)
	return compID
}

func TestDeleteBlockedByComponent(t *testing.T) {
	e := newMealEnv(t)
	const msg = "此食物正在被飲食紀錄的明細使用，無法刪除"
	confirmed := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	componentUsing(t, e, confirmed.ID, "confirmed")
	wantFoodConflict(t, e.fs.Delete(e.ctx, e.uid, confirmed.ID), msg)

	draft := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	componentUsing(t, e, draft.ID, "draft")
	wantFoodConflict(t, e.fs.Delete(e.ctx, e.uid, draft.ID), msg)

	discarded := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	comp := componentUsing(t, e, discarded.ID, "discarded")
	testdb.Require(t, e.fs.Delete(e.ctx, e.uid, discarded.ID) == nil, "已捨棄草稿的明細不擋刪除")
	var nullFood bool
	err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT food_id IS NULL FROM diet.meal_entry_components WHERE id = $1`, comp).Scan(&nullFood)
	})
	testdb.Require(t, err == nil && nullFood, "已捨棄草稿的明細 food_id 應清空: %v %v", nullFood, err)
}

// 只被已取代的明細（修改提案前的歷史）引用時，同樣回明細使用中的訊息。
func TestDeleteBlockedByReplacedComponent(t *testing.T) {
	e := newMealEnv(t)
	f := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	comp := componentUsing(t, e, f.ID, "confirmed")
	err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(e.ctx, `UPDATE diet.meal_entry_components SET replaced_at = now() WHERE id = $1`, comp)
		return err
	})
	testdb.Require(t, err == nil, "replace: %v", err)
	wantFoodConflict(t, e.fs.Delete(e.ctx, e.uid, f.ID), "此食物正在被飲食紀錄的明細使用，無法刪除")
}
