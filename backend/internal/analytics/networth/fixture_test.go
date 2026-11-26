package networth

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/accounts"
	"keel/internal/finance/investments"
	"keel/internal/finance/reports"
	"keel/internal/market"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

type fixture struct {
	t    *testing.T
	ctx  context.Context
	pool *pgxpool.Pool
	uid  uuid.UUID
	ev   *events.Service
	svc  *Service
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	return &fixture{
		t: t, ctx: context.Background(), pool: pool, uid: testdb.NewUser(t, pool),
		ev:  &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}},
		svc: &Service{Pool: pool, Valuer: &reports.Service{Pool: pool}},
	}
}

func (f *fixture) inTx(fn func(tx pgx.Tx) error) {
	f.t.Helper()
	err := db.WithUserTx(f.ctx, f.pool, f.uid, fn)
	testdb.Require(f.t, err == nil, "tx: %v", err)
}

func (f *fixture) acct(name string, typ accounts.Type, cur string) uuid.UUID {
	f.t.Helper()
	var mode *string
	if typ == accounts.TypeBrokerage {
		m := accounts.BasketHoldings
		mode = &m
	}
	a, err := (&accounts.Service{Pool: f.pool}).Create(f.ctx, f.uid, accounts.Account{Name: name, Type: typ, Currency: cur, BasketMode: mode})
	testdb.Require(f.t, err == nil, "create account: %v", err)
	return a.ID
}

func (f *fixture) lines(on, lines string, confirm bool) {
	f.t.Helper()
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: "general", OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	if confirm {
		_, err = f.ev.Confirm(f.ctx, f.uid, ev.ID)
		testdb.Require(f.t, err == nil, "confirm: %v", err)
	}
}

func (f *fixture) balance(on string, acct uuid.UUID, amount string) {
	f.t.Helper()
	f.lines(on, fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"%s"}]}`, acct, amount), true)
}

func (f *fixture) cash(on, amount string) uuid.UUID {
	f.t.Helper()
	a := f.acct("活存"+uuid.NewString()[:6], accounts.TypeCash, "TWD")
	f.balance(on, a, amount)
	return a
}

func (f *fixture) inst(sym string) uuid.UUID {
	f.t.Helper()
	i, err := (&investments.Service{Pool: f.pool}).Create(f.ctx, f.uid, investments.Instrument{Symbol: sym, Market: "TW", Currency: "TWD", AssetClass: "equity"})
	testdb.Require(f.t, err == nil, "create instrument: %v", err)
	instSymbols.Store(i.ID, i.Symbol)
	return i.ID
}

func (f *fixture) trade(on string, acct, inst uuid.UUID, qty, price string) {
	f.t.Helper()
	f.lines(on, fmt.Sprintf(`{"trades":[{"account_id":"%s","symbol":"%s","quantity":"%s","price":"%s","fee":"0","tax":"0"}]}`, acct, symbolOf(inst), qty, price), true)
}

func (f *fixture) price(sym, date, close string) {
	f.t.Helper()
	_, err := (&market.Store{Pool: f.pool}).UpsertPrices(f.ctx, []market.Price{{Market: "TW", Symbol: sym, Date: date, Close: decimal.RequireFromString(close), Source: "test"}})
	testdb.Require(f.t, err == nil, "upsert price: %v", err)
}

func (f *fixture) importSnap(date, nw string, items ...Item) {
	f.t.Helper()
	f.inTx(func(tx pgx.Tx) error {
		return insertSnapshot(f.ctx, tx, f.uid, Snapshot{Date: date, Source: SourceImport, NetWorth: decimal.RequireFromString(nw), Items: items}, "test")
	})
}

func item(label, amount string) Item {
	return Item{Label: label, AmountTWD: decimal.RequireFromString(amount)}
}

func (f *fixture) at(asOf string) Value {
	f.t.Helper()
	v, err := f.svc.At(f.ctx, f.uid, asOf)
	testdb.Require(f.t, err == nil, "at: %v", err)
	return v
}

func (f *fixture) series(from, to, interval string) SeriesResult {
	f.t.Helper()
	r, err := f.svc.Series(f.ctx, f.uid, from, to, interval)
	testdb.Require(f.t, err == nil, "series: %v", err)
	return r
}

func dates(r SeriesResult) []string {
	out := []string{}
	for _, p := range r.Points {
		out = append(out, p.Date)
	}
	return out
}

func deq(t *testing.T, name string, got decimal.Decimal, want string) {
	t.Helper()
	testdb.Require(t, got.Equal(decimal.RequireFromString(want)), "%s = %s, want %s", name, got, want)
}

func wantInvalid(t *testing.T, err error, field string) {
	t.Helper()
	ae, ok := err.(*apperr.Error)
	testdb.Require(t, ok && ae.Code == "invalid" && ae.Field == field, "got %v, want invalid %s", err, field)
}

// instSymbols 記錄測試建立的標的代號；交易草稿以代號指定標的。
var instSymbols sync.Map

func symbolOf(id uuid.UUID) string {
	s, _ := instSymbols.Load(id)
	return s.(string)
}
