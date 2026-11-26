package diet_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

// confirmedMeal 建立並確認一個 meal 事件，回傳確認後的紀錄。
func (e *mealEnv) confirmedMeal(dietPayload string) []entryOut {
	e.t.Helper()
	ev := e.draft("meal", dietPayload)
	got, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(e.t, err == nil, "confirm meal: %v", err)
	return readMeal(e.t, got).Entries
}

func (e *mealEnv) amendDraft(amendments string) (events.Event, error) {
	return e.ev.CreateDraft(e.ctx, e.uid, e.input("meal_amendment", `{"amendments":`+amendments+`}`))
}

func (e *mealEnv) amend(amendments string) {
	e.t.Helper()
	ev, err := e.amendDraft(amendments)
	testdb.Require(e.t, err == nil, "amend draft: %v", err)
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(e.t, err == nil, "amend confirm: %v", err)
}

type postedRow struct {
	foodID   *uuid.UUID
	source   string
	energy   string
	quantity *string
}

// posted 讀 posted_meal_entries；作廢的紀錄查不到（found 為 false）。
func (e *mealEnv) posted(id string) (r postedRow, found bool) {
	e.t.Helper()
	err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		err := tx.QueryRow(e.ctx, `SELECT food_id, source, energy::text, quantity::text
			FROM diet.posted_meal_entries WHERE id = $1`, id).Scan(&r.foodID, &r.source, &r.energy, &r.quantity)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		found = err == nil
		return err
	})
	testdb.Require(e.t, err == nil, "posted: %v", err)
	return r, found
}

func spaghettiMeal(t *testing.T, e *mealEnv) (diet.Food, entryOut) {
	_, _, r := mustSpaghetti(t, e.fs, e.ctx, e.uid, "1")
	es := e.confirmedMeal(fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"肉醬麵","food_id":%q,"quantity":"1","unit":"碗"`, r.ID))))
	return r, es[0]
}

func TestAmend_QuantityRecomputesFromFood(t *testing.T) {
	e := newMealEnv(t)
	_, en := spaghettiMeal(t, e)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"2"}}]`, en.ID))
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok && r.foodID != nil, "posted %+v", r)
	if !dec(r.energy).Equal(dec("987")) {
		t.Fatalf("energy %s", r.energy)
	}
}

func TestAmend_NutrientsDetachFood(t *testing.T) {
	e := newMealEnv(t)
	_, en := spaghettiMeal(t, e)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"nutrients":{"energy":"500"}}}]`, en.ID))
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok, "not posted")
	if r.foodID != nil || r.source != "user" || !dec(r.energy).Equal(dec("500")) {
		t.Fatalf("got %+v", r)
	}
}

func TestAmend_NoFoodScalesProportionally(t *testing.T) {
	e := newMealEnv(t)
	es := e.confirmedMeal(`{"entries":[` + entry(`"name":"麵","quantity":"1","unit":"碗","nutrients":{"energy":"650"}`) + `]}`)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"2"}}]`, es[0].ID))
	r, _ := e.posted(es[0].ID)
	if !dec(r.energy).Equal(dec("1300")) {
		t.Fatalf("energy %s", r.energy)
	}
}

func TestAmend_VoidRemovesFromView(t *testing.T) {
	e := newMealEnv(t)
	_, en := spaghettiMeal(t, e)
	_, ok := e.posted(en.ID)
	testdb.Require(t, ok, "should be posted before void")
	e.amend(fmt.Sprintf(`[{"target_id":%q,"void":true}]`, en.ID))
	_, ok = e.posted(en.ID)
	testdb.Require(t, !ok, "still posted after void")
}

func TestAmend_WritesRecordChanges(t *testing.T) {
	e := newMealEnv(t)
	_, en := spaghettiMeal(t, e)
	ev, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"2","note":"加量"}}]`, en.ID))
	testdb.Require(t, err == nil, "draft: %v", err)
	count := func() int {
		var n int
		err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
			return tx.QueryRow(e.ctx, `SELECT count(*) FROM core.record_changes WHERE event_id = $1`, ev.ID).Scan(&n)
		})
		testdb.Require(t, err == nil, "count: %v", err)
		return n
	}
	testdb.Require(t, count() == 0, "record_changes written for draft")
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	testdb.Require(t, count() == 1, "want 1 record_change, got %d", count())
	var table string
	var before, after map[string]any
	err = db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT target_table, before, after FROM core.record_changes WHERE event_id = $1`, ev.ID).
			Scan(&table, &before, &after)
	})
	testdb.Require(t, err == nil, "read change: %v", err)
	nb, na := before["nutrients"].(map[string]any), after["nutrients"].(map[string]any)
	if table != "diet.meal_entries" || before["quantity"] != "1" || after["quantity"] != "2" ||
		!dec(nb["energy"].(string)).Equal(dec("493.5")) || !dec(na["energy"].(string)).Equal(dec("987")) ||
		before["note"] != nil || after["note"] != "加量" {
		t.Fatalf("table %s before %v after %v", table, before, after)
	}
	// before 也存進提案列。
	var saved []byte
	err = db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT before FROM diet.meal_amendments WHERE event_id = $1`, ev.ID).Scan(&saved)
	})
	testdb.Require(t, err == nil && len(saved) > 0, "saved before: %v", err)
}

func isConflict(err error) bool {
	var ae *apperr.Error
	return errors.As(err, &ae) && ae.Code == "conflict"
}

func TestAmend_TargetAlreadyVoided(t *testing.T) {
	e := newMealEnv(t)
	_, en := spaghettiMeal(t, e)
	a := fmt.Sprintf(`[{"target_id":%q,"void":true}]`, en.ID)
	first, err := e.amendDraft(a)
	testdb.Require(t, err == nil, "draft 1: %v", err)
	second, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"name":"改名"}}]`, en.ID))
	testdb.Require(t, err == nil, "draft 2: %v", err)
	_, err = e.ev.Confirm(e.ctx, e.uid, first.ID)
	testdb.Require(t, err == nil, "confirm 1: %v", err)
	_, err = e.ev.Confirm(e.ctx, e.uid, second.ID)
	testdb.Require(t, isConflict(err), "confirm 2 want conflict, got %v", err)
	_, err = e.amendDraft(a)
	testdb.Require(t, isConflict(err), "new draft want conflict, got %v", err)
}

func TestAmend_DraftValidation(t *testing.T) {
	e := newMealEnv(t)
	_, en := spaghettiMeal(t, e)
	cases := []struct{ name, body, field string }{
		{"unknown key", fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":null}}]`, en.ID), "amendments[0].set.food_id"},
		{"unknown target", fmt.Sprintf(`[{"target_id":%q,"set":{"name":"x"}}]`, uuid.New()), "amendments[0].target_id"},
		{"bad unit", fmt.Sprintf(`[{"target_id":%q,"set":{"unit":"盒"}}]`, en.ID), "amendments[0].set.unit"},
		{"null name", fmt.Sprintf(`[{"target_id":%q,"set":{"name":null}}]`, en.ID), "amendments[0].set.name"},
		{"zero qty", fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"0"}}]`, en.ID), "amendments[0].set.quantity"},
		{"nothing", fmt.Sprintf(`[{"target_id":%q}]`, en.ID), "amendments[0]"},
	}
	for _, c := range cases {
		_, err := e.amendDraft(c.body)
		t.Run(c.name, func(t *testing.T) { invalidField(t, err, c.field) })
	}
	// 他人的紀錄看不到。
	other := &mealEnv{t: t, ctx: e.ctx, pool: e.pool, uid: testdb.NewUser(t, e.pool), ev: e.ev, fs: e.fs}
	_, err := other.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"name":"x"}}]`, en.ID))
	invalidField(t, err, "amendments[0].target_id")
}

func TestAmend_EmptyCannotConfirm(t *testing.T) {
	e := newMealEnv(t)
	ev, err := e.amendDraft(`[]`)
	testdb.Require(t, err == nil, "draft: %v", err)
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	invalidField(t, err, "amendments")
}

func TestAmend_AmendmentsOnlyInAmendmentKind(t *testing.T) {
	e := newMealEnv(t)
	_, err := e.ev.CreateDraft(e.ctx, e.uid, e.input("general", `{"amendments":[{"target_id":"`+uuid.NewString()+`","void":true}]}`))
	invalidField(t, err, "amendments")
}

func TestReapply_UsesCurrentFood(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	es := e.confirmedMeal(fmt.Sprintf(`{"entries":[%s,%s]}`,
		entry(fmt.Sprintf(`"name":"麵線","food_id":%q,"quantity":"1","unit":"把"`, nd.ID)),
		entry(fmt.Sprintf(`"name":"麵線2","food_id":%q,"quantity":"2","unit":"把"`, nd.ID))))
	// 第二筆改用自訂營養，與食物脫鉤。
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"nutrients":{"energy":"100"}}}]`, es[1].ID))
	n, err := e.fs.EntriesUsing(e.ctx, e.uid, nd.ID)
	testdb.Require(t, err == nil && n == 1, "EntriesUsing %d %v", n, err)

	in := noodle()
	in.Nutrients = diet.Nutrients{Energy: dec("400")}
	_, err = e.fs.Update(e.ctx, e.uid, nd.ID, in)
	testdb.Require(t, err == nil, "update food: %v", err)

	var ci events.CreateInput
	err = db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		var err error
		ci, err = diet.ReapplyInput(e.ctx, tx, e.uid, nd.ID, time.Date(2026, 11, 26, 20, 0, 0, 0, time.UTC))
		return err
	})
	testdb.Require(t, err == nil, "reapply input: %v", err)
	testdb.Require(t, ci.Kind == "meal_amendment" && ci.OccurredOn == "2026-11-27", "input %+v", ci)
	var p struct {
		Amendments []struct {
			TargetID string                     `json:"target_id"`
			Set      map[string]json.RawMessage `json:"set"`
		} `json:"amendments"`
	}
	testdb.Require(t, json.Unmarshal(ci.Payload["diet"], &p) == nil && len(p.Amendments) == 1 &&
		p.Amendments[0].TargetID == es[0].ID, "payload %s", ci.Payload["diet"])

	ev, err := e.ev.CreateDraft(e.ctx, e.uid, ci)
	testdb.Require(t, err == nil, "create: %v", err)
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	r0, _ := e.posted(es[0].ID)
	r1, _ := e.posted(es[1].ID)
	if !dec(r0.energy).Equal(dec("360")) || r0.foodID == nil || !dec(r1.energy).Equal(dec("100")) {
		t.Fatalf("r0 %+v r1 %+v", r0, r1)
	}
}

func TestReapply_NoEntries(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		_, err := diet.ReapplyInput(e.ctx, tx, e.uid, nd.ID, time.Now())
		return err
	})
	invalidField(t, err, "food_id")
}
