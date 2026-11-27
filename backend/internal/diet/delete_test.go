package diet_test

import (
	"errors"
	"fmt"
	"testing"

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
