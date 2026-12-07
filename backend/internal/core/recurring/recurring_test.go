package recurring_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/auth/authtest"
	"keel/internal/core/events"
	"keel/internal/core/recurring"
	"keel/internal/finance"
	"keel/internal/finance/accounts"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
	ev   *events.Service
	cat  *categories.Service
	svc  *recurring.Service
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	ev := &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}}
	// 固定「今天」，讓 next_on 一年下限的判斷不隨執行日期改變。
	svc := &recurring.Service{Pool: pool, Events: ev, Now: fixedNow("2026-11-19")}
	return &fixture{t: t, pool: pool, ev: ev, cat: &categories.Service{Pool: pool}, svc: svc}
}

// expenseCategory 建立「居住／房租」並回傳子分類 id。
func (f *fixture) expenseCategory(uid uuid.UUID) uuid.UUID {
	f.t.Helper()
	ctx := context.Background()
	p, err := f.cat.Create(ctx, uid, categories.CreateInput{Kind: categories.KindExpense, Name: "居住"})
	testdb.Require(f.t, err == nil, "create parent: %v", err)
	c, err := f.cat.Create(ctx, uid, categories.CreateInput{Kind: categories.KindExpense, Name: "房租", ParentID: &p.ID})
	testdb.Require(f.t, err == nil, "create child: %v", err)
	return c.ID
}

func rentPayload(cat uuid.UUID, amount string) map[string]json.RawMessage {
	return map[string]json.RawMessage{"finance": json.RawMessage(
		fmt.Sprintf(`{"expenses":[{"amount":%q,"category_id":%q,"item":"房租"}]}`, amount, cat))}
}

func rent(cat uuid.UUID, nextOn string) recurring.Template {
	return recurring.Template{Name: "房租", EventKind: "general", Payload: rentPayload(cat, "11000"),
		EveryMonths: 1, DayOfMonth: 5, NextOn: nextOn}
}

// draft 以手動來源建立一張草稿並回傳 id。
func (f *fixture) draft(uid uuid.UUID, kind string, payload map[string]json.RawMessage) uuid.UUID {
	f.t.Helper()
	ev, err := f.ev.CreateDraft(context.Background(), uid, events.CreateInput{
		Kind: kind, OccurredOn: "2026-11-05", Source: events.Source{Type: "manual"}, Payload: payload})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	return ev.ID
}

// fromDraft 以 tpl 的 payload 建一張草稿，再用 tpl 的其他欄位呼叫 CreateFromDraft。
func (f *fixture) fromDraft(uid uuid.UUID, tpl recurring.Template) (recurring.Template, error) {
	f.t.Helper()
	kind := tpl.EventKind
	if kind == "" || !(kind == "general" || kind == "salary") {
		kind = "general"
	}
	id := f.draft(uid, kind, tpl.Payload)
	if tpl.EventKind != "" && tpl.EventKind != kind {
		// 草稿服務不接受這種種類的一般明細，直接改種類以測試範本端的拒絕。
		_, err := testdb.Superuser(f.t, f.pool).Exec(context.Background(), `UPDATE core.events SET kind = $2 WHERE id = $1`, id, tpl.EventKind)
		testdb.Require(f.t, err == nil, "set kind: %v", err)
	}
	out, err := f.svc.CreateFromDraft(context.Background(), uid, recurring.FromDraftInput{
		EventID: id, Name: tpl.Name, EveryMonths: tpl.EveryMonths, DayOfMonth: tpl.DayOfMonth, NextOn: tpl.NextOn})
	return out, err
}

// create 建立範本；tpl.Status 為 paused 時建立後再暫停。
func (f *fixture) create(uid uuid.UUID, tpl recurring.Template) recurring.Template {
	f.t.Helper()
	out, err := f.fromDraft(uid, tpl)
	testdb.Require(f.t, err == nil, "create template: %v", err)
	if tpl.Status == "paused" {
		out.Status = "paused"
		out, err = f.svc.Update(context.Background(), uid, out.ID, out)
		testdb.Require(f.t, err == nil, "pause template: %v", err)
	}
	return out
}

func (f *fixture) drafts(uid uuid.UUID) []events.Event {
	f.t.Helper()
	list, err := f.ev.List(context.Background(), uid, events.ListFilter{Status: "draft", Limit: 200})
	testdb.Require(f.t, err == nil, "list drafts: %v", err)
	return withoutManual(list)
}

func (f *fixture) allEvents(uid uuid.UUID) []events.Event {
	f.t.Helper()
	list, err := f.ev.List(context.Background(), uid, events.ListFilter{Limit: 200})
	testdb.Require(f.t, err == nil, "list events: %v", err)
	return withoutManual(list)
}

func (f *fixture) template(uid, id uuid.UUID) recurring.Template {
	f.t.Helper()
	list, err := f.svc.List(context.Background(), uid)
	testdb.Require(f.t, err == nil, "list templates: %v", err)
	for _, x := range list {
		if x.ID == id {
			return x.Template
		}
	}
	f.t.Fatalf("template %s not found", id)
	return recurring.Template{}
}

func (f *fixture) generate(today string) recurring.GenerateResult {
	f.t.Helper()
	res, err := f.svc.GenerateDue(context.Background(), today)
	testdb.Require(f.t, err == nil, "GenerateDue: %v", err)
	return res
}

func wantApp(t *testing.T, err error, code, field string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae), "want apperr %s, got %v", code, err)
	testdb.Require(t, ae.Code == code, "code = %s, want %s (%v)", ae.Code, code, err)
	if field != "" {
		testdb.Require(t, ae.Field == field, "field = %q, want %q (%v)", ae.Field, field, err)
	}
}

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// 草稿建立後分類被封存：轉成範本時的 payload 驗證失敗，不寫入範本也不留下事件。
func TestCreateFromDraft_RejectsInvalidPayload(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	id := f.draft(u, "general", rentPayload(cat, "11000"))
	_, err := f.cat.Archive(context.Background(), u, cat)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = f.svc.CreateFromDraft(context.Background(), u, recurring.FromDraftInput{
		EventID: id, Name: "房租", EveryMonths: 1, DayOfMonth: 5, NextOn: "2026-11-05"})
	wantApp(t, err, "invalid", "")
	testdb.Require(t, len(f.allEvents(u)) == 0, "CheckDraft left events behind")
	list, err := f.svc.List(context.Background(), u)
	testdb.Require(t, err == nil && len(list) == 0, "template was stored: %v %v", list, err)
}

func TestCreateFromDraft_ValidatesFields(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	cases := []struct {
		field string
		mod   func(*recurring.Template)
	}{
		{"name", func(x *recurring.Template) { x.Name = "  " }},
		{"name", func(x *recurring.Template) { x.Name = strings.Repeat("租", 51) }},
		{"from_event_id", func(x *recurring.Template) { x.EventKind = "amendment" }},
		{"every_months", func(x *recurring.Template) { x.EveryMonths = 0 }},
		{"every_months", func(x *recurring.Template) { x.EveryMonths = 13 }},
		{"day_of_month", func(x *recurring.Template) { x.DayOfMonth = 0 }},
		{"day_of_month", func(x *recurring.Template) { x.DayOfMonth = 32 }},
		{"next_on", func(x *recurring.Template) { x.NextOn = "2026-02-30" }},
	}
	for _, c := range cases {
		tpl := rent(cat, "2026-11-05")
		c.mod(&tpl)
		_, err := f.fromDraft(u, tpl)
		wantApp(t, err, "invalid", c.field)
	}
	got := f.create(u, rent(cat, "2026-11-05"))
	testdb.Require(t, got.Status == "active" && got.ID != uuid.Nil && got.NextOn == "2026-11-05", "created = %+v", got)
	testdb.Require(t, strings.Contains(string(got.Payload["finance"]), "11000"), "payload = %s", got.Payload["finance"])

	// 狀態只能在修改時切換，且只接受 active 或 paused。
	bad := got
	bad.Status = "archived"
	_, err := f.svc.Update(context.Background(), u, got.ID, bad)
	wantApp(t, err, "invalid", "status")
}

func TestGenerateDue_CreatesDraftAndAdvances(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	tpl := f.create(u, rent(f.expenseCategory(u), "2026-11-05"))

	res := f.generate("2026-11-05")
	testdb.Require(t, same(res, recurring.GenerateResult{Created: 1}), "result = %+v", res)
	ds := f.drafts(u)
	testdb.Require(t, len(ds) == 1, "drafts = %d, want 1", len(ds))
	d := ds[0]
	testdb.Require(t, d.OccurredOn == "2026-11-05" && d.Source.Type == "recurring" && d.Kind == "general",
		"draft = %+v", d)
	testdb.Require(t, d.Source.Ref == tpl.ID.String()+":2026-11-05", "ref = %s", d.Source.Ref)
	full, err := f.ev.Get(context.Background(), u, d.ID)
	testdb.Require(t, err == nil && strings.Contains(string(full.Payload["finance"]), `"11000"`), "payload = %s %v", full.Payload["finance"], err)
	testdb.Require(t, f.template(u, tpl.ID).NextOn == "2026-12-05", "next_on not advanced")
}

func TestGenerateDue_NotYetDue(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	tpl := f.create(u, rent(f.expenseCategory(u), "2026-11-05"))
	res := f.generate("2026-11-04")
	testdb.Require(t, same(res, recurring.GenerateResult{}), "result = %+v", res)
	testdb.Require(t, len(f.drafts(u)) == 0, "drafts created before due")
	testdb.Require(t, f.template(u, tpl.ID).NextOn == "2026-11-05", "next_on changed")
}

func TestGenerateDue_CatchesUpMissedPeriods(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	tpl := f.create(u, rent(f.expenseCategory(u), "2026-08-05"))
	res := f.generate("2026-11-19")
	testdb.Require(t, same(res, recurring.GenerateResult{Created: 4}), "result = %+v", res)
	got := map[string]bool{}
	for _, d := range f.drafts(u) {
		got[d.OccurredOn] = true
		testdb.Require(t, d.Source.Ref == tpl.ID.String()+":"+d.OccurredOn, "ref = %s", d.Source.Ref)
	}
	for _, on := range []string{"2026-08-05", "2026-09-05", "2026-10-05", "2026-11-05"} {
		testdb.Require(t, got[on], "missing draft %s (got %v)", on, got)
	}
	testdb.Require(t, len(got) == 4, "drafts = %v", got)
	testdb.Require(t, f.template(u, tpl.ID).NextOn == "2026-12-05", "next_on = %s", f.template(u, tpl.ID).NextOn)
}

func TestGenerateDue_CatchUpCappedAt12(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	// 建立時 next_on 在一年內；之後排程停了將近三年才執行。
	f.svc.Now = fixedNow("2024-01-10")
	tpl := f.create(u, rent(f.expenseCategory(u), "2024-01-05"))
	res := f.generate("2026-11-19")
	testdb.Require(t, same(res, recurring.GenerateResult{Created: 12}), "result = %+v", res)
	testdb.Require(t, f.template(u, tpl.ID).NextOn == "2025-01-05", "next_on = %s", f.template(u, tpl.ID).NextOn)
	res = f.generate("2026-11-19")
	testdb.Require(t, same(res, recurring.GenerateResult{Created: 12}), "second run = %+v", res)
	testdb.Require(t, len(f.drafts(u)) == 24, "drafts = %d", len(f.drafts(u)))
}

func TestGenerateDue_TwiceSameDayIsIdempotent(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	f.create(u, rent(f.expenseCategory(u), "2026-11-05"))
	f.generate("2026-11-05")
	res := f.generate("2026-11-05")
	testdb.Require(t, same(res, recurring.GenerateResult{}), "second run = %+v", res)
	testdb.Require(t, len(f.drafts(u)) == 1, "drafts = %d, want 1", len(f.drafts(u)))
}

// waitBlocked 等到至少 n 條 keel_app 連線在等鎖。
func waitBlocked(t *testing.T, pool *pgxpool.Pool, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var c int
		err := pool.QueryRow(context.Background(),
			`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&c)
		testdb.Require(t, err == nil, "pg_stat_activity: %v", err)
		if c >= n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d blocked sessions", n)
}

func TestGenerateDue_ConcurrentRunsCreateOnce(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	tpl := f.create(u, rent(f.expenseCategory(u), "2026-11-05"))
	ctx := context.Background()

	// 先以另一個交易鎖住範本，讓兩個排程都卡在 SELECT ... FOR UPDATE，確保兩者真的同時進行。
	hold, err := f.pool.Begin(ctx)
	testdb.Require(t, err == nil, "begin: %v", err)
	defer func() { _ = hold.Rollback(ctx) }()
	_, err = hold.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, u.String())
	testdb.Require(t, err == nil, "set user: %v", err)
	_, err = hold.Exec(ctx, `SELECT 1 FROM core.recurring_templates WHERE id = $1 FOR UPDATE`, tpl.ID)
	testdb.Require(t, err == nil, "lock: %v", err)

	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]recurring.GenerateResult, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i], errs[i] = f.svc.GenerateDue(ctx, "2026-11-05")
		}()
	}
	close(start)
	waitBlocked(t, f.pool, 2)
	testdb.Require(t, hold.Commit(ctx) == nil, "release lock")
	wg.Wait()

	for i := range 2 {
		testdb.Require(t, errs[i] == nil, "run %d: %v", i, errs[i])
	}
	total := results[0].Created + results[1].Created
	testdb.Require(t, total == 1 && results[0].Failed+results[1].Failed == 0, "results = %+v", results)
	testdb.Require(t, len(f.drafts(u)) == 1, "drafts = %d, want 1", len(f.drafts(u)))
	testdb.Require(t, f.template(u, tpl.ID).NextOn == "2026-12-05", "next_on = %s", f.template(u, tpl.ID).NextOn)
}

func TestGenerateDue_DraftBelongsToTemplateOwner(t *testing.T) {
	f := setup(t)
	a, b := testdb.NewUser(t, f.pool), testdb.NewUser(t, f.pool)
	ta := f.create(a, rent(f.expenseCategory(a), "2026-11-05"))
	tb := f.create(b, rent(f.expenseCategory(b), "2026-11-01"))
	res := f.generate("2026-11-05")
	testdb.Require(t, same(res, recurring.GenerateResult{Created: 2}), "result = %+v", res)
	da, dB := f.drafts(a), f.drafts(b)
	testdb.Require(t, len(da) == 1 && strings.HasPrefix(da[0].Source.Ref, ta.ID.String()), "A drafts = %+v", da)
	testdb.Require(t, len(dB) == 1 && strings.HasPrefix(dB[0].Source.Ref, tb.ID.String()), "B drafts = %+v", dB)
}

func TestGenerateDue_PausedSkipped(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	tpl := rent(f.expenseCategory(u), "2026-11-05")
	tpl.Status = "paused"
	created := f.create(u, tpl)
	res := f.generate("2026-11-30")
	testdb.Require(t, same(res, recurring.GenerateResult{}), "result = %+v", res)
	testdb.Require(t, len(f.drafts(u)) == 0, "paused template produced drafts")
	testdb.Require(t, f.template(u, created.ID).NextOn == "2026-11-05", "next_on changed")
}

func TestGenerateDue_OneFailureDoesNotBlockOthers(t *testing.T) {
	f := setup(t)
	a, b := testdb.NewUser(t, f.pool), testdb.NewUser(t, f.pool)
	catA := f.expenseCategory(a)
	ta := f.create(a, rent(catA, "2026-11-05"))
	f.create(b, rent(f.expenseCategory(b), "2026-11-05"))
	_, err := f.cat.Archive(context.Background(), a, catA)
	testdb.Require(t, err == nil, "archive: %v", err)

	res := f.generate("2026-11-05")
	testdb.Require(t, res.Created == 1 && res.Failed == 1, "result = %+v", res)
	testdb.Require(t, len(res.Failures) == 1 && res.Failures[0] == recurring.Failure{TemplateID: ta.ID, Code: "invalid"},
		"failures = %+v", res.Failures)
	testdb.Require(t, len(f.allEvents(a)) == 0, "A got events despite failure")
	testdb.Require(t, len(f.drafts(b)) == 1, "B drafts = %d", len(f.drafts(b)))
	testdb.Require(t, f.template(a, ta.ID).NextOn == "2026-11-05", "A next_on changed")
}

func TestTemplates_OtherUserNotFound(t *testing.T) {
	f := setup(t)
	a, b := testdb.NewUser(t, f.pool), testdb.NewUser(t, f.pool)
	catA := f.expenseCategory(a)
	ta := f.create(a, rent(catA, "2026-11-05"))
	upd := rent(catA, "2026-11-05")
	upd.Status = "paused"
	_, err := f.svc.Update(context.Background(), b, ta.ID, upd)
	wantApp(t, err, "not_found", "")
	_, err = f.svc.Update(context.Background(), b, uuid.New(), rent(f.expenseCategory(b), "2026-11-05"))
	wantApp(t, err, "not_found", "")
	list, err := f.svc.List(context.Background(), b)
	testdb.Require(t, err == nil && len(list) == 0, "B sees templates: %v %v", list, err)
	testdb.Require(t, f.template(a, ta.ID).Status == "active", "A's template changed")
}

func TestUpdate_ReplacesAndPauses(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	tpl := f.create(u, rent(cat, "2026-11-05"))
	upd := recurring.Template{Name: "房租（新約）", EventKind: "general", Payload: rentPayload(cat, "12000"),
		EveryMonths: 1, DayOfMonth: 10, NextOn: "2026-12-10", Status: "paused"}
	got, err := f.svc.Update(context.Background(), u, tpl.ID, upd)
	testdb.Require(t, err == nil, "update: %v", err)
	testdb.Require(t, got.ID == tpl.ID && got.Name == "房租（新約）" && got.DayOfMonth == 10 &&
		got.NextOn == "2026-12-10" && got.Status == "paused", "updated = %+v", got)
	testdb.Require(t, strings.Contains(string(got.Payload["finance"]), "12000"), "payload = %s", got.Payload["finance"])

	bad := upd
	bad.Payload = rentPayload(cat, "0")
	_, err = f.svc.Update(context.Background(), u, tpl.ID, bad)
	wantApp(t, err, "invalid", "")
	testdb.Require(t, len(f.allEvents(u)) == 0, "validation left events behind")

	upd.Status = "active"
	got, err = f.svc.Update(context.Background(), u, tpl.ID, upd)
	testdb.Require(t, err == nil && got.Status == "active", "reactivate: %+v %v", got, err)
}

func TestRLS_AppRoleSeesAndDeletesOwnRowsOnly(t *testing.T) {
	f := setup(t)
	a, b := testdb.NewUser(t, f.pool), testdb.NewUser(t, f.pool)
	f.create(a, rent(f.expenseCategory(a), "2026-11-05"))
	f.create(b, rent(f.expenseCategory(b), "2026-11-05"))
	ctx := context.Background()

	var n int
	err := db.WithUserTx(ctx, f.pool, a, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM core.recurring_templates`).Scan(&n)
	})
	testdb.Require(t, err == nil && n == 1, "keel_app direct SELECT: n=%d err=%v", n, err)

	// DELETE 受 RLS 限制，只會刪到自己的範本。
	var deleted int64
	err = db.WithUserTx(ctx, f.pool, a, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM core.recurring_templates`)
		deleted = tag.RowsAffected()
		return err
	})
	testdb.Require(t, err == nil && deleted == 1, "DELETE: deleted=%d err=%v", deleted, err)
	err = db.WithUserTx(ctx, f.pool, b, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM core.recurring_templates`).Scan(&n)
	})
	testdb.Require(t, err == nil && n == 1, "B's template survived: n=%d err=%v", n, err)

	// recurring_due 跨使用者回傳，且連線上 app.user_id 已設定為空字串時也不會出錯。
	err = db.WithUserTx(ctx, f.pool, a, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', '', true)`); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM core.recurring_due('2026-11-05')`).Scan(&n)
	})
	testdb.Require(t, err == nil && n == 1, "recurring_due: n=%d err=%v", n, err)
	err = f.pool.QueryRow(ctx, `SELECT count(*) FROM core.recurring_due('2026-11-04')`).Scan(&n)
	testdb.Require(t, err == nil && n == 0, "recurring_due not yet due: n=%d err=%v", n, err)
}

// httpDo 回傳以 server 路由送出請求的函式。
func httpDo(f *fixture) func(token, method, path, body string) *httptest.ResponseRecorder {
	h := server.New(f.pool, authtest.Verifier{})
	return func(token, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:"+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
}

// httpRent 以 alice 的身分透過 HTTP 建立分類與一張房租草稿，回傳草稿 id 與支出子分類 id。
func httpRent(t *testing.T, do func(token, method, path, body string) *httptest.ResponseRecorder) (draftID, catID string) {
	t.Helper()
	rec := do("alice", "POST", "/v1/categories", `{"kind":"expense","name":"居住"}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "parent: %d %s", rec.Code, rec.Body)
	var parent struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &parent)
	rec = do("alice", "POST", "/v1/categories", `{"kind":"expense","name":"房租","parent_id":"`+parent.ID+`"}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "child: %d %s", rec.Code, rec.Body)
	var child struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &child)
	rec = do("alice", "POST", "/v1/events", `{"kind":"general","occurred_on":"2026-11-05","source":{"type":"manual"},
		"payload":{"finance":{"expenses":[{"amount":"11000","category_id":"`+child.ID+`"}]}}}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "draft: %d %s", rec.Code, rec.Body)
	var ev struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &ev)
	return ev.ID, child.ID
}

func TestHandler_CreateRejectsPayloadField(t *testing.T) {
	f := setup(t)
	do := httpDo(f)
	draftID, _ := httpRent(t, do)
	rec := do("alice", "POST", "/v1/recurring", `{"from_event_id":"`+draftID+`","name":"房租","every_months":1,"day_of_month":5,
		"next_on":"2026-11-05","payload":{"finance":{}}}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"invalid"`) &&
		strings.Contains(rec.Body.String(), `"field":"payload"`), "payload field: %d %s", rec.Code, rec.Body)
	rec = do("alice", "GET", "/v1/recurring", "")
	testdb.Require(t, rec.Code == http.StatusOK && !strings.Contains(rec.Body.String(), "房租"), "template stored: %s", rec.Body)
}

func TestHandler_Delete(t *testing.T) {
	f := setup(t)
	do := httpDo(f)
	draftID, _ := httpRent(t, do)
	rec := do("alice", "POST", "/v1/recurring", `{"from_event_id":"`+draftID+`","name":"房租","every_months":1,"day_of_month":5,"next_on":"2026-11-05"}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "create: %d %s", rec.Code, rec.Body)
	var created recurring.Template
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &created) == nil, "body = %s", rec.Body)

	rec = do("bob", "DELETE", "/v1/recurring/"+created.ID.String(), "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "bob delete: %d %s", rec.Code, rec.Body)
	rec = do("alice", "DELETE", "/v1/recurring/not-a-uuid", "")
	testdb.Require(t, rec.Code == http.StatusBadRequest, "bad id: %d %s", rec.Code, rec.Body)
	rec = do("alice", "DELETE", "/v1/recurring/"+created.ID.String(), "")
	testdb.Require(t, rec.Code == http.StatusNoContent, "delete: %d %s", rec.Code, rec.Body)
	rec = do("alice", "DELETE", "/v1/recurring/"+created.ID.String(), "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "delete again: %d %s", rec.Code, rec.Body)
}

func TestHTTP_RecurringRoutes(t *testing.T) {
	f := setup(t)
	do := httpDo(f)
	draftID, catID := httpRent(t, do)

	body := `{"from_event_id":"` + draftID + `","name":"房租","every_months":1,"day_of_month":5,"next_on":"2026-11-05"}`
	rec := do("alice", "POST", "/v1/recurring", body)
	testdb.Require(t, rec.Code == http.StatusCreated, "create: %d %s", rec.Code, rec.Body)
	var created recurring.Template
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &created) == nil && created.Status == "active" &&
		created.EventKind == "general", "body = %s", rec.Body)

	rec = do("bob", "POST", "/v1/recurring", body)
	testdb.Require(t, rec.Code == http.StatusNotFound, "bob from alice's draft: %d %s", rec.Code, rec.Body)

	rec = do("alice", "GET", "/v1/recurring", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), created.ID.String()), "list: %d %s", rec.Code, rec.Body)

	body = `{"name":"房租","event_kind":"general","every_months":1,"day_of_month":5,"next_on":"2026-11-05",
		"payload":{"finance":{"expenses":[{"amount":"11000","category_id":"` + catID + `"}]}}}`
	paused := strings.Replace(body, `"name":"房租"`, `"name":"房租","status":"paused"`, 1)
	rec = do("alice", "PUT", "/v1/recurring/"+created.ID.String(), paused)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"status":"paused"`), "put: %d %s", rec.Code, rec.Body)

	rec = do("bob", "PUT", "/v1/recurring/"+created.ID.String(), paused)
	testdb.Require(t, rec.Code == http.StatusNotFound, "bob put: %d %s", rec.Code, rec.Body)
	rec = do("alice", "PUT", "/v1/recurring/not-a-uuid", paused)
	testdb.Require(t, rec.Code == http.StatusBadRequest, "bad id: %d %s", rec.Code, rec.Body)
	rec = do("alice", "POST", "/v1/recurring", `{"from_event_id":"`+draftID+`","name":""}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest, "invalid create: %d %s", rec.Code, rec.Body)
}

// same 比較筆數，且沒有任何失敗明細。
func same(got, want recurring.GenerateResult) bool {
	return got.Created == want.Created && got.Failed == want.Failed && len(got.Failures) == len(want.Failures)
}

func (f *fixture) draftsOn(uid, tplID uuid.UUID, on string) int {
	f.t.Helper()
	n := 0
	for _, e := range f.allEvents(uid) {
		if e.Source.Type == "recurring" && e.Source.Ref == tplID.String()+":"+on {
			n++
		}
	}
	return n
}

// 使用者讀到 next_on=11-05 後，排程已產生 11-05 並推進到 12-05；
// 使用者再以舊的 next_on 整份取代（只改名稱），下一次執行不得再產生第二筆 11-05。
func TestGenerateDue_StaleNextOnUpdateDoesNotDuplicate(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	tpl := f.create(u, rent(cat, "2026-11-05"))
	stale := tpl

	res := f.generate("2026-11-05")
	testdb.Require(t, same(res, recurring.GenerateResult{Created: 1}), "first run = %+v", res)

	stale.Name = "房租（改名）"
	_, err := f.svc.Update(context.Background(), u, tpl.ID, stale)
	testdb.Require(t, err == nil, "stale update: %v", err)
	testdb.Require(t, f.template(u, tpl.ID).NextOn == "2026-11-05", "stale next_on not stored")

	res = f.generate("2026-11-05")
	testdb.Require(t, same(res, recurring.GenerateResult{}), "second run = %+v", res)
	testdb.Require(t, f.draftsOn(u, tpl.ID, "2026-11-05") == 1, "drafts for 11-05 = %d, want 1", f.draftsOn(u, tpl.ID, "2026-11-05"))
	testdb.Require(t, f.template(u, tpl.ID).NextOn == "2026-12-05", "next_on = %s", f.template(u, tpl.ID).NextOn)

	// 補產生途中遇到已產生的期別：跳過該期、其餘照常產生。
	stale.NextOn = "2026-10-05"
	_, err = f.svc.Update(context.Background(), u, tpl.ID, stale)
	testdb.Require(t, err == nil, "stale update 2: %v", err)
	res = f.generate("2026-11-05")
	testdb.Require(t, same(res, recurring.GenerateResult{Created: 1}), "third run = %+v", res)
	testdb.Require(t, f.draftsOn(u, tpl.ID, "2026-10-05") == 1 && f.draftsOn(u, tpl.ID, "2026-11-05") == 1, "drafts per period wrong")
	testdb.Require(t, f.template(u, tpl.ID).NextOn == "2026-12-05", "next_on = %s", f.template(u, tpl.ID).NextOn)
}

func TestEvents_RecurringRefUniqueInDatabase(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	ctx := context.Background()
	insert := `INSERT INTO core.events (user_id, kind, status, occurred_on, source_type, source_ref)
		VALUES ($1, 'general', 'draft', '2026-11-05', $2, 'tpl:2026-11-05')`
	err := db.WithUserTx(ctx, f.pool, u, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, insert, u, "recurring"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, insert, u, "recurring")
		return err
	})
	testdb.Require(t, pgCode(err) == "23505", "duplicate recurring ref: want 23505, got %v", err)
	// 其他來源不受此限制。
	err = db.WithUserTx(ctx, f.pool, u, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, insert, u, "manual"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, insert, u, "manual")
		return err
	})
	testdb.Require(t, err == nil, "manual duplicate ref: %v", err)
}

// fixedNow 回傳 Asia/Taipei 某日中午的時間。
func fixedNow(day string) func() time.Time {
	t, err := time.ParseInLocation(time.DateOnly, day, time.FixedZone("Asia/Taipei", 8*3600))
	if err != nil {
		panic(err)
	}
	return func() time.Time { return t.Add(12 * time.Hour) }
}

func TestCreate_NextOnNotOlderThanOneYear(t *testing.T) {
	f := setup(t)
	f.svc.Now = fixedNow("2026-11-19")
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	_, err := f.fromDraft(u, rent(cat, "2025-11-18"))
	wantApp(t, err, "invalid", "next_on")
	testdb.Require(t, strings.Contains(err.Error(), "2025-11-19"), "message should mention earliest date: %v", err)
	_, err = f.fromDraft(u, rent(cat, "0001-01-01"))
	wantApp(t, err, "invalid", "next_on")

	tpl := f.create(u, rent(cat, "2025-11-19"))
	_, err = f.svc.Update(context.Background(), u, tpl.ID, rent(cat, "2025-01-05"))
	wantApp(t, err, "invalid", "next_on")
}

func TestCreate_ActiveTemplateLimit(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	ctx := context.Background()
	err := db.WithUserTx(ctx, f.pool, u, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO core.recurring_templates (user_id, name, event_kind, payload, every_months, day_of_month, next_on)
			SELECT $1, 't' || g, 'general', '{}', 1, 1, '2099-01-01' FROM generate_series(1, $2::int) g`, u, recurring.MaxActiveTemplates)
		return err
	})
	testdb.Require(t, err == nil, "seed: %v", err)

	_, err = f.fromDraft(u, rent(cat, "2026-12-05"))
	wantApp(t, err, "invalid", "status")
	testdb.Require(t, strings.Contains(err.Error(), "100"), "message should mention limit: %v", err)

	// 暫停的範本不計入上限；但重新啟用時要檢查。
	var pausedID uuid.UUID
	err = db.WithUserTx(ctx, f.pool, u, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO core.recurring_templates (user_id, name, event_kind, payload, every_months, day_of_month, next_on, status)
			VALUES ($1, 'p', 'general', '{}', 1, 1, '2099-01-01', 'paused') RETURNING id`, u).Scan(&pausedID)
	})
	testdb.Require(t, err == nil, "seed paused: %v", err)
	_, err = f.svc.Update(ctx, u, pausedID, rent(cat, "2026-12-05"))
	wantApp(t, err, "invalid", "status")

	// 已經 active 的範本修改內容不受影響。
	list, err := f.svc.List(ctx, u)
	testdb.Require(t, err == nil, "list: %v", err)
	var active recurring.Template
	for _, x := range list {
		if x.Status == "active" {
			active = x.Template
			break
		}
	}
	_, err = f.svc.Update(ctx, u, active.ID, rent(cat, "2026-12-05"))
	testdb.Require(t, err == nil, "update active: %v", err)
}

// cancelModule 在第一次寫入草稿時取消排程的 context，模擬步驟逾時。
type cancelModule struct{ cancel *context.CancelFunc }

func (cancelModule) Name() string { return "cancel_test" }
func (m cancelModule) WriteDraft(context.Context, pgx.Tx, uuid.UUID, uuid.UUID, string, json.RawMessage) error {
	if *m.cancel != nil {
		(*m.cancel)()
	}
	return nil
}
func (cancelModule) ReadDraft(context.Context, pgx.Tx, uuid.UUID) (json.RawMessage, error) {
	return nil, nil
}
func (cancelModule) Validate(context.Context, pgx.Tx, uuid.UUID, events.Event) error  { return nil }
func (cancelModule) OnConfirm(context.Context, pgx.Tx, uuid.UUID, events.Event) error { return nil }

func TestGenerateDue_StopsWhenContextDone(t *testing.T) {
	f := setup(t)
	var cancel context.CancelFunc
	f.ev.Modules = append(f.ev.Modules, cancelModule{cancel: &cancel})
	a, b := testdb.NewUser(t, f.pool), testdb.NewUser(t, f.pool)
	f.create(a, rent(f.expenseCategory(a), "2026-11-05"))
	f.create(b, rent(f.expenseCategory(b), "2026-11-05"))

	ctx, c := context.WithCancel(context.Background())
	cancel = c
	res, err := f.svc.GenerateDue(ctx, "2026-11-05")
	testdb.Require(t, errors.Is(err, context.Canceled), "err = %v", err)
	testdb.Require(t, res.Created == 0 && res.Remaining == 2, "result = %+v", res)
	testdb.Require(t, len(f.drafts(a)) == 0 && len(f.drafts(b)) == 0, "drafts created after cancel")
}

// fullPayload 建立含支出、收入、預算異動、轉移與投資交易（證券帳戶、代號 VT）的草稿 payload。
func (f *fixture) fullPayload(uid uuid.UUID) map[string]json.RawMessage {
	f.t.Helper()
	ctx := context.Background()
	exp := f.expenseCategory(uid)
	income, err := f.cat.Create(ctx, uid, categories.CreateInput{Kind: categories.KindIncome, Name: "獎金"})
	testdb.Require(f.t, err == nil, "income category: %v", err)
	budget, err := f.cat.Create(ctx, uid, categories.CreateInput{Kind: categories.KindBudget, Name: "生活費"})
	testdb.Require(f.t, err == nil, "budget category: %v", err)
	acc := &accounts.Service{Pool: f.pool}
	mk := func(name string, typ accounts.Type, currency string) uuid.UUID {
		a := accounts.Account{Name: name, Type: typ, Currency: currency}
		if typ == accounts.TypeBrokerage {
			m := accounts.BasketHoldings
			a.BasketMode = &m
		}
		got, err := acc.Create(ctx, uid, a)
		testdb.Require(f.t, err == nil, "account %s: %v", name, err)
		return got.ID
	}
	bank, savings := mk("銀行", accounts.TypeCash, "TWD"), mk("儲蓄", accounts.TypeCash, "TWD")
	broker := mk("證券", accounts.TypeBrokerage, "USD")
	return map[string]json.RawMessage{"finance": json.RawMessage(fmt.Sprintf(`{
		"expenses":[{"amount":"11000","category_id":%q,"item":"房租"}],
		"incomes":[{"amount":"500","category_id":%q,"account_id":%q}],
		"budget_entries":[{"budget_id":%q,"amount":"300","kind":"allocation"}],
		"transfers":[{"from_account_id":%q,"to_account_id":%q,"amount_from":"100","amount_to":"100"}],
		"trades":[{"account_id":%q,"symbol":"VT","asset_class":"equity","quantity":"2","price":"100"}]}`,
		exp, income.ID, bank, budget.ID, bank, savings, broker))}
}

func linesOf(t *testing.T, raw json.RawMessage) finance.Lines {
	t.Helper()
	var l finance.Lines
	testdb.Require(t, json.Unmarshal(raw, &l) == nil, "decode lines %s", raw)
	return l
}

func (f *fixture) templateCount(uid uuid.UUID) int {
	f.t.Helper()
	list, err := f.svc.List(context.Background(), uid)
	testdb.Require(f.t, err == nil, "list: %v", err)
	return len(list)
}

func (f *fixture) cashAccount(uid uuid.UUID) uuid.UUID {
	f.t.Helper()
	a, err := (&accounts.Service{Pool: f.pool}).Create(context.Background(), uid, accounts.Account{Name: "銀行", Type: accounts.TypeCash, Currency: "TWD"})
	testdb.Require(f.t, err == nil, "account: %v", err)
	return a.ID
}

func balancesPayload(acc uuid.UUID) map[string]json.RawMessage {
	return map[string]json.RawMessage{"finance": json.RawMessage(
		fmt.Sprintf(`{"balances":[{"account_id":%q,"amount":"1000"}]}`, acc))}
}

func TestCreateFromDraft_CopiesPayload(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	ctx := context.Background()
	id := f.draft(u, "general", f.fullPayload(u))
	before, err := f.ev.Get(ctx, u, id)
	testdb.Require(t, err == nil, "get draft: %v", err)

	tpl, err := f.svc.CreateFromDraft(ctx, u, recurring.FromDraftInput{
		EventID: id, Name: "每月固定", EveryMonths: 1, DayOfMonth: 5, NextOn: "2026-12-05"})
	testdb.Require(t, err == nil, "from draft: %v", err)
	testdb.Require(t, tpl.EventKind == "general" && tpl.Status == "active" && tpl.Name == "每月固定", "tpl = %+v", tpl)

	got, want := linesOf(t, tpl.Payload["finance"]), linesOf(t, before.Payload["finance"])
	testdb.Require(t, len(got.Expenses) == len(want.Expenses) && len(got.Incomes) == len(want.Incomes) &&
		len(got.BudgetEntries) == len(want.BudgetEntries) && len(got.Transfers) == len(want.Transfers) &&
		len(got.Trades) == len(want.Trades), "lines = %+v, want counts of %+v", got, want)
	testdb.Require(t, len(got.Expenses) == 1 && len(got.Incomes) == 1 && len(got.BudgetEntries) == 1 &&
		len(got.Transfers) == 1 && len(got.Trades) == 1, "counts = %+v", got)
	testdb.Require(t, got.Expenses[0].ID == nil && got.Incomes[0].ID == nil && got.BudgetEntries[0].ID == nil &&
		got.Transfers[0].ID == nil && got.Trades[0].ID == nil, "ids not stripped: %s", tpl.Payload["finance"])
	testdb.Require(t, got.Trades[0].Symbol == "VT", "symbol = %q", got.Trades[0].Symbol)

	after, err := f.ev.Get(ctx, u, id)
	testdb.Require(t, err == nil && after.Status == "draft", "draft after: %+v %v", after, err)
	testdb.Require(t, string(after.Payload["finance"]) == string(before.Payload["finance"]), "draft changed:\n%s\n%s",
		before.Payload["finance"], after.Payload["finance"])
}

func TestCreateFromDraft_KeepsSalaryKind(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	id := f.draft(u, "salary", rentPayload(f.expenseCategory(u), "100"))
	tpl, err := f.svc.CreateFromDraft(context.Background(), u, recurring.FromDraftInput{
		EventID: id, Name: "薪資", EveryMonths: 1, DayOfMonth: 5, NextOn: "2026-12-05"})
	testdb.Require(t, err == nil && tpl.EventKind == "salary", "tpl = %+v %v", tpl, err)
}

func TestCreateFromDraft_RejectsBalances(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	id := f.draft(u, "general", balancesPayload(f.cashAccount(u)))
	_, err := f.svc.CreateFromDraft(context.Background(), u, recurring.FromDraftInput{
		EventID: id, Name: "餘額", EveryMonths: 1, DayOfMonth: 5, NextOn: "2026-12-05"})
	wantApp(t, err, "invalid", "")
	testdb.Require(t, f.templateCount(u) == 0, "template stored")
}

func TestCreateFromDraft_RejectsAmendment(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	ctx := context.Background()
	exp := f.draft(u, "general", rentPayload(f.expenseCategory(u), "100"))
	_, err := f.ev.Confirm(ctx, u, exp)
	testdb.Require(t, err == nil, "confirm: %v", err)
	ev, err := f.ev.Get(ctx, u, exp)
	testdb.Require(t, err == nil, "get: %v", err)
	line := linesOf(t, ev.Payload["finance"]).Expenses[0].ID
	testdb.Require(t, line != nil, "no expense line id")
	am, err := f.ev.CreateDraft(ctx, u, events.CreateInput{Kind: "amendment", OccurredOn: "2026-11-06", Source: events.Source{Type: "manual"},
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(fmt.Sprintf(
			`{"amendments":[{"target":"expense_line","target_id":%q,"action":"void"}]}`, *line))}})
	testdb.Require(t, err == nil, "amendment draft: %v", err)
	_, err = f.svc.CreateFromDraft(ctx, u, recurring.FromDraftInput{
		EventID: am.ID, Name: "修改", EveryMonths: 1, DayOfMonth: 5, NextOn: "2026-12-05"})
	wantApp(t, err, "invalid", "")
	testdb.Require(t, f.templateCount(u) == 0, "template stored")
}

func TestCreateFromDraft_RejectsConfirmed(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	id := f.draft(u, "general", rentPayload(f.expenseCategory(u), "100"))
	_, err := f.ev.Confirm(context.Background(), u, id)
	testdb.Require(t, err == nil, "confirm: %v", err)
	_, err = f.svc.CreateFromDraft(context.Background(), u, recurring.FromDraftInput{
		EventID: id, Name: "房租", EveryMonths: 1, DayOfMonth: 5, NextOn: "2026-12-05"})
	wantApp(t, err, "invalid", "from_event_id")
	testdb.Require(t, f.templateCount(u) == 0, "template stored")
}

func TestCreateFromDraft_RejectsOtherUser(t *testing.T) {
	f := setup(t)
	a, b := testdb.NewUser(t, f.pool), testdb.NewUser(t, f.pool)
	id := f.draft(a, "general", rentPayload(f.expenseCategory(a), "100"))
	_, err := f.svc.CreateFromDraft(context.Background(), b, recurring.FromDraftInput{
		EventID: id, Name: "房租", EveryMonths: 1, DayOfMonth: 5, NextOn: "2026-12-05"})
	wantApp(t, err, "not_found", "")
	testdb.Require(t, f.templateCount(a) == 0 && f.templateCount(b) == 0, "template stored")
}

func TestUpdate_RejectsBalancesInNewPayload(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	tpl := f.create(u, rent(f.expenseCategory(u), "2026-11-05"))
	upd := tpl
	upd.Payload = balancesPayload(f.cashAccount(u))
	_, err := f.svc.Update(context.Background(), u, tpl.ID, upd)
	wantApp(t, err, "invalid", "")
	testdb.Require(t, strings.Contains(string(f.template(u, tpl.ID).Payload["finance"]), "11000"), "payload replaced")
}

// 舊範本（驗證加嚴前建立）含餘額：payload 不變時仍可暫停、改名、改週期。
func TestUpdate_LegacyBalancesCanPause(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	ctx := context.Background()
	acc := f.cashAccount(u)
	raw, _ := json.Marshal(balancesPayload(acc))
	var id uuid.UUID
	err := testdb.Superuser(t, f.pool).QueryRow(ctx, `INSERT INTO core.recurring_templates (user_id, name, event_kind, payload, every_months, day_of_month, next_on)
		VALUES ($1, '舊範本', 'general', $2::jsonb, 1, 5, '2026-11-05') RETURNING id`, u, raw).Scan(&id)
	testdb.Require(t, err == nil, "seed legacy: %v", err)

	got, err := f.svc.Update(ctx, u, id, recurring.Template{Name: "舊範本（暫停）", EventKind: "general", Payload: balancesPayload(acc),
		EveryMonths: 2, DayOfMonth: 5, NextOn: "2026-11-05", Status: "paused"})
	testdb.Require(t, err == nil && got.Status == "paused" && got.EveryMonths == 2 && got.Name == "舊範本（暫停）", "update: %+v %v", got, err)
}

func TestDelete_RemovesTemplateKeepsDrafts(t *testing.T) {
	f := setup(t)
	a, b := testdb.NewUser(t, f.pool), testdb.NewUser(t, f.pool)
	ctx := context.Background()
	tpl := f.create(a, rent(f.expenseCategory(a), "2026-11-05"))
	f.generate("2026-11-05")
	ds := f.drafts(a)
	testdb.Require(t, len(ds) == 1, "drafts = %d", len(ds))
	ref := ds[0].Source.Ref

	wantApp(t, f.svc.Delete(ctx, b, tpl.ID), "not_found", "")
	testdb.Require(t, f.templateCount(a) == 1, "B deleted A's template")
	testdb.Require(t, f.svc.Delete(ctx, a, tpl.ID) == nil, "delete")
	testdb.Require(t, f.templateCount(a) == 0, "template still listed")
	wantApp(t, f.svc.Delete(ctx, a, tpl.ID), "not_found", "")

	ds = f.drafts(a)
	testdb.Require(t, len(ds) == 1 && ds[0].Source.Ref == ref, "drafts after delete = %+v", ds)
	_, err := f.ev.Confirm(ctx, a, ds[0].ID)
	testdb.Require(t, err == nil, "confirm after delete: %v", err)
}

func TestGenerateDue_WithTrade(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	ctx := context.Background()
	tpl := f.create(u, recurring.Template{Name: "定期定額", EventKind: "general", Payload: f.fullPayload(u),
		EveryMonths: 1, DayOfMonth: 5, NextOn: "2026-12-05"})
	testdb.Require(t, len(linesOf(t, tpl.Payload["finance"]).Trades) == 1, "template trades = %s", tpl.Payload["finance"])
	res := f.generate("2026-12-05")
	testdb.Require(t, same(res, recurring.GenerateResult{Created: 1}), "result = %+v", res)
	var gen events.Event
	for _, d := range f.drafts(u) {
		if d.Source.Type == "recurring" {
			gen = d
		}
	}
	testdb.Require(t, gen.ID != uuid.Nil, "no generated draft")
	full, err := f.ev.Get(ctx, u, gen.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	l := linesOf(t, full.Payload["finance"])
	testdb.Require(t, len(l.Trades) == 1 && l.Trades[0].Symbol == "VT", "trades = %+v", l.Trades)
}

// withoutManual 去掉手動建立的事件（建立範本用的來源草稿），讓測試只看範本產生的事件。
func withoutManual(list []events.Event) []events.Event {
	out := []events.Event{}
	for _, e := range list {
		if e.Source.Type != "manual" {
			out = append(out, e)
		}
	}
	return out
}

// 範本引用的分類封存後：只改名稱、週期、狀態不驗證內容；改內容仍擋下。
func TestUpdate_ArchivedCategoryCanPauseAndRename(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	tpl := f.create(u, rent(cat, "2026-11-05"))
	_, err := f.cat.Archive(ctx, u, cat)
	testdb.Require(t, err == nil, "archive: %v", err)

	upd := tpl
	upd.Name, upd.Status, upd.DayOfMonth, upd.NextOn = "舊房租", "paused", 10, "2026-12-10"
	got, err := f.svc.Update(ctx, u, tpl.ID, upd)
	testdb.Require(t, err == nil && got.Name == "舊房租" && got.Status == "paused", "pause/rename: %+v %v", got, err)

	upd.Payload = rentPayload(cat, "12000")
	_, err = f.svc.Update(ctx, u, tpl.ID, upd)
	wantApp(t, err, "invalid", "")
}

// 範本列表的 problem：正常為 nil；分類封存為「分類已封存」；分類刪除後為「分類不存在」。
func TestList_Problem(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	other, err := f.cat.Create(ctx, u, categories.CreateInput{Kind: categories.KindExpense, Name: "水電"})
	testdb.Require(t, err == nil, "create: %v", err)
	okCat := other.ID
	tpl := f.create(u, rent(cat, "2026-11-05"))
	fine := f.create(u, rent(okCat, "2026-11-05"))

	problemOf := func(id uuid.UUID) *recurring.Problem {
		t.Helper()
		list, err := f.svc.List(ctx, u)
		testdb.Require(t, err == nil, "list: %v", err)
		for _, x := range list {
			if x.ID == id {
				return x.Problem
			}
		}
		t.Fatalf("template %s not found", id)
		return nil
	}
	testdb.Require(t, problemOf(tpl.ID) == nil && problemOf(fine.ID) == nil, "正常範本不應有 problem")

	_, err = f.cat.Archive(ctx, u, cat)
	testdb.Require(t, err == nil, "archive: %v", err)
	p := problemOf(tpl.ID)
	testdb.Require(t, p != nil && p.Message == "分類已封存", "archived problem = %+v", p)
	testdb.Require(t, problemOf(fine.ID) == nil, "其他範本不受影響")

	// 建立範本用的草稿捨棄後，分類就沒有被使用，可以刪除
	drafts, err := f.ev.List(ctx, u, events.ListFilter{Status: "draft", Limit: 200})
	testdb.Require(t, err == nil, "list drafts: %v", err)
	for _, d := range drafts {
		testdb.Require(t, f.ev.Discard(ctx, u, d.ID) == nil, "discard")
	}
	testdb.Require(t, f.cat.Delete(ctx, u, cat) == nil, "delete category")
	p = problemOf(tpl.ID)
	testdb.Require(t, p != nil && p.Message == "分類不存在", "deleted problem = %+v", p)
}

func TestCreateFromDraft_RequiresEventID(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	_, err := f.svc.CreateFromDraft(context.Background(), u, recurring.FromDraftInput{
		Name: "房租", EveryMonths: 1, DayOfMonth: 5, NextOn: "2026-12-05"})
	wantApp(t, err, "invalid", "from_event_id")

	do := httpDo(f)
	rec := do("alice", "POST", "/v1/recurring", `{"name":"房租","every_months":1,"day_of_month":5,"next_on":"2026-12-05"}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "from_event_id"),
		"missing from_event_id: %d %s", rec.Code, rec.Body)
}

// 有人正在改範本內容時，只改名稱的請求要等對方提交，再以新內容比對；
// 舊內容（引用已封存分類）與新內容不同，必須重新驗證而失敗，不能未驗證地寫回。
func TestUpdate_ConcurrentPayloadChangeRevalidates(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	ctx := context.Background()
	cat := f.expenseCategory(u)
	tpl := f.create(u, rent(cat, "2026-11-05"))
	_, err := f.cat.Archive(ctx, u, cat)
	testdb.Require(t, err == nil, "archive: %v", err)
	cat2, err := f.cat.Create(ctx, u, categories.CreateInput{Kind: categories.KindExpense, Name: "水電"})
	testdb.Require(t, err == nil, "create cat2: %v", err)
	newPayload, err := json.Marshal(rentPayload(cat2.ID, "11000"))
	testdb.Require(t, err == nil, "marshal: %v", err)

	hold, err := f.pool.Begin(ctx)
	testdb.Require(t, err == nil, "begin: %v", err)
	defer func() { _ = hold.Rollback(ctx) }()
	_, err = hold.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, u.String())
	testdb.Require(t, err == nil, "set user: %v", err)
	_, err = hold.Exec(ctx, `UPDATE core.recurring_templates SET payload = $2 WHERE id = $1`, tpl.ID, newPayload)
	testdb.Require(t, err == nil, "hold update: %v", err)

	done := make(chan error, 1)
	go func() {
		_, err := f.svc.Update(ctx, u, tpl.ID, recurring.Template{Name: "房租改名", EventKind: "general",
			Payload: tpl.Payload, EveryMonths: 1, DayOfMonth: 5, NextOn: "2026-11-05", Status: "active"})
		done <- err
	}()
	waitBlocked(t, f.pool, 1)
	testdb.Require(t, hold.Commit(ctx) == nil, "commit hold")
	err = <-done

	wantApp(t, err, "invalid", "")
	got := f.template(u, tpl.ID)
	testdb.Require(t, got.Name == "房租" && strings.Contains(string(got.Payload["finance"]), cat2.ID.String()),
		"template = %+v %s", got, got.Payload["finance"])
	testdb.Require(t, len(f.allEvents(u)) == 0, "validation left events behind")
}

// 他人或不存在的範本一律先回 not_found，不因 next_on 太舊而回 invalid。
func TestUpdate_NotFoundBeforeNextOnCheck(t *testing.T) {
	f := setup(t)
	a := testdb.NewUser(t, f.pool)
	b := testdb.NewUser(t, f.pool)
	tpl := f.create(a, rent(f.expenseCategory(a), "2026-11-05"))
	old := tpl
	old.NextOn = "2020-01-05"
	_, err := f.svc.Update(context.Background(), b, tpl.ID, old)
	wantApp(t, err, "not_found", "")
	_, err = f.svc.Update(context.Background(), a, uuid.New(), old)
	wantApp(t, err, "not_found", "")
	_, err = f.svc.Update(context.Background(), a, tpl.ID, old)
	wantApp(t, err, "invalid", "next_on")
}

func TestGenerate_DeductionConfirmedLater(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	cash, err := (&accounts.Service{Pool: f.pool}).Create(context.Background(), u,
		accounts.Account{Name: "現金", Type: accounts.TypeCash, Currency: "TWD"})
	testdb.Require(t, err == nil, "create cash: %v", err)
	base := f.draft(u, "general", map[string]json.RawMessage{"finance": json.RawMessage(
		fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"50000"}]}`, cash.ID))})
	_, err = f.ev.Confirm(context.Background(), u, base)
	testdb.Require(t, err == nil, "confirm base: %v", err)

	tpl := rent(cat, "2026-11-05")
	tpl.Payload = map[string]json.RawMessage{"finance": json.RawMessage(fmt.Sprintf(
		`{"expenses":[{"amount":"11000","category_id":%q}],"balances":[{"account_id":"%s","delta":"-11000"}]}`, cat, cash.ID))}
	f.create(u, tpl)
	f.generate("2026-11-05")
	ds := f.drafts(u)
	testdb.Require(t, len(ds) == 1, "drafts = %d", len(ds))
	full, err := f.ev.Get(context.Background(), u, ds[0].ID)
	testdb.Require(t, err == nil, "get: %v", err)
	var l finance.Lines
	testdb.Require(t, json.Unmarshal(full.Payload["finance"], &l) == nil && len(l.Balances) == 1, "payload %s", full.Payload["finance"])
	b := l.Balances[0]
	testdb.Require(t, b.Delta != nil && b.Delta.String() == "-11000" && b.Before != nil && b.Before.String() == "50000", "balance %+v", b)
	conf, err := f.ev.Confirm(context.Background(), u, ds[0].ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	testdb.Require(t, conf.Status == "confirmed", "status %s", conf.Status)
}

func TestUpdate_AcceptsDeductionTemplate(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	cash, err := (&accounts.Service{Pool: f.pool}).Create(context.Background(), u,
		accounts.Account{Name: "現金", Type: accounts.TypeCash, Currency: "TWD"})
	testdb.Require(t, err == nil, "create cash: %v", err)
	tpl := f.create(u, rent(cat, "2026-11-05"))
	upd := rent(cat, "2026-11-05")
	upd.Status = "active"
	upd.Payload = map[string]json.RawMessage{"finance": json.RawMessage(fmt.Sprintf(
		`{"expenses":[{"amount":"11000","category_id":%q}],"balances":[{"account_id":"%s","delta":"-11000","amount":"9","before":"5","balance_on":"2026-11-01"}]}`, cat, cash.ID))}
	got, err := f.svc.Update(context.Background(), u, tpl.ID, upd)
	testdb.Require(t, err == nil, "update: %v", err)
	var l finance.Lines
	testdb.Require(t, json.Unmarshal(got.Payload["finance"], &l) == nil && len(l.Balances) == 1, "payload %s", got.Payload["finance"])
	b := l.Balances[0]
	testdb.Require(t, b.Delta != nil && b.Delta.String() == "-11000" && b.Amount.IsZero() && b.Before == nil && b.BalanceOn == nil && b.PrevAmount == nil, "balance %+v", b)
	stored := f.template(u, tpl.ID)
	testdb.Require(t, !strings.Contains(string(stored.Payload["finance"]), "before"), "stored %s", stored.Payload["finance"])
}
