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

func (f *fixture) create(uid uuid.UUID, tpl recurring.Template) recurring.Template {
	f.t.Helper()
	out, err := f.svc.Create(context.Background(), uid, tpl)
	testdb.Require(f.t, err == nil, "create template: %v", err)
	return out
}

func (f *fixture) drafts(uid uuid.UUID) []events.Event {
	f.t.Helper()
	list, err := f.ev.List(context.Background(), uid, events.ListFilter{Status: "draft", Limit: 200})
	testdb.Require(f.t, err == nil, "list drafts: %v", err)
	return list
}

func (f *fixture) allEvents(uid uuid.UUID) []events.Event {
	f.t.Helper()
	list, err := f.ev.List(context.Background(), uid, events.ListFilter{Limit: 200})
	testdb.Require(f.t, err == nil, "list events: %v", err)
	return list
}

func (f *fixture) template(uid, id uuid.UUID) recurring.Template {
	f.t.Helper()
	list, err := f.svc.List(context.Background(), uid)
	testdb.Require(f.t, err == nil, "list templates: %v", err)
	for _, x := range list {
		if x.ID == id {
			return x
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

func TestCreate_RejectsInvalidPayload(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	tpl := rent(cat, "2026-11-05")
	tpl.Payload = rentPayload(cat, "0")
	_, err := f.svc.Create(context.Background(), u, tpl)
	wantApp(t, err, "invalid", "")
	testdb.Require(t, len(f.allEvents(u)) == 0, "CheckDraft left events behind")
	list, err := f.svc.List(context.Background(), u)
	testdb.Require(t, err == nil && len(list) == 0, "template was stored: %v %v", list, err)
}

func TestCreate_ValidatesFields(t *testing.T) {
	f := setup(t)
	u := testdb.NewUser(t, f.pool)
	cat := f.expenseCategory(u)
	cases := []struct {
		field string
		mod   func(*recurring.Template)
	}{
		{"name", func(x *recurring.Template) { x.Name = "  " }},
		{"name", func(x *recurring.Template) { x.Name = strings.Repeat("租", 51) }},
		{"event_kind", func(x *recurring.Template) { x.EventKind = "amendment" }},
		{"every_months", func(x *recurring.Template) { x.EveryMonths = 0 }},
		{"every_months", func(x *recurring.Template) { x.EveryMonths = 13 }},
		{"day_of_month", func(x *recurring.Template) { x.DayOfMonth = 0 }},
		{"day_of_month", func(x *recurring.Template) { x.DayOfMonth = 32 }},
		{"next_on", func(x *recurring.Template) { x.NextOn = "2026-02-30" }},
		{"status", func(x *recurring.Template) { x.Status = "archived" }},
	}
	for _, c := range cases {
		tpl := rent(cat, "2026-11-05")
		c.mod(&tpl)
		_, err := f.svc.Create(context.Background(), u, tpl)
		wantApp(t, err, "invalid", c.field)
	}
	got := f.create(u, rent(cat, "2026-11-05"))
	testdb.Require(t, got.Status == "active" && got.ID != uuid.Nil && got.NextOn == "2026-11-05", "created = %+v", got)
	testdb.Require(t, strings.Contains(string(got.Payload["finance"]), "11000"), "payload = %s", got.Payload["finance"])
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

func TestRLS_AppRoleSeesOwnRowsOnlyAndCannotDelete(t *testing.T) {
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

	err = db.WithUserTx(ctx, f.pool, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM core.recurring_templates`)
		return err
	})
	testdb.Require(t, pgCode(err) == "42501", "DELETE: want 42501, got %v", err)

	// recurring_due 跨使用者回傳，且連線上 app.user_id 已設定為空字串時也不會出錯。
	err = db.WithUserTx(ctx, f.pool, a, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', '', true)`); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM core.recurring_due('2026-11-05')`).Scan(&n)
	})
	testdb.Require(t, err == nil && n == 2, "recurring_due: n=%d err=%v", n, err)
	err = f.pool.QueryRow(ctx, `SELECT count(*) FROM core.recurring_due('2026-11-04')`).Scan(&n)
	testdb.Require(t, err == nil && n == 0, "recurring_due not yet due: n=%d err=%v", n, err)
}

func TestHTTP_RecurringRoutes(t *testing.T) {
	f := setup(t)
	h := server.New(f.pool, authtest.Verifier{})
	do := func(token, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:"+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	// 以 HTTP 建立分類，取得 alice 的 user id 對應的分類。
	rec := do("alice", "POST", "/v1/categories", `{"kind":"expense","name":"居住"}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "parent: %d %s", rec.Code, rec.Body)
	var parent struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &parent)
	rec = do("alice", "POST", "/v1/categories", `{"kind":"expense","name":"房租","parent_id":"`+parent.ID+`"}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "child: %d %s", rec.Code, rec.Body)
	var child struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &child)

	body := `{"name":"房租","event_kind":"general","every_months":1,"day_of_month":5,"next_on":"2026-11-05",
		"payload":{"finance":{"expenses":[{"amount":"11000","category_id":"` + child.ID + `"}]}}}`
	rec = do("alice", "POST", "/v1/recurring", body)
	testdb.Require(t, rec.Code == http.StatusCreated, "create: %d %s", rec.Code, rec.Body)
	var created recurring.Template
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &created) == nil && created.Status == "active", "body = %s", rec.Body)

	rec = do("alice", "GET", "/v1/recurring", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), created.ID.String()), "list: %d %s", rec.Code, rec.Body)

	paused := strings.Replace(body, `"name":"房租"`, `"name":"房租","status":"paused"`, 1)
	rec = do("alice", "PUT", "/v1/recurring/"+created.ID.String(), paused)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"status":"paused"`), "put: %d %s", rec.Code, rec.Body)

	rec = do("bob", "PUT", "/v1/recurring/"+created.ID.String(), paused)
	testdb.Require(t, rec.Code == http.StatusNotFound, "bob put: %d %s", rec.Code, rec.Body)
	rec = do("alice", "PUT", "/v1/recurring/not-a-uuid", paused)
	testdb.Require(t, rec.Code == http.StatusBadRequest, "bad id: %d %s", rec.Code, rec.Body)
	rec = do("alice", "POST", "/v1/recurring", `{"name":""}`)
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
	_, err := f.svc.Create(context.Background(), u, rent(cat, "2025-11-18"))
	wantApp(t, err, "invalid", "next_on")
	testdb.Require(t, strings.Contains(err.Error(), "2025-11-19"), "message should mention earliest date: %v", err)
	_, err = f.svc.Create(context.Background(), u, rent(cat, "0001-01-01"))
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

	_, err = f.svc.Create(ctx, u, rent(cat, "2026-12-05"))
	wantApp(t, err, "invalid", "status")
	testdb.Require(t, strings.Contains(err.Error(), "100"), "message should mention limit: %v", err)

	// 暫停的範本不計入上限；但重新啟用時要檢查。
	paused := rent(cat, "2026-12-05")
	paused.Status = "paused"
	p := f.create(u, paused)
	_, err = f.svc.Update(ctx, u, p.ID, rent(cat, "2026-12-05"))
	wantApp(t, err, "invalid", "status")

	// 已經 active 的範本修改內容不受影響。
	list, err := f.svc.List(ctx, u)
	testdb.Require(t, err == nil, "list: %v", err)
	var active recurring.Template
	for _, x := range list {
		if x.Status == "active" {
			active = x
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
