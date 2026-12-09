package diet_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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
	r, ok := e.posted(es[0].ID)
	testdb.Require(t, ok, "not posted")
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
		{"unknown key", fmt.Sprintf(`[{"target_id":%q,"set":{"source":"user"}}]`, en.ID), "amendments[0].set.source"},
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
		ci, err = diet.ReapplyInput(e.ctx, tx, nd.ID, time.Date(2026, 11, 26, 20, 0, 0, 0, time.UTC))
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
		_, err := diet.ReapplyInput(e.ctx, tx, nd.ID, time.Now())
		return err
	})
	invalidField(t, err, "food_id")
}

// freeMeal 建立一筆沒有食物的紀錄：1 碗 650 kcal。
func freeMeal(e *mealEnv) entryOut {
	return e.confirmedMeal(`{"entries":[` + entry(`"name":"麵","quantity":"1","unit":"碗","nutrients":{"energy":"650"}`) + `]}`)[0]
}

func TestAmend_QuantityAndNutrientsTogether(t *testing.T) {
	e := newMealEnv(t)
	_, en := spaghettiMeal(t, e)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"3","nutrients":{"energy":"500"}}}]`, en.ID))
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok, "not posted")
	if r.foodID != nil || r.source != "user" || !dec(r.energy).Equal(dec("500")) || r.quantity == nil || !dec(*r.quantity).Equal(dec("3")) {
		t.Fatalf("got %+v", r)
	}
}

func TestAmend_NoFoodUnitOnlyDoesNotScale(t *testing.T) {
	e := newMealEnv(t)
	en := freeMeal(e)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"unit":"盤"}}]`, en.ID))
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok, "not posted")
	if !dec(r.energy).Equal(dec("650")) {
		t.Fatalf("energy %s", r.energy)
	}
}

func TestAmend_NoFoodQuantityAndOtherUnitDoesNotScale(t *testing.T) {
	e := newMealEnv(t)
	en := freeMeal(e)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"2","unit":"盤"}}]`, en.ID))
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok, "not posted")
	if !dec(r.energy).Equal(dec("650")) || r.quantity == nil || !dec(*r.quantity).Equal(dec("2")) {
		t.Fatalf("got %+v", r)
	}
}

type amendView struct {
	Amendments []struct {
		TargetID string         `json:"target_id"`
		Current  map[string]any `json:"current"`
		Preview  map[string]any `json:"preview"`
		Before   map[string]any `json:"before"`
	} `json:"amendments"`
}

func energyOf(m map[string]any) string {
	n, _ := m["nutrients"].(map[string]any)
	s, _ := n["energy"].(string)
	return s
}

func TestAmend_DraftPreviewAndConfirmedAfter(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	es := e.confirmedMeal(fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"麵線","food_id":%q,"quantity":"1","unit":"把"`, nd.ID))))
	in := noodle()
	in.Nutrients = diet.Nutrients{Energy: dec("400")}
	_, err := e.fs.Update(e.ctx, e.uid, nd.ID, in)
	testdb.Require(t, err == nil, "update food: %v", err)
	var ci events.CreateInput
	err = db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		var err error
		ci, err = diet.ReapplyInput(e.ctx, tx, nd.ID, time.Now())
		return err
	})
	testdb.Require(t, err == nil, "reapply: %v", err)
	ev, err := e.ev.CreateDraft(e.ctx, e.uid, ci)
	testdb.Require(t, err == nil, "create: %v", err)

	read := func(ev events.Event) amendView {
		var v amendView
		testdb.Require(t, json.Unmarshal(ev.Payload["diet"], &v) == nil && len(v.Amendments) == 1, "payload %s", ev.Payload["diet"])
		return v
	}
	v := read(ev)
	if a := v.Amendments[0]; a.TargetID != es[0].ID || !dec(energyOf(a.Current)).Equal(dec("315")) ||
		!dec(energyOf(a.Preview)).Equal(dec("360")) || a.Before != nil {
		t.Fatalf("draft view %+v", a)
	}
	got, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	if a := read(got).Amendments[0]; a.Current != nil || !dec(energyOf(a.Before)).Equal(dec("315")) ||
		!dec(energyOf(a.Preview)).Equal(dec("360")) {
		t.Fatalf("confirmed view %+v", a)
	}
}

func TestReapply_MoreThan500Entries(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	e.confirmedMeal(fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"麵線","food_id":%q,"quantity":"1","unit":"把"`, nd.ID))))
	// 以大量 INSERT 複製出 749 筆，共 750 筆引用此食物的已入帳紀錄。
	err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(e.ctx, `INSERT INTO diet.meal_entries (user_id, event_id, position, eaten_at, name, food_id, quantity, unit,
				energy, source)
			SELECT m.user_id, m.event_id, g, m.eaten_at - g * interval '1 hour', m.name, m.food_id, m.quantity, m.unit, m.energy, m.source
			FROM diet.meal_entries m, generate_series(1, 749) g WHERE m.food_id = $1`, nd.ID)
		return err
	})
	testdb.Require(t, err == nil, "seed: %v", err)
	in := noodle()
	in.Nutrients = diet.Nutrients{Energy: dec("400")}
	_, err = e.fs.Update(e.ctx, e.uid, nd.ID, in)
	testdb.Require(t, err == nil, "update food: %v", err)
	var ci events.CreateInput
	err = db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		var err error
		ci, err = diet.ReapplyInput(e.ctx, tx, nd.ID, time.Now())
		return err
	})
	testdb.Require(t, err == nil, "reapply: %v", err)
	ev, err := e.ev.CreateDraft(e.ctx, e.uid, ci)
	testdb.Require(t, err == nil, "create draft with many amendments: %v", err)
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	var n int
	err = db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT count(*) FROM diet.posted_meal_entries WHERE food_id = $1 AND energy = 360`, nd.ID).Scan(&n)
	})
	testdb.Require(t, err == nil && n == 750, "updated %d %v", n, err)
}

// 食物的單位被飲食紀錄（已入帳或草稿、未作廢）使用時，不能從單位中移除或改名；作廢後即可。
func TestFood_UpdateRejectsUnitInUseByMeals(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	es := e.confirmedMeal(fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"麵線","food_id":%q,"quantity":"1","unit":"把"`, nd.ID))))
	e.draft("meal", fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"麵線","food_id":%q,"quantity":"2","unit":"把"`, nd.ID))))

	in := noodle()
	in.Units = []diet.Unit{{Name: "束", Amount: dec("90")}}
	_, err := e.fs.Update(e.ctx, e.uid, nd.ID, in)
	invalidField(t, err, "units")
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Message == "此單位「把」已被 2 筆飲食紀錄使用", "message %v", err)

	// 基準單位被使用時改基準單位，錯誤在 base_unit
	e.confirmedMeal(fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"麵線","food_id":%q,"quantity":"50","unit":"g"`, nd.ID))))
	in2 := noodle()
	in2.BaseUnit = "kg"
	_, err = e.fs.Update(e.ctx, e.uid, nd.ID, in2)
	invalidField(t, err, "base_unit")

	// 單位保留時可以修改
	in3 := noodle()
	in3.Nutrients = diet.Nutrients{Energy: dec("360")}
	_, err = e.fs.Update(e.ctx, e.uid, nd.ID, in3)
	testdb.Require(t, err == nil, "update keeping units: %v", err)

	// 作廢的紀錄不算
	e.amend(fmt.Sprintf(`[{"target_id":%q,"void":true}]`, es[0].ID))
	_, err = e.fs.Update(e.ctx, e.uid, nd.ID, in)
	var ae2 *apperr.Error
	testdb.Require(t, errors.As(err, &ae2) && ae2.Message == "此單位「把」已被 1 筆飲食紀錄使用", "after void %v", err)
}

// 沒引用食品的紀錄改份量：營養等比例換算並四捨五入到小數 4 位。
func TestAmend_ProportionalRoundsTo4(t *testing.T) {
	e := newMealEnv(t)
	es := e.confirmedMeal(`{"entries":[` + entry(`"name":"麵","quantity":"3","unit":"碗","nutrients":{"energy":"10"}`) + `]}`)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"1"}}]`, es[0].ID))
	r, ok := e.posted(es[0].ID)
	testdb.Require(t, ok && dec(r.energy).Equal(dec("3.3333")), "energy %s", r.energy)
}

// 多項修改中第 2 項的目標不存在：錯誤指向 amendments[1]。
func TestAmend_MissingTargetKeepsIndex(t *testing.T) {
	e := newMealEnv(t)
	_, en := spaghettiMeal(t, e)
	_, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"name":"a"}},{"target_id":%q,"set":{"name":"b"}},{"target_id":%q,"set":{"name":"c"}}]`,
		en.ID, uuid.New(), en.ID))
	invalidField(t, err, "amendments[1].target_id")
}

// 同一提案先作廢、再修改同一筆：草稿時就回 conflict（與確認時相同地串接）。
func TestAmend_VoidThenUpdateSameEntryConflicts(t *testing.T) {
	e := newMealEnv(t)
	_, en := spaghettiMeal(t, e)
	_, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"void":true},{"target_id":%q,"set":{"name":"改名"}}]`, en.ID, en.ID))
	testdb.Require(t, isConflict(err), "want conflict, got %v", err)
}

// 草稿之後目標被另一個提案作廢：確認時回 conflict，且整個提案不生效。
func TestAmend_TargetVoidedAfterDraftRollsBack(t *testing.T) {
	e := newMealEnv(t)
	es := e.confirmedMeal(`{"entries":[` + entry(`"name":"麵","quantity":"1","unit":"碗","nutrients":{"energy":"600"}`) + `,` +
		entry(`"name":"湯","quantity":"1","unit":"碗","nutrients":{"energy":"100"}`) + `]}`)
	ev, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"2"}},{"target_id":%q,"set":{"name":"改名"}}]`, es[0].ID, es[1].ID))
	testdb.Require(t, err == nil, "draft: %v", err)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"void":true}]`, es[1].ID))
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, isConflict(err), "want conflict, got %v", err)
	r, ok := e.posted(es[0].ID)
	testdb.Require(t, ok && dec(r.energy).Equal(dec("600")), "first amendment should be rolled back: %+v", r)
}

// 同一提案修改同一筆兩次：第二次以第一次的結果為基礎。
func TestAmend_TwiceSameEntryChains(t *testing.T) {
	e := newMealEnv(t)
	es := e.confirmedMeal(`{"entries":[` + entry(`"name":"麵","quantity":"1","unit":"碗","nutrients":{"energy":"600"}`) + `]}`)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"2"}},{"target_id":%q,"set":{"quantity":"3"}}]`, es[0].ID, es[0].ID))
	r, ok := e.posted(es[0].ID)
	testdb.Require(t, ok && dec(r.energy).Equal(dec("1800")) && *r.quantity == "3", "row %+v", r)
}

// 3,000 筆紀錄的重新套用：結果正確，並記錄建立、讀取、確認的耗時。
func TestReapply_ThousandsOfEntries(t *testing.T) {
	if testing.Short() {
		t.Skip("略過大量資料測試")
	}
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	one := entry(fmt.Sprintf(`"name":"麵線","food_id":%q,"quantity":"1","unit":"把"`, nd.ID))
	batch := strings.TrimSuffix(strings.Repeat(one+",", 50), ",")
	for i := 0; i < 60; i++ {
		e.confirmedMeal(`{"entries":[` + batch + `]}`)
	}
	in := noodle()
	in.Nutrients = diet.Nutrients{Energy: dec("400")}
	_, err := e.fs.Update(e.ctx, e.uid, nd.ID, in)
	testdb.Require(t, err == nil, "update food: %v", err)

	start := time.Now()
	var ci events.CreateInput
	err = db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		var err error
		ci, err = diet.ReapplyInput(e.ctx, tx, nd.ID, time.Now())
		return err
	})
	testdb.Require(t, err == nil, "reapply input: %v", err)
	ev, err := e.ev.CreateDraft(e.ctx, e.uid, ci)
	testdb.Require(t, err == nil, "create: %v", err)
	created := time.Since(start)

	start = time.Now()
	_, err = e.ev.Get(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	read := time.Since(start)

	start = time.Now()
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	confirmed := time.Since(start)
	t.Logf("3000 筆：建立 %s、讀取 %s、確認 %s", created.Round(time.Millisecond), read.Round(time.Millisecond), confirmed.Round(time.Millisecond))

	var n, changes int
	err = db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		if err := tx.QueryRow(e.ctx, `SELECT count(*) FROM diet.posted_meal_entries WHERE food_id = $1 AND energy = 360`, nd.ID).Scan(&n); err != nil {
			return err
		}
		return tx.QueryRow(e.ctx, `SELECT count(*) FROM core.record_changes WHERE event_id = $1`, ev.ID).Scan(&changes)
	})
	testdb.Require(t, err == nil && n == 3000 && changes == 3000, "updated %d changes %d %v", n, changes, err)
}

// currentComponents 讀取紀錄目前的明細（replaced_at 為空），依順序。
func (e *mealEnv) currentComponents(entryID string) []componentOut {
	e.t.Helper()
	var out []componentOut
	err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(e.ctx, `SELECT name, quantity::text, unit, energy::text, source FROM diet.meal_entry_components
			WHERE entry_id = $1 AND replaced_at IS NULL ORDER BY position`, entryID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c componentOut
			var energy string
			if err := rows.Scan(&c.Name, &c.Quantity, &c.Unit, &energy, &c.Source); err != nil {
				return err
			}
			c.Nutrients = map[string]string{"energy": energy}
			out = append(out, c)
		}
		return rows.Err()
	})
	testdb.Require(e.t, err == nil, "components: %v", err)
	return out
}

// replacedComponents 以 superuser 計算紀錄已被取代的明細數。
func (e *mealEnv) replacedComponents(entryID string) int {
	e.t.Helper()
	var n int
	err := testdb.Superuser(e.t, e.pool).QueryRow(e.ctx, `SELECT count(*) FROM diet.meal_entry_components
		WHERE entry_id = $1 AND replaced_at IS NOT NULL`, entryID).Scan(&n)
	testdb.Require(e.t, err == nil, "replaced: %v", err)
	return n
}

// breakdownEntry 建立並確認炒高麗菜（三項明細，共 127.9 kcal）。
func breakdownEntry(t *testing.T, e *mealEnv) (entryOut, uuid.UUID, uuid.UUID) {
	cabbage, oil := tfdaVeg(t, e)
	return e.confirmedMeal(breakdownMeal(cabbage, oil))[0], cabbage, oil
}

func readAmendView(t *testing.T, ev events.Event) amendView {
	t.Helper()
	var v amendView
	testdb.Require(t, json.Unmarshal(ev.Payload["diet"], &v) == nil && len(v.Amendments) == 1, "payload %s", ev.Payload["diet"])
	return v
}

func TestAmendReplaceComponents(t *testing.T) {
	e := newMealEnv(t)
	en, cabbage, _ := breakdownEntry(t, e)
	ev, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"components":[
		{"name":"高麗菜","food_id":%q,"quantity":"200","unit":"g"},
		{"name":"蒜","quantity":"1","unit":"瓣","nutrients":{"energy":"4"},"source":"estimate"}]}}]`, en.ID, cabbage))
	testdb.Require(t, err == nil, "draft: %v", err)
	d := readAmendView(t, ev).Amendments[0]
	cur, _ := d.Current["components"].([]any)
	pre, _ := d.Preview["components"].([]any)
	testdb.Require(t, len(cur) == 3 && len(pre) == 2 && dec(energyOf(d.Preview)).Equal(dec("50")), "draft view %+v", d)

	got, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	cs := e.currentComponents(en.ID)
	testdb.Require(t, len(cs) == 2 && cs[0].Name == "高麗菜" && dec(cs[0].Nutrients["energy"]).Equal(dec("46")) && cs[1].Name == "蒜",
		"components %+v", cs)
	testdb.Require(t, e.replacedComponents(en.ID) == 3, "replaced %d", e.replacedComponents(en.ID))
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok && r.source == "breakdown" && r.foodID == nil && dec(r.energy).Equal(dec("50")), "posted %+v", r)
	a := readAmendView(t, got).Amendments[0]
	before, _ := a.Before["components"].([]any)
	after, _ := a.Preview["components"].([]any)
	testdb.Require(t, len(before) == 3 && len(after) == 2, "before %v after %v", a.Before["components"], a.Preview["components"])
	b0, _ := before[0].(map[string]any)
	testdb.Require(t, b0["name"] == "高麗菜" && b0["quantity"] == "150", "before[0] %v", b0)
}

func TestAmendComponentsAndNutrientsConflict(t *testing.T) {
	e := newMealEnv(t)
	en, cabbage, _ := breakdownEntry(t, e)
	_, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"nutrients":{"energy":"100"},
		"components":[{"name":"高麗菜","food_id":%q,"quantity":"200","unit":"g"}]}}]`, en.ID, cabbage))
	invalidField(t, err, "amendments[0].set.components")
}

func TestAmendClearComponents(t *testing.T) {
	e := newMealEnv(t)
	en, _, _ := breakdownEntry(t, e)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"components":[],"nutrients":{"energy":"300"}}}]`, en.ID))
	testdb.Require(t, len(e.currentComponents(en.ID)) == 0 && e.replacedComponents(en.ID) == 3, "components not cleared")
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok && r.source == "user" && r.foodID == nil && dec(r.energy).Equal(dec("300")), "posted %+v", r)
}

// 有明細的紀錄只給 nutrients（沒有 components: []）會讓明細與營養不一致；components: [] 也必須同時給 nutrients。
func TestAmendNutrientsOnBreakdownNeedsClear(t *testing.T) {
	e := newMealEnv(t)
	en, _, _ := breakdownEntry(t, e)
	_, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"nutrients":{"energy":"300"}}}]`, en.ID))
	invalidMsg(t, err, "amendments[0].set.components", clearMsg)
	_, err = e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"components":[]}}]`, en.ID))
	invalidMsg(t, err, "amendments[0].set.components", clearMsg)
}

const clearMsg = "有明細的紀錄改為直接營養時必須同時指定 nutrients 與空陣列的 components"

// 草稿驗證與確認相同地串接同一筆的修改：先給明細、再只給 nutrients，草稿時就回 invalid。
func TestAmendDraftChainsComponentsThenNutrients(t *testing.T) {
	e := newMealEnv(t)
	en := freeMeal(e)
	cabbage, _ := tfdaVeg(t, e)
	_, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"components":[{"name":"高麗菜","food_id":%q,"quantity":"100","unit":"g"}]}},
		{"target_id":%q,"set":{"nutrients":{"energy":"300"}}}]`, en.ID, cabbage, en.ID))
	invalidMsg(t, err, "amendments[1].set.components", clearMsg)
}

// 同一提案先取代明細、再改份量：預覽與確認都以取代後的明細等比例換算。
func TestAmendReplaceThenQuantityChains(t *testing.T) {
	e := newMealEnv(t)
	en, cabbage, _ := breakdownEntry(t, e)
	ev, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"components":[{"name":"高麗菜","food_id":%q,"quantity":"200","unit":"g"}]}},
		{"target_id":%q,"set":{"quantity":"2"}}]`, en.ID, cabbage, en.ID))
	testdb.Require(t, err == nil, "draft: %v", err)
	var v amendView
	testdb.Require(t, json.Unmarshal(ev.Payload["diet"], &v) == nil && len(v.Amendments) == 2, "payload %s", ev.Payload["diet"])
	testdb.Require(t, dec(energyOf(v.Amendments[1].Preview)).Equal(dec("92")) && dec(energyOf(v.Amendments[1].Current)).Equal(dec("127.9")),
		"preview %+v", v.Amendments[1])
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	cs := e.currentComponents(en.ID)
	testdb.Require(t, len(cs) == 1 && dec(cs[0].Quantity).Equal(dec("400")) && dec(cs[0].Nutrients["energy"]).Equal(dec("92")), "components %+v", cs)
	testdb.Require(t, e.replacedComponents(en.ID) == 4, "replaced %d", e.replacedComponents(en.ID))
	r, _ := e.posted(en.ID)
	testdb.Require(t, dec(r.energy).Equal(dec("92")), "energy %s", r.energy)
}

// 份量與目前相同：明細不重寫（id 不變、沒有被取代的列）。
func TestAmendSameQuantityKeepsComponents(t *testing.T) {
	e := newMealEnv(t)
	en, _, _ := breakdownEntry(t, e)
	ids := func() []string {
		var out []string
		err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
			rows, err := tx.Query(e.ctx, `SELECT id::text FROM diet.meal_entry_components WHERE entry_id = $1 AND replaced_at IS NULL ORDER BY position`, en.ID)
			if err != nil {
				return err
			}
			out, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		})
		testdb.Require(t, err == nil, "ids: %v", err)
		return out
	}
	before := ids()
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"1.0","note":"同份量"}}]`, en.ID))
	after := ids()
	testdb.Require(t, len(after) == 3 && strings.Join(after, ",") == strings.Join(before, ","), "before %v after %v", before, after)
	testdb.Require(t, e.replacedComponents(en.ID) == 0, "replaced %d", e.replacedComponents(en.ID))
}

// 改份量的預覽保留原明細 id；確認後換成新 id，舊列保留。
func TestAmendScalePreviewKeepsIDs(t *testing.T) {
	e := newMealEnv(t)
	en, _, _ := breakdownEntry(t, e)
	ev, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"2"}}]`, en.ID))
	testdb.Require(t, err == nil, "draft: %v", err)
	a := readAmendView(t, ev).Amendments[0]
	cur, _ := a.Current["components"].([]any)
	pre, _ := a.Preview["components"].([]any)
	testdb.Require(t, len(cur) == 3 && len(pre) == 3, "view %+v", a)
	for i := range cur {
		c, _ := cur[i].(map[string]any)
		p, _ := pre[i].(map[string]any)
		testdb.Require(t, c["id"] == p["id"], "id %d: %v vs %v", i, c["id"], p["id"])
	}
	got, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	b := readAmendView(t, got).Amendments[0]
	bc, _ := b.Before["components"].([]any)
	ac, _ := b.Preview["components"].([]any)
	b0, _ := bc[0].(map[string]any)
	a0, _ := ac[0].(map[string]any)
	testdb.Require(t, len(ac) == 3 && b0["id"] != a0["id"], "confirmed before %v after %v", b0, a0)
}

func TestAmendQuantityScalesComponents(t *testing.T) {
	e := newMealEnv(t)
	en, _, _ := breakdownEntry(t, e)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"2"}}]`, en.ID))
	cs := e.currentComponents(en.ID)
	testdb.Require(t, len(cs) == 3, "components %+v", cs)
	want := [][2]string{{"300", "69"}, {"20", "176.8"}, {"2", "10"}}
	for i, w := range want {
		testdb.Require(t, dec(cs[i].Quantity).Equal(dec(w[0])) && dec(cs[i].Nutrients["energy"]).Equal(dec(w[1])),
			"component %d %+v", i, cs[i])
	}
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok && r.source == "breakdown" && dec(r.energy).Equal(dec("255.8")) && r.quantity != nil && dec(*r.quantity).Equal(dec("2")),
		"posted %+v", r)
	testdb.Require(t, e.replacedComponents(en.ID) == 3, "replaced %d", e.replacedComponents(en.ID))
}

// 換算後各項四捨五入到 4 位，紀錄營養為換算後各項的加總。
func TestAmendQuantityScalesComponentsRounding(t *testing.T) {
	e := newMealEnv(t)
	en := e.confirmedMeal(fmt.Sprintf(`{"entries":[%s]}`, entry(`"name":"拼盤","quantity":"3","unit":"盤","components":[
		{"name":"甲","quantity":"1","unit":"份","nutrients":{"energy":"1"},"source":"estimate"},
		{"name":"乙","quantity":"1","unit":"份","nutrients":{"energy":"1"},"source":"estimate"}]`)))[0]
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"1"}}]`, en.ID))
	cs := e.currentComponents(en.ID)
	testdb.Require(t, len(cs) == 2 && dec(cs[0].Quantity).Equal(dec("0.3333")) && dec(cs[0].Nutrients["energy"]).Equal(dec("0.3333")),
		"components %+v", cs)
	r, _ := e.posted(en.ID)
	testdb.Require(t, dec(r.energy).Equal(dec("0.6666")), "energy %s", r.energy)
}

func TestAmendComponentsOnFoodEntry(t *testing.T) {
	e := newMealEnv(t)
	_, en := spaghettiMeal(t, e)
	cabbage, _ := tfdaVeg(t, e)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"components":[{"name":"高麗菜","food_id":%q,"quantity":"100","unit":"g"}]}}]`, en.ID, cabbage))
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok && r.foodID == nil && r.source == "breakdown" && dec(r.energy).Equal(dec("23")), "posted %+v", r)
	testdb.Require(t, len(e.currentComponents(en.ID)) == 1, "components %+v", e.currentComponents(en.ID))
}

// 明細已引用的封存食品可在修改時保留；新引用封存食品回 invalid。
func TestAmendComponentsArchivedFood(t *testing.T) {
	e := newMealEnv(t)
	en, cabbage, oil := breakdownEntry(t, e)
	other := tfdaFood(t, e.pool, "菠菜", "", "22")
	su := testdb.Superuser(t, e.pool)
	_, err := su.Exec(e.ctx, `UPDATE diet.foods SET status = 'archived' WHERE id = ANY($1)`, []uuid.UUID{cabbage, other})
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"components":[
		{"name":"高麗菜","food_id":%q,"quantity":"100","unit":"g"},{"name":"菠菜","food_id":%q,"quantity":"100","unit":"g"}]}}]`,
		en.ID, cabbage, other))
	invalidField(t, err, "amendments[0].set.components[1].food_id")
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"components":[
		{"name":"高麗菜","food_id":%q,"quantity":"100","unit":"g"},{"name":"大豆油","food_id":%q,"quantity":"5","unit":"g"}]}}]`,
		en.ID, cabbage, oil))
	r, _ := e.posted(en.ID)
	testdb.Require(t, dec(r.energy).Equal(dec("67.2")), "energy %s", r.energy)
}

func TestReapplyIgnoresComponents(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	e.confirmedMeal(fmt.Sprintf(`{"entries":[%s]}`, entry(fmt.Sprintf(`"name":"麵線羹","components":[
		{"name":"麵線","food_id":%q,"quantity":"1","unit":"把"}]`, nd.ID))))
	err := db.WithUserTx(e.ctx, e.pool, e.uid, func(tx pgx.Tx) error {
		_, err := diet.ReapplyInput(e.ctx, tx, nd.ID, time.Now())
		return err
	})
	invalidMsg(t, err, "food_id", "沒有引用這個食物的飲食紀錄")
}

// 整份取代明細時，id 對得上目前明細且 food_id、用量、單位都沒變的項目沿用原本的營養快照與來源；
// 有變動或沒有 id 的項目依目前的食品重算。預覽與確認結果相同。
func TestAmendReplaceComponentsKeepsUntouchedSnapshot(t *testing.T) {
	e := newMealEnv(t)
	en, cabbage, oil := breakdownEntry(t, e)
	cs := en.Components
	testdb.Require(t, len(cs) == 3, "components %+v", cs)
	su := testdb.Superuser(t, e.pool)
	_, err := su.Exec(e.ctx, `UPDATE diet.foods SET energy = CASE WHEN id = $1 THEN 30 ELSE 900 END WHERE id = ANY($2)`,
		cabbage, []uuid.UUID{cabbage, oil})
	testdb.Require(t, err == nil, "update foods: %v", err)
	ev, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"components":[
		{"id":%q,"name":"高麗菜","food_id":%q,"quantity":"150","unit":"g","source":"tfda"},
		{"id":%q,"name":"大豆油","food_id":%q,"quantity":"20","unit":"g","source":"tfda"},
		{"id":%q,"name":"醬油","quantity":"1","unit":"小匙","nutrients":{"energy":"5"},"source":"estimate"}]}}]`,
		en.ID, cs[0].ID, cabbage, cs[1].ID, oil, cs[2].ID))
	testdb.Require(t, err == nil, "draft: %v", err)
	// 34.5（沿用）+ 180（900 × 20 / 100）+ 5
	d := readAmendView(t, ev).Amendments[0]
	testdb.Require(t, dec(energyOf(d.Preview)).Equal(dec("219.5")), "preview energy %s", energyOf(d.Preview))
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	got := e.currentComponents(en.ID)
	testdb.Require(t, len(got) == 3 && dec(got[0].Nutrients["energy"]).Equal(dec("34.5")) && got[0].Source == "tfda" &&
		dec(got[1].Nutrients["energy"]).Equal(dec("180")), "components %+v", got)
	r, _ := e.posted(en.ID)
	testdb.Require(t, dec(r.energy).Equal(dec("219.5")), "energy %s", r.energy)

	// 沒有 id 的項目即使內容相同也依目前的食品重算：30 × 150 / 100 = 45。
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"components":[{"name":"高麗菜","food_id":%q,"quantity":"150","unit":"g"}]}}]`,
		en.ID, cabbage))
	got = e.currentComponents(en.ID)
	testdb.Require(t, len(got) == 1 && dec(got[0].Nutrients["energy"]).Equal(dec("45")), "components %+v", got)
}

// 提案草稿本身引用的食品在草稿建立後被停用（例如衛福部同步），確認時仍可使用。
func TestAmendConfirmAllowsFoodArchivedAfterDraft(t *testing.T) {
	e := newMealEnv(t)
	en, cabbage, _ := breakdownEntry(t, e)
	spinach := tfdaFood(t, e.pool, "菠菜", "", "22")
	ev, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"components":[
		{"name":"高麗菜","food_id":%q,"quantity":"100","unit":"g"},{"name":"菠菜","food_id":%q,"quantity":"100","unit":"g"}]}}]`,
		en.ID, cabbage, spinach))
	testdb.Require(t, err == nil, "draft: %v", err)
	su := testdb.Superuser(t, e.pool)
	_, err = su.Exec(e.ctx, `UPDATE diet.foods SET status = 'archived' WHERE id = $1`, spinach)
	testdb.Require(t, err == nil, "archive: %v", err)
	got, err := e.ev.Get(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	d := readAmendView(t, got).Amendments[0]
	testdb.Require(t, dec(energyOf(d.Preview)).Equal(dec("45")), "preview %+v", d.Preview)
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	r, _ := e.posted(en.ID)
	testdb.Require(t, dec(r.energy).Equal(dec("45")), "energy %s", r.energy)
}

// foodEntryOf 建立並確認一筆引用 foodID、100 g 的紀錄。
func foodEntryOf(e *mealEnv, foodID uuid.UUID, qty, unit string) entryOut {
	return e.confirmedMeal(fmt.Sprintf(`{"entries":[%s]}`,
		entry(fmt.Sprintf(`"name":"早餐","food_id":%q,"quantity":%q,"unit":%q`, foodID, qty, unit))))[0]
}

// draftPreview 建立修改提案草稿，回傳確認前的預覽。
func (e *mealEnv) draftPreview(amendments string) (events.Event, map[string]any) {
	e.t.Helper()
	ev, err := e.amendDraft(amendments)
	testdb.Require(e.t, err == nil, "draft: %v", err)
	return ev, readAmendView(e.t, ev).Amendments[0].Preview
}

// 換成另一個食品：營養依新食品與原份量重算，來源跟著新食品，預覽與確認一致。
func TestAmend_FoodIDSwitch(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	cabbage := tfdaFood(t, e.pool, "高麗菜", "", "23")
	en := foodEntryOf(e, nd.ID, "100", "g")
	ev, pre := e.draftPreview(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":%q}}]`, en.ID, cabbage))
	testdb.Require(t, dec(energyOf(pre)).Equal(dec("23")) && pre["source"] == "tfda" && pre["food_id"] == cabbage.String(), "preview %+v", pre)
	_, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok && r.foodID != nil && *r.foodID == cabbage && r.source == "tfda" && dec(r.energy).Equal(dec("23")), "posted %+v", r)
}

// 同時給份量與單位：依新食品的單位換算。
func TestAmend_FoodIDWithQuantity(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	can := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	en := foodEntryOf(e, nd.ID, "100", "g")
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":%q,"quantity":"2","unit":"份"}}]`, en.ID, can.ID))
	r, ok := e.posted(en.ID)
	// 2 份 × 85 g × 210 / 100 = 357
	testdb.Require(t, ok && r.foodID != nil && *r.foodID == can.ID && r.source == "label" && dec(r.energy).Equal(dec("357")), "posted %+v", r)
}

// food_id 為 null：取消引用，營養保留，來源為 user。
func TestAmend_FoodIDNull(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	en := foodEntryOf(e, nd.ID, "100", "g")
	_, pre := e.draftPreview(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":null}}]`, en.ID))
	testdb.Require(t, dec(energyOf(pre)).Equal(dec("350")) && pre["source"] == "user" && pre["food_id"] == nil, "preview %+v", pre)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":null}}]`, en.ID))
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok && r.foodID == nil && r.source == "user" && dec(r.energy).Equal(dec("350")), "posted %+v", r)
}

func TestAmend_FoodIDNullWithNutrients(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	en := foodEntryOf(e, nd.ID, "100", "g")
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":null,"nutrients":{"energy":"500"}}}]`, en.ID))
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok && r.foodID == nil && r.source == "user" && dec(r.energy).Equal(dec("500")), "posted %+v", r)
}

// 引用食品又指定 nutrients 互相矛盾。
func TestAmend_FoodIDAndNutrientsConflict(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	can := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	en := foodEntryOf(e, nd.ID, "100", "g")
	_, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":%q,"nutrients":{"energy":"1"}}}]`, en.ID, can.ID))
	invalidField(t, err, "amendments[0].set.food_id")
}

// 目標有拆解明細時，換引用食品必須同時給 components: []。
func TestAmend_FoodIDNeedsClearComponents(t *testing.T) {
	e := newMealEnv(t)
	en, _, _ := breakdownEntry(t, e)
	can := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	_, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":%q,"quantity":"100","unit":"g"}}]`, en.ID, can.ID))
	invalidMsg(t, err, "amendments[0].set.components", clearMsg)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":%q,"quantity":"100","unit":"g","components":[]}}]`, en.ID, can.ID))
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok && r.foodID != nil && *r.foodID == can.ID && dec(r.energy).Equal(dec("210")), "posted %+v", r)
	testdb.Require(t, len(e.currentComponents(en.ID)) == 0 && e.replacedComponents(en.ID) == 3, "components not cleared")
}

// 取消引用有明細的紀錄也要同時清空明細。
func TestAmend_FoodIDNullNeedsClearComponents(t *testing.T) {
	e := newMealEnv(t)
	en, _, _ := breakdownEntry(t, e)
	_, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":null}}]`, en.ID))
	invalidMsg(t, err, "amendments[0].set.components", clearMsg)
}

// 食品已封存、不存在或屬於他人都回「食品不存在」。
func TestAmend_FoodIDArchivedOrInvisible(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	can := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	other := testdb.NewUser(t, e.pool)
	theirs := mustCreate(t, e.fs, e.ctx, other, canned())
	en := foodEntryOf(e, nd.ID, "100", "g")
	_, err := testdb.Superuser(t, e.pool).Exec(e.ctx, `UPDATE diet.foods SET status = 'archived' WHERE id = $1`, can.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	for name, id := range map[string]uuid.UUID{"封存": can.ID, "他人": theirs.ID, "不存在": uuid.New()} {
		_, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":%q}}]`, en.ID, id))
		t.Run(name, func(t *testing.T) { invalidMsg(t, err, "amendments[0].set.food_id", "食品不存在") })
	}
}

// 原本引用的食品被封存後，只改份量或指定同一個食品仍可接受。
func TestAmend_OriginalArchivedFoodQuantityOnly(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	en := foodEntryOf(e, nd.ID, "100", "g")
	_, err := testdb.Superuser(t, e.pool).Exec(e.ctx, `UPDATE diet.foods SET status = 'archived' WHERE id = $1`, nd.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"200"}}]`, en.ID))
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok && dec(r.energy).Equal(dec("700")), "posted %+v", r)
	e.amend(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":%q}}]`, en.ID, nd.ID))
	r, ok = e.posted(en.ID)
	testdb.Require(t, ok && r.foodID != nil && *r.foodID == nd.ID && dec(r.energy).Equal(dec("700")), "posted %+v", r)
}

// 新食品沒有目前的單位。
func TestAmend_FoodIDUnknownUnit(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	can := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	en := foodEntryOf(e, nd.ID, "1", "把")
	_, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":%q}}]`, en.ID, can.ID))
	invalidField(t, err, "amendments[0].set.unit")
}

// 草稿建立後被引用的新食品才被封存，確認仍可套用。
func TestAmend_FoodIDConfirmAllowsArchivedAfterDraft(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	can := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	en := foodEntryOf(e, nd.ID, "100", "g")
	ev, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":%q}}]`, en.ID, can.ID))
	testdb.Require(t, err == nil, "draft: %v", err)
	_, err = testdb.Superuser(t, e.pool).Exec(e.ctx, `UPDATE diet.foods SET status = 'archived' WHERE id = $1`, can.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	// 原份量 100 g 改引用罐頭：100 g × 210 / 100 = 210，來源跟著食品。
	r, ok := e.posted(en.ID)
	testdb.Require(t, ok && r.foodID != nil && *r.foodID == can.ID && r.source == "label" && dec(r.energy).Equal(dec("210")), "posted %+v", r)
}

// 草稿引用的食品在建立後被封存，使用者在彈窗改另一項後整份替換草稿，未動的那項仍可保存與確認；
// 替換時新引入的封存食品仍拒絕。
func TestAmend_ReplaceDraftKeepsArchivedDraftRefs(t *testing.T) {
	e := newMealEnv(t)
	nd := mustCreate(t, e.fs, e.ctx, e.uid, noodle())
	can := mustCreate(t, e.fs, e.ctx, e.uid, canned())
	oi := canned()
	oi.Name = "鮪魚罐頭"
	other := mustCreate(t, e.fs, e.ctx, e.uid, oi)
	a := foodEntryOf(e, nd.ID, "100", "g")
	b := foodEntryOf(e, nd.ID, "100", "g")
	ev, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"food_id":%q}},{"target_id":%q,"set":{"quantity":"200"}}]`, a.ID, can.ID, b.ID))
	testdb.Require(t, err == nil, "draft: %v", err)
	_, err = testdb.Superuser(t, e.pool).Exec(e.ctx, `UPDATE diet.foods SET status = 'archived' WHERE id = ANY($1)`, []uuid.UUID{can.ID, other.ID})
	testdb.Require(t, err == nil, "archive: %v", err)

	_, err = e.ev.ReplaceDraft(e.ctx, e.uid, ev.ID, e.input("meal_amendment", fmt.Sprintf(
		`{"amendments":[{"target_id":%q,"set":{"food_id":%q}},{"target_id":%q,"set":{"quantity":"300"}}]}`, a.ID, can.ID, b.ID)))
	testdb.Require(t, err == nil, "replace: %v", err)

	_, err = e.ev.ReplaceDraft(e.ctx, e.uid, ev.ID, e.input("meal_amendment", fmt.Sprintf(
		`{"amendments":[{"target_id":%q,"set":{"food_id":%q}},{"target_id":%q,"set":{"food_id":%q}}]}`, a.ID, can.ID, b.ID, other.ID)))
	invalidMsg(t, err, "amendments[1].set.food_id", "食品不存在")

	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	ra, ok := e.posted(a.ID)
	testdb.Require(t, ok && ra.foodID != nil && *ra.foodID == can.ID, "posted a %+v", ra)
	// 300 g × 350 / 100 = 1050
	rb, ok := e.posted(b.ID)
	testdb.Require(t, ok && dec(rb.energy).Equal(dec("1050")), "posted b %+v", rb)
}

// 讀修改提案：current／before 附引用食品的名稱與來源。
func TestReadAmendments_FoodNameOwner(t *testing.T) {
	e := newMealEnv(t)
	soy := noodle()
	soy.Name = "無糖豆漿"
	mine := mustCreate(t, e.fs, e.ctx, e.uid, soy)
	cabbage := tfdaFood(t, e.pool, "高麗菜", "", "23")
	free := freeMeal(e)
	en := foodEntryOf(e, mine.ID, "100", "g")
	ev, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"200"}},{"target_id":%q,"set":{"quantity":"2"}}]`, en.ID, free.ID))
	testdb.Require(t, err == nil, "draft: %v", err)
	var v amendView
	testdb.Require(t, json.Unmarshal(ev.Payload["diet"], &v) == nil && len(v.Amendments) == 2, "payload %s", ev.Payload["diet"])
	c0, c1 := v.Amendments[0].Current, v.Amendments[1].Current
	testdb.Require(t, c0["food_name"] == "無糖豆漿" && c0["food_owner"] == "me", "mine %+v", c0)
	_, hasName := c1["food_name"]
	testdb.Require(t, hasName && c1["food_name"] == nil && c1["food_owner"] == nil, "free %+v", c1)

	// 衛福部食品
	tf := foodEntryOf(e, cabbage, "100", "g")
	ev2, err := e.amendDraft(fmt.Sprintf(`[{"target_id":%q,"set":{"quantity":"200"}}]`, tf.ID))
	testdb.Require(t, err == nil, "draft: %v", err)
	c := readAmendView(t, ev2).Amendments[0].Current
	testdb.Require(t, c["food_name"] == "高麗菜" && c["food_owner"] == "tfda", "tfda %+v", c)

	// 確認後 before 同樣附上。
	got, err := e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	var after amendView
	testdb.Require(t, json.Unmarshal(got.Payload["diet"], &after) == nil && len(after.Amendments) == 2, "payload %s", got.Payload["diet"])
	b := []map[string]any{}
	for _, a := range after.Amendments {
		b = append(b, a.Before)
	}
	testdb.Require(t, b[0]["food_name"] == "無糖豆漿" && b[0]["food_owner"] == "me" && b[1]["food_name"] == nil && b[1]["food_owner"] == nil, "before %+v", b)
	_, hasName = b[1]["food_name"]
	testdb.Require(t, hasName, "before 沒引用時也要有 food_name 欄位 %+v", b[1])
}
