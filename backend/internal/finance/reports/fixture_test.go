package reports_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/finance/reports"
	"keel/internal/platform/testdb"
)

type fixture struct {
	t     *testing.T
	ev    *events.Service
	cat   *categories.Service
	rep   *reports.Service
	uid   uuid.UUID
	life  uuid.UUID // 大類：生活
	food  uuid.UUID // 子類：伙食
	med   uuid.UUID // 子類：醫療
	prp   uuid.UUID // 標籤：PRP療程
	ctx   context.Context
	bdgt  uuid.UUID // 預算：生活費
	rules *budgetrules.Service
	pool  *pgxpool.Pool
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	f := &fixture{
		t:     t,
		pool:  pool,
		ev:    &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}},
		cat:   &categories.Service{Pool: pool},
		rep:   &reports.Service{Pool: pool},
		rules: &budgetrules.Service{Pool: pool},
		uid:   testdb.NewUser(t, pool),
		ctx:   context.Background(),
	}
	f.life = f.category(categories.KindExpense, "生活", nil)
	f.food = f.category(categories.KindExpense, "伙食", &f.life)
	f.med = f.category(categories.KindExpense, "醫療", &f.life)
	f.prp = f.category(categories.KindTag, "PRP療程", nil)
	f.bdgt = f.category(categories.KindBudget, "生活費", nil)
	return f
}

func (f *fixture) category(kind categories.Kind, name string, parent *uuid.UUID) uuid.UUID {
	f.t.Helper()
	c, err := f.cat.Create(context.Background(), f.uid, categories.CreateInput{Kind: kind, Name: name, ParentID: parent})
	testdb.Require(f.t, err == nil, "create category %s: %v", name, err)
	return c.ID
}

func (f *fixture) draft(on string, cat uuid.UUID, amount string, tags ...uuid.UUID) events.Event {
	f.t.Helper()
	tagJSON, _ := json.Marshal(tags)
	if tags == nil {
		tagJSON = []byte("[]")
	}
	lines := fmt.Sprintf(`{"expenses":[{"amount":"%s","category_id":"%s","tag_ids":%s}]}`, amount, cat, tagJSON)
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: "general", OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	return ev
}

func (f *fixture) spend(on string, cat uuid.UUID, amount string, tags ...uuid.UUID) events.Event {
	f.t.Helper()
	ev := f.draft(on, cat, amount, tags...)
	got, err := f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(f.t, err == nil, "confirm: %v", err)
	return got
}
