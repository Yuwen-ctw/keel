package networth

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/finance/accounts"
	"keel/internal/finance/reports"
	"keel/internal/market"
	"keel/internal/platform/apperr"
	"keel/internal/platform/testdb"
)

// revSetup 建立帶有快照修正模組的 fixture。
func revSetup(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	f.ev.Modules = append(f.ev.Modules, RevisionModule{Valuer: &reports.Service{Pool: f.pool}})
	return f
}

// revisedBase 建立 10/31 的排程快照（500），再補登 10/31 餘額 800，回傳帳戶。
func revisedBase(f *fixture) uuid.UUID {
	f.t.Helper()
	a := f.cash("2026-10-15", "500")
	f.capture("2026-11-01")
	f.balance("2026-10-31", a, "800")
	return a
}

func (f *fixture) proposeRaw(kind, payload string) (events.Event, error) {
	return f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: kind, OccurredOn: "2026-11-25",
		Payload: map[string]json.RawMessage{ModuleName: json.RawMessage(payload)},
	})
}

func (f *fixture) propose(date string) (events.Event, error) {
	return f.proposeRaw(KindRevision, fmt.Sprintf(`{"date":"%s"}`, date))
}

func (f *fixture) mustPropose(date string) events.Event {
	f.t.Helper()
	ev, err := f.propose(date)
	testdb.Require(f.t, err == nil, "propose: %v", err)
	return ev
}

func revisionOf(t *testing.T, ev events.Event) Revision {
	t.Helper()
	var r Revision
	testdb.Require(t, json.Unmarshal(ev.Payload[ModuleName], &r) == nil, "payload %s", ev.Payload[ModuleName])
	return r
}

func wantConflict(t *testing.T, err error) {
	t.Helper()
	ae, ok := err.(*apperr.Error)
	testdb.Require(t, ok && ae.Code == "conflict", "got %v, want conflict", err)
}

func TestRevisionConfirmReplacesSnapshot(t *testing.T) {
	f := revSetup(t)
	a := revisedBase(f)
	ev := f.mustPropose("2026-10-31")
	testdb.Require(t, ev.Kind == KindRevision && ev.Status == "draft", "event %+v", ev)
	r := revisionOf(t, ev)
	deq(t, "before", r.Before.NetWorth, "500")
	deq(t, "after", r.After.NetWorth, "800")
	deq(t, "change", r.Change, "300")
	testdb.Require(t, len(r.Diff) == 1 && r.Diff[0].AccountID != nil && *r.Diff[0].AccountID == a, "diff %+v", r.Diff)
	deq(t, "diff before", *r.Diff[0].Before, "500")
	deq(t, "diff after", *r.Diff[0].After, "800")
	deq(t, "diff change", r.Diff[0].Change, "300")

	_, err := f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	v := f.at("2026-10-31")
	testdb.Require(t, v.Source == SourceComputed && v.Snapshot != nil && len(v.Snapshot.Items) == 1, "value %+v", v)
	deq(t, "net worth", v.NetWorth, "800")
	deq(t, "item", v.Snapshot.Items[0].AmountTWD, "800")

	// 確認後仍讀得到修正前後（變更紀錄）。
	got, err := f.ev.Get(f.ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil && got.Status == "confirmed", "get %+v %v", got, err)
	deq(t, "kept before", revisionOf(t, got).Before.NetWorth, "500")
}

func TestRevisionRejectsImport(t *testing.T) {
	f := revSetup(t)
	f.cash("2026-10-15", "500")
	f.importSnap("2026-10-31", "999", item("存款", "999"))
	_, err := f.propose("2026-10-31")
	wantInvalid(t, err, "date")
}

func TestRevisionRejectsNoChange(t *testing.T) {
	f := revSetup(t)
	f.cash("2026-10-15", "500")
	f.capture("2026-11-01")
	_, err := f.propose("2026-10-31")
	wantInvalid(t, err, "date")
}

func TestRevisionRejectsIncomplete(t *testing.T) {
	f := revSetup(t)
	f.cash("2026-10-15", "500")
	broker := f.acct("證券", accounts.TypeBrokerage, "TWD")
	f.trade("2026-10-20", broker, f.inst("AAA"), "10", "100")
	f.price("AAA", "2026-10-31", "110")
	f.capture("2026-11-01")
	f.trade("2026-10-25", broker, f.inst("BBB"), "1", "50") // 補登的交易沒有價格
	_, err := f.propose("2026-10-31")
	wantInvalid(t, err, "date")
}

func TestRevisionNoSnapshot(t *testing.T) {
	f := revSetup(t)
	revisedBase(f)
	_, err := f.propose("2026-09-30")
	wantInvalid(t, err, "date")
	_, err = f.proposeRaw(KindRevision, `null`)
	wantInvalid(t, err, "date")
	_, err = f.propose("2026/10/31")
	wantInvalid(t, err, "date")
}

func TestRevisionSecondDraftConflicts(t *testing.T) {
	f := revSetup(t)
	revisedBase(f)
	e1, e2 := f.mustPropose("2026-10-31"), f.mustPropose("2026-10-31")
	_, err := f.ev.Confirm(f.ctx, f.uid, e1.ID)
	testdb.Require(t, err == nil, "confirm e1: %v", err)
	_, err = f.ev.Confirm(f.ctx, f.uid, e2.ID)
	wantConflict(t, err)
	got, _ := f.ev.Get(f.ctx, f.uid, e2.ID)
	testdb.Require(t, got.Status == "draft", "e2 stays draft: %s", got.Status)
	deq(t, "net worth", f.at("2026-10-31").NetWorth, "800")
}

func TestRevisionConfirmRecomputeChanged(t *testing.T) {
	f := revSetup(t)
	revisedBase(f)
	ev := f.mustPropose("2026-10-31")
	f.cash("2026-10-20", "100") // 草稿產生後又補登了一個帳戶
	_, err := f.ev.Confirm(f.ctx, f.uid, ev.ID)
	wantConflict(t, err)
	deq(t, "unchanged", f.at("2026-10-31").NetWorth, "500")
}

func TestRevisionIgnoresClientNumbers(t *testing.T) {
	f := revSetup(t)
	revisedBase(f)
	ev, err := f.proposeRaw(KindRevision, `{"date":"2026-10-31","after":{"net_worth":"1","items":[]},"change":"9"}`)
	testdb.Require(t, err == nil, "propose: %v", err)
	deq(t, "after", revisionOf(t, ev).After.NetWorth, "800")
	_, err = f.proposeRaw(KindRevision, `{"date":"2026-10-31","net_worth":"1"}`)
	wantInvalid(t, err, "payload.analytics.net_worth")
}

func TestRevisionKindPayloadMismatch(t *testing.T) {
	f := revSetup(t)
	a := revisedBase(f)
	_, err := f.proposeRaw("general", `{"date":"2026-10-31"}`)
	wantInvalid(t, err, "payload")
	_, err = f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: KindRevision, OccurredOn: "2026-11-25",
		Payload: map[string]json.RawMessage{
			ModuleName: json.RawMessage(`{"date":"2026-10-31"}`),
			"finance":  json.RawMessage(fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"1"}]}`, a)),
		},
	})
	wantInvalid(t, err, "balances")
}

func TestRevisionDiscardLeavesSnapshot(t *testing.T) {
	f := revSetup(t)
	revisedBase(f)
	ev := f.mustPropose("2026-10-31")
	testdb.Require(t, f.ev.Discard(f.ctx, f.uid, ev.ID) == nil, "discard")
	deq(t, "unchanged", f.at("2026-10-31").NetWorth, "500")

	// 草稿改成一般事件時，快照修正一併移除。
	ev = f.mustPropose("2026-10-31")
	got, err := f.ev.ReplaceDraft(f.ctx, f.uid, ev.ID, events.CreateInput{Kind: "general", OccurredOn: "2026-11-25"})
	testdb.Require(t, err == nil, "replace: %v", err)
	testdb.Require(t, got.Payload[ModuleName] == nil, "payload %s", got.Payload[ModuleName])
}

func TestSnapshotNotWritableByApp(t *testing.T) {
	f := revSetup(t)
	f.cash("2026-10-15", "500")
	f.capture("2026-11-01")
	err := appExec(f, `UPDATE analytics.net_worth_snapshots SET net_worth = 1`)
	testdb.Require(t, err != nil, "update must be denied")
	err = appExec(f, `DELETE FROM analytics.net_worth_snapshot_items`)
	testdb.Require(t, err != nil, "delete must be denied")
}

// appExec 以 App 角色在使用者交易內執行一句 SQL，回傳錯誤（不讓測試失敗）。
func appExec(f *fixture, sql string) error {
	tx, err := f.pool.Begin(f.ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(f.ctx)
	if _, err := tx.Exec(f.ctx, `SELECT set_config('app.user_id', $1, true)`, f.uid.String()); err != nil {
		return err
	}
	_, err = tx.Exec(f.ctx, sql)
	return err
}

// 快照以 4 位小數保存；外幣帳戶重算會有更多小數位，資料沒變時仍視為相同，不產生草稿。
func TestRevisionRoundsLikeSnapshot(t *testing.T) {
	f := revSetup(t)
	usd := f.acct("美元活存", accounts.TypeCash, "USD")
	f.balance("2026-10-15", usd, "100.1234")
	_, err := (&market.Store{Pool: f.pool}).UpsertRates(f.ctx, []market.Rate{{Pair: "USDTWD", Date: "2026-10-31", Rate: decimal.RequireFromString("32.12345678"), Source: "test"}})
	testdb.Require(t, err == nil, "rate: %v", err)
	f.capture("2026-11-01")
	_, err = f.propose("2026-10-31")
	wantInvalid(t, err, "date")

	// 有變動時，修正後的金額同樣是 4 位小數，確認後與重算一致。
	f.balance("2026-10-31", usd, "200.5678")
	ev := f.mustPropose("2026-10-31")
	r := revisionOf(t, ev)
	testdb.Require(t, r.After.NetWorth.Equal(r.After.NetWorth.Round(4)), "after not rounded: %s", r.After.NetWorth)
	_, err = f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	_, err = f.propose("2026-10-31")
	wantInvalid(t, err, "date")
}
