package nutrition_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/nutrition"
	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/finance"
	"keel/internal/platform/apperr"
	"keel/internal/platform/testdb"
)

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	ctx  context.Context
	uid  uuid.UUID
	ev   *events.Service
	ts   *diet.TargetService
	svc  *nutrition.Service
}

func newEnv(t *testing.T) *env {
	pool := testdb.New(t)
	return &env{t: t, pool: pool, ctx: context.Background(), uid: testdb.NewUser(t, pool),
		ev:  &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}, diet.Module{}}},
		ts:  &diet.TargetService{Pool: pool},
		svc: &nutrition.Service{Pool: pool}}
}

// meal 建立一個單筆紀錄的飲食事件；confirm 為 false 時保持草稿。
func (e *env) meal(at, energy, protein string, confirm bool) {
	e.t.Helper()
	payload := fmt.Sprintf(`{"entries":[{"eaten_at":%q,"meal_tag":"lunch","source":"estimate","name":"餐","nutrients":{"energy":%q,"protein":%q}}]}`, at, energy, protein)
	ev, err := e.ev.CreateDraft(e.ctx, e.uid, events.CreateInput{Kind: "meal", OccurredOn: at[:10],
		Payload: map[string]json.RawMessage{"diet": json.RawMessage(payload)}})
	testdb.Require(e.t, err == nil, "draft: %v", err)
	if confirm {
		_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
		testdb.Require(e.t, err == nil, "confirm: %v", err)
	}
}

func (e *env) summary(from, to, period string) nutrition.Result {
	e.t.Helper()
	r, err := e.svc.Summary(e.ctx, e.uid, nutrition.Query{From: from, To: to, Period: period})
	testdb.Require(e.t, err == nil, "summary: %v", err)
	return r
}

func (e *env) target(n string, min, max string) {
	e.t.Helper()
	t := diet.Target{Nutrient: n}
	if min != "" {
		d := dec(min)
		t.Min = &d
	}
	if max != "" {
		d := dec(max)
		t.Max = &d
	}
	testdb.Require(e.t, e.ts.Set(e.ctx, e.uid, t) == nil, "set target")
}

func TestSummary_DayTotals(t *testing.T) {
	e := newEnv(t)
	e.meal("2026-11-25T08:00:00+08:00", "420", "0", true)
	e.meal("2026-11-25T19:00:00+08:00", "1000", "0", true)
	r := e.summary("2026-11-25", "2026-11-25", "day")
	testdb.Require(t, len(r.Groups) == 1 && r.Groups[0].Values.Energy.Equal(dec("1420")) &&
		r.Groups[0].Days == 1 && r.Groups[0].RecordedDays == 1, "%+v", r.Groups)
}

func TestSummary_EmptyDayIsZeroAndUnder(t *testing.T) {
	e := newEnv(t)
	e.target("protein", "90", "")
	e.meal("2026-11-25T08:00:00+08:00", "400", "100", true)
	r := e.summary("2026-11-24", "2026-11-25", "day")
	g := r.Groups[0]
	testdb.Require(t, g.Key == "2026-11-24" && g.Values.Protein.IsZero() && g.RecordedDays == 0 &&
		g.Breaches["protein"].Under == 1, "%+v", g)
	testdb.Require(t, r.Groups[1].Breaches["protein"].Under == 0, "%+v", r.Groups[1])
	testdb.Require(t, len(r.Targets) == 1, "targets %+v", r.Targets)
}

func TestSummary_WeekAverageIncludesEmptyDays(t *testing.T) {
	e := newEnv(t)
	e.meal("2026-11-25T12:00:00+08:00", "1400", "0", true)
	r := e.summary("2026-11-23", "2026-11-29", "week")
	testdb.Require(t, len(r.Groups) == 1, "%+v", r.Groups)
	g := r.Groups[0]
	testdb.Require(t, g.Key == "2026-11-23" && g.Days == 7 && g.RecordedDays == 1 && g.Values.Energy.Equal(dec("200")), "%+v", g)
}

func TestSummary_PartialWeekAtEdge(t *testing.T) {
	e := newEnv(t)
	e.target("energy", "", "800")
	e.target("protein", "50", "")
	e.meal("2026-11-24T12:00:00+08:00", "5000", "0", true) // 區間外，不計
	e.meal("2026-11-27T12:00:00+08:00", "1000", "0", true)
	r := e.summary("2026-11-26", "2026-11-30", "week")
	testdb.Require(t, len(r.Groups) == 2, "%+v", r.Groups)
	a, b := r.Groups[0], r.Groups[1]
	testdb.Require(t, a.Key == "2026-11-23" && a.From == "2026-11-26" && a.To == "2026-11-29" && a.Days == 4, "%+v", a)
	// 平均以交集的 4 天為分母（1000 ÷ 4），超標與不足的天數也只在這 4 天內計算
	testdb.Require(t, a.RecordedDays == 1 && a.Values.Energy.Equal(dec("250")), "%+v", a)
	testdb.Require(t, a.Breaches["energy"].Over == 1 && a.Breaches["protein"].Under == 4, "%+v", a.Breaches)
	testdb.Require(t, b.Key == "2026-11-30" && b.Days == 1, "%+v", b)
}

func TestSummary_MonthBreachCounts(t *testing.T) {
	e := newEnv(t)
	e.target("energy", "", "1800")
	for d := 1; d <= 6; d++ {
		e.meal(fmt.Sprintf("2026-11-%02dT12:00:00+08:00", d), "2000", "0", true)
	}
	e.meal("2026-11-07T12:00:00+08:00", "1800", "0", true)
	r := e.summary("2026-11-01", "2026-11-30", "month")
	testdb.Require(t, len(r.Groups) == 1, "%+v", r.Groups)
	g := r.Groups[0]
	testdb.Require(t, g.Key == "2026-11" && g.Days == 30 && g.Breaches["energy"].Over == 6 && g.Breaches["energy"].Under == 0, "%+v", g)
}

func TestSummary_TaipeiDayBoundary(t *testing.T) {
	e := newEnv(t)
	e.meal("2026-11-26T00:30:00+08:00", "500", "0", true)
	r := e.summary("2026-11-25", "2026-11-26", "day")
	testdb.Require(t, r.Groups[0].Values.Energy.IsZero() && r.Groups[1].Values.Energy.Equal(dec("500")), "%+v", r.Groups)
}

func TestSummary_ExcludesDrafts(t *testing.T) {
	e := newEnv(t)
	e.meal("2026-11-26T12:00:00+08:00", "500", "0", false)
	r := e.summary("2026-11-26", "2026-11-26", "day")
	testdb.Require(t, r.Groups[0].Values.Energy.IsZero() && r.Groups[0].RecordedDays == 0, "%+v", r.Groups)
}

func TestSummary_Validation(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		q     nutrition.Query
		field string
	}{
		{nutrition.Query{From: "x", To: "2026-11-26", Period: "day"}, "from"},
		{nutrition.Query{From: "2026-11-26", To: "2026-11-25", Period: "day"}, "from"},
		{nutrition.Query{From: "2025-01-01", To: "2026-11-26", Period: "day"}, "to"},
		{nutrition.Query{From: "2026-11-01", To: "2026-11-26", Period: "year"}, "period"},
	}
	for _, c := range cases {
		_, err := e.svc.Summary(e.ctx, e.uid, c.q)
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Code != "invalid" || ae.Field != c.field {
			t.Fatalf("%+v: want invalid(%s), got %v", c.q, c.field, err)
		}
	}
}

func TestSummary_VoidedExcluded(t *testing.T) {
	e := newEnv(t)
	e.meal("2026-11-25T12:00:00+08:00", "500", "0", true)
	e.meal("2026-11-25T18:00:00+08:00", "300", "0", true)
	list, err := (&diet.MealService{Pool: e.pool}).List(e.ctx, e.uid, diet.MealQuery{From: "2026-11-01", To: "2026-11-30"})
	testdb.Require(t, err == nil && len(list) == 2, "list %+v %v", list, err)
	amend := fmt.Sprintf(`{"amendments":[{"target_id":%q,"void":true}]}`, list[0].ID)
	ev, err := e.ev.CreateDraft(e.ctx, e.uid, events.CreateInput{Kind: "meal_amendment", OccurredOn: "2026-11-25",
		Payload: map[string]json.RawMessage{"diet": json.RawMessage(amend)}})
	testdb.Require(t, err == nil, "amend draft: %v", err)
	_, err = e.ev.Confirm(e.ctx, e.uid, ev.ID)
	testdb.Require(t, err == nil, "amend confirm: %v", err)
	r := e.summary("2026-11-25", "2026-11-25", "day")
	testdb.Require(t, r.Groups[0].Values.Energy.Equal(dec("300")), "%+v", r.Groups[0])
}

func TestSummary_MinAndMaxBothCount(t *testing.T) {
	e := newEnv(t)
	e.target("energy", "1000", "2000")
	e.meal("2026-11-23T12:00:00+08:00", "500", "0", true)  // 低於下限
	e.meal("2026-11-24T12:00:00+08:00", "1500", "0", true) // 範圍內
	e.meal("2026-11-25T12:00:00+08:00", "2500", "0", true) // 高於上限
	r := e.summary("2026-11-23", "2026-11-25", "week")
	b := r.Groups[0].Breaches["energy"]
	testdb.Require(t, b.Over == 1 && b.Under == 1, "%+v", b)
}

func TestSummary_JSONValuesAreClean(t *testing.T) {
	e := newEnv(t)
	e.meal("2026-11-25T12:00:00+08:00", "1420", "0", true)
	b, err := json.Marshal(e.summary("2026-11-25", "2026-11-25", "day"))
	testdb.Require(t, err == nil && strings.Contains(string(b), `"energy":"1420"`), "day json %s", b)

	e2 := newEnv(t)
	e2.meal("2026-11-25T12:00:00+08:00", "863.625", "0", true)
	b, _ = json.Marshal(e2.summary("2026-11-23", "2026-11-29", "week"))
	testdb.Require(t, strings.Contains(string(b), `"energy":"123.375"`), "week json %s", b)

	e3 := newEnv(t)
	e3.meal("2026-11-25T12:00:00+08:00", "1400", "0", true)
	b, _ = json.Marshal(e3.summary("2026-11-23", "2026-11-29", "week"))
	testdb.Require(t, strings.Contains(string(b), `"energy":"200"`), "week 200 json %s", b)

	e4 := newEnv(t)
	e4.meal("2026-11-25T12:00:00+08:00", "100", "0", true)
	b, _ = json.Marshal(e4.summary("2026-11-23", "2026-11-29", "week"))
	testdb.Require(t, strings.Contains(string(b), `"energy":"14.2857"`), "rounded json %s", b)
}
