package metrics_test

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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/analytics/metrics"
	"keel/internal/auth/authtest"
	"keel/internal/core/events"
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
	ctx  context.Context
	pool *pgxpool.Pool
	uid  uuid.UUID
	svc  *metrics.Service
	ev   *events.Service
	cat  *categories.Service
	acct *accounts.Service
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	return &fixture{
		t:    t,
		ctx:  context.Background(),
		pool: pool,
		uid:  testdb.NewUser(t, pool),
		svc:  &metrics.Service{Pool: pool},
		ev:   &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}},
		cat:  &categories.Service{Pool: pool},
		acct: &accounts.Service{Pool: pool},
	}
}

func (f *fixture) category(kind categories.Kind, name string, parent *uuid.UUID, nature *categories.Nature) uuid.UUID {
	f.t.Helper()
	c, err := f.cat.Create(f.ctx, f.uid, categories.CreateInput{Kind: kind, Name: name, ParentID: parent, Nature: nature})
	testdb.Require(f.t, err == nil, "create category %s: %v", name, err)
	return c.ID
}

func (f *fixture) account(name, currency string) uuid.UUID {
	f.t.Helper()
	a, err := f.acct.Create(f.ctx, f.uid, accounts.Account{Name: name, Type: accounts.TypeCash, Currency: currency})
	testdb.Require(f.t, err == nil, "create account %s: %v", name, err)
	return a.ID
}

func (f *fixture) draftEvent(on, lines string) events.Event {
	f.t.Helper()
	ev, err := f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: "general", OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	return ev
}

func (f *fixture) confirmEvent(on, lines string) events.Event {
	f.t.Helper()
	ev := f.draftEvent(on, lines)
	got, err := f.ev.Confirm(f.ctx, f.uid, ev.ID)
	testdb.Require(f.t, err == nil, "confirm: %v", err)
	return got
}

func incomeJSON(cat uuid.UUID, amount string) string {
	return fmt.Sprintf(`{"incomes":[{"amount":"%s","category_id":"%s"}]}`, amount, cat)
}

func expenseJSON(cat uuid.UUID, amount string) string {
	return fmt.Sprintf(`{"expenses":[{"amount":"%s","category_id":"%s"}]}`, amount, cat)
}

func (f *fixture) earn(on string, cat uuid.UUID, amount string) events.Event {
	f.t.Helper()
	return f.confirmEvent(on, incomeJSON(cat, amount))
}

func (f *fixture) spend(on string, cat uuid.UUID, amount string) events.Event {
	f.t.Helper()
	return f.confirmEvent(on, expenseJSON(cat, amount))
}

func wantApp(t *testing.T, err error, code string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae), "want apperr %s, got %v", code, err)
	testdb.Require(t, ae.Code == code, "want %s, got %s (%s)", code, ae.Code, ae.Message)
}

func incomeAll() metrics.Term { return metrics.Term{Sign: 1, Source: metrics.SourceIncome} }

func simpleRatio(name string) metrics.Definition {
	return metrics.Definition{
		Kind:        "ratio",
		Name:        name,
		Numerator:   []metrics.Term{incomeAll()},
		Denominator: []metrics.Term{incomeAll()},
	}
}

func TestList_SeedsDefaultSavingsRateOnce(t *testing.T) {
	f := setup(t)
	list, err := f.svc.List(f.ctx, f.uid)
	testdb.Require(t, err == nil, "list: %v", err)
	testdb.Require(t, len(list) == 1 && list[0].Name == "儲蓄率" && list[0].Kind == "ratio" && list[0].Status == "active",
		"first list: %+v", list)
	testdb.Require(t, len(list[0].Numerator) == 3 && len(list[0].Denominator) == 2, "default terms: %+v", list[0])
	list, err = f.svc.List(f.ctx, f.uid)
	testdb.Require(t, err == nil && len(list) == 1, "second list: %v %+v", err, list)

	var n int
	err = db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(f.ctx, `SELECT count(*) FROM analytics.metric_definition_changes WHERE action='create'`).Scan(&n)
	})
	testdb.Require(t, err == nil && n == 1, "create changes = %d (%v)", n, err)
}

func TestList_ConcurrentFirstListSeedsOnce(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = f.svc.List(f.ctx, f.uid)
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		testdb.Require(t, err == nil, "list: %v", err)
	}
	list, err := f.svc.List(f.ctx, f.uid)
	testdb.Require(t, err == nil && len(list) == 1, "list: %v %+v", err, list)
}

func TestCreate_ValidatesTerms(t *testing.T) {
	f := setup(t)
	tag := f.category(categories.KindTag, "PRP", nil, nil)
	food := f.category(categories.KindExpense, "伙食", nil, nil)

	d := simpleRatio("A")
	d.Numerator = []metrics.Term{{Sign: 2, Source: metrics.SourceIncome}}
	_, err := f.svc.Create(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")

	d = simpleRatio("A")
	d.Numerator = []metrics.Term{{Sign: 1, Source: metrics.SourceIncome, Filter: metrics.Filter{TagIDs: []uuid.UUID{tag}}}}
	_, err = f.svc.Create(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")

	d = simpleRatio("A")
	d.Denominator = nil
	_, err = f.svc.Create(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")

	// 分類種類與 Source 不符、ID 不存在、未知 Source、未知性質。
	d = simpleRatio("A")
	d.Numerator = []metrics.Term{{Sign: 1, Source: metrics.SourceIncome, Filter: metrics.Filter{CategoryIDs: []uuid.UUID{food}}}}
	_, err = f.svc.Create(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")

	d = simpleRatio("A")
	d.Numerator = []metrics.Term{{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{TagIDs: []uuid.UUID{uuid.New()}}}}
	_, err = f.svc.Create(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")

	d = simpleRatio("A")
	d.Numerator = []metrics.Term{{Sign: 1, Source: "asset"}}
	_, err = f.svc.Create(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")

	d = simpleRatio("A")
	d.Numerator = []metrics.Term{{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{Natures: []string{"luxury"}}}}
	_, err = f.svc.Create(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")

	// report：至少一個 Item，名稱不得重複或為空。
	_, err = f.svc.Create(f.ctx, f.uid, metrics.Definition{Kind: "report", Name: "R"})
	wantApp(t, err, "invalid")
	_, err = f.svc.Create(f.ctx, f.uid, metrics.Definition{Kind: "report", Name: "R", Items: []metrics.Item{
		{Name: "甲", Terms: []metrics.Term{incomeAll()}}, {Name: "甲", Terms: []metrics.Term{incomeAll()}}}})
	wantApp(t, err, "invalid")
	_, err = f.svc.Create(f.ctx, f.uid, metrics.Definition{Kind: "report", Name: "R", Items: []metrics.Item{
		{Name: " ", Terms: []metrics.Term{incomeAll()}}}})
	wantApp(t, err, "invalid")

	got, err := f.svc.Create(f.ctx, f.uid, simpleRatio("A"))
	testdb.Require(t, err == nil && got.ID != uuid.Nil && got.Status == "active", "valid create: %v %+v", err, got)
	_, err = f.svc.Create(f.ctx, f.uid, simpleRatio("A"))
	wantApp(t, err, "conflict")
}

func TestCreate_YearOnlyForReport(t *testing.T) {
	f := setup(t)
	y := 2026
	d := simpleRatio("A")
	d.Year = &y
	_, err := f.svc.Create(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")

	r := metrics.Definition{Kind: "report", Name: "報稅", Year: &y, Items: []metrics.Item{{Name: "收入", Terms: []metrics.Term{incomeAll()}}}}
	got, err := f.svc.Create(f.ctx, f.uid, r)
	testdb.Require(t, err == nil && got.Year != nil && *got.Year == 2026, "report create: %v %+v", err, got)
	// 同名但不同年度可以並存。
	y2 := 2027
	r.Year = &y2
	_, err = f.svc.Create(f.ctx, f.uid, r)
	testdb.Require(t, err == nil, "next year: %v", err)
}

func TestUpdate_LogsBeforeAfter(t *testing.T) {
	f := setup(t)
	d, err := f.svc.Create(f.ctx, f.uid, simpleRatio("A"))
	testdb.Require(t, err == nil, "create: %v", err)
	upd := simpleRatio("B")
	upd.Numerator = append(upd.Numerator, metrics.Term{Sign: -1, Source: metrics.SourceExpense})
	got, err := f.svc.Update(f.ctx, f.uid, d.ID, upd)
	testdb.Require(t, err == nil && got.Name == "B" && len(got.Numerator) == 2, "update: %v %+v", err, got)

	var n int
	var before, after string
	err = db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(f.ctx, `SELECT count(*), max(before::text), max(after::text)
			FROM analytics.metric_definition_changes WHERE definition_id=$1 AND action='update'`, d.ID).Scan(&n, &before, &after)
	})
	testdb.Require(t, err == nil && n == 1, "update changes = %d (%v)", n, err)
	testdb.Require(t, before != after && strings.Contains(before, `"A"`) && strings.Contains(after, `"B"`), "before=%s after=%s", before, after)

	arch, err := f.svc.Archive(f.ctx, f.uid, d.ID)
	testdb.Require(t, err == nil && arch.Status == "archived", "archive: %v %+v", err, arch)
	_, err = f.svc.Update(f.ctx, f.uid, d.ID, upd)
	wantApp(t, err, "conflict")
	list, err := f.svc.List(f.ctx, f.uid)
	testdb.Require(t, err == nil && len(list) == 1 && list[0].Status == "archived", "list keeps archived: %v %+v", err, list)
}

func TestMetricDefinitionChanges_UpdateDenied(t *testing.T) {
	f := setup(t)
	_, err := f.svc.Create(f.ctx, f.uid, simpleRatio("A"))
	testdb.Require(t, err == nil, "create: %v", err)
	err = db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE analytics.metric_definition_changes SET action='update'`)
		return err
	})
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "want 42501, got %v", err)
	err = db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `DELETE FROM analytics.metric_definitions`)
		return err
	})
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "delete definitions: want 42501, got %v", err)
}

func TestMetrics_OtherUserNotFound(t *testing.T) {
	f := setup(t)
	d, err := f.svc.Create(f.ctx, f.uid, simpleRatio("A"))
	testdb.Require(t, err == nil, "create: %v", err)
	ub := testdb.NewUser(t, f.pool)
	_, err = f.svc.Get(f.ctx, ub, d.ID)
	wantApp(t, err, "not_found")
	_, err = f.svc.Update(f.ctx, ub, d.ID, simpleRatio("X"))
	wantApp(t, err, "not_found")
	_, err = f.svc.Evaluate(f.ctx, ub, d.ID, metrics.EvalQuery{})
	wantApp(t, err, "not_found")
	_, err = f.svc.Archive(f.ctx, ub, d.ID)
	wantApp(t, err, "not_found")
	// B 引用 A 的分類也不行。
	aCat := f.category(categories.KindIncome, "薪資", nil, nil)
	bd := simpleRatio("B")
	bd.Numerator = []metrics.Term{{Sign: 1, Source: metrics.SourceIncome, Filter: metrics.Filter{CategoryIDs: []uuid.UUID{aCat}}}}
	_, err = f.svc.Create(f.ctx, ub, bd)
	wantApp(t, err, "invalid")
}

func TestHTTP_MetricsRoutes(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	do := func(user, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:"+user)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := do("alice", "GET", "/v1/metrics", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "儲蓄率"), "list = %d %s", rec.Code, rec.Body)

	body := `{"kind":"ratio","name":"收入比","numerator":[{"sign":1,"source":"income"}],"denominator":[{"sign":1,"source":"income"}]}`
	rec = do("alice", "POST", "/v1/metrics", body)
	testdb.Require(t, rec.Code == http.StatusCreated, "create = %d %s", rec.Code, rec.Body)
	var d metrics.Definition
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &d) == nil && d.ID != uuid.Nil, "decode %s", rec.Body)

	rec = do("alice", "PUT", "/v1/metrics/"+d.ID.String(), strings.Replace(body, "收入比", "收入比2", 1))
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "收入比2"), "update = %d %s", rec.Code, rec.Body)

	rec = do("alice", "POST", "/v1/metrics/"+d.ID.String()+"/evaluate", `{"period":"total"}`)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"ratio"`), "evaluate = %d %s", rec.Code, rec.Body)

	rec = do("bob", "POST", "/v1/metrics/"+d.ID.String()+"/evaluate", `{}`)
	testdb.Require(t, rec.Code == http.StatusNotFound, "bob evaluate = %d %s", rec.Code, rec.Body)

	rec = do("alice", "POST", "/v1/metrics/"+d.ID.String()+"/archive", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"archived"`), "archive = %d %s", rec.Code, rec.Body)
}

func (f *fixture) changeCount() int {
	f.t.Helper()
	var n int
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(f.ctx, `SELECT count(*) FROM analytics.metric_definition_changes`).Scan(&n)
	})
	testdb.Require(f.t, err == nil, "count changes: %v", err)
	return n
}

// Validate 執行與 Create／Update 相同的驗證，但不寫入任何資料。
func TestValidate_DoesNotPersist(t *testing.T) {
	f := setup(t)
	existing, err := f.svc.Create(f.ctx, f.uid, simpleRatio("A"))
	testdb.Require(t, err == nil, "create: %v", err)
	changes := f.changeCount()

	// 新建：回傳正規化定義（ID 為空、status active），不寫入。
	got, err := f.svc.Validate(f.ctx, f.uid, simpleRatio("  B  "))
	testdb.Require(t, err == nil, "validate new: %v", err)
	testdb.Require(t, got.ID == uuid.Nil && got.Name == "B" && got.Status == "active" && got.Numerator[0].Filter.TagIDs != nil, "got %+v", got)

	// 修改既有定義：回傳新內容，原定義不變。
	got, err = f.svc.Validate(f.ctx, f.uid, metrics.Definition{ID: existing.ID, Name: "C",
		Numerator: []metrics.Term{incomeAll()}, Denominator: []metrics.Term{incomeAll()}})
	testdb.Require(t, err == nil && got.ID == existing.ID && got.Name == "C" && got.Kind == "ratio", "validate update: %+v %v", got, err)
	cur, err := f.svc.Get(f.ctx, f.uid, existing.ID)
	testdb.Require(t, err == nil && cur.Name == "A", "persisted: %+v %v", cur, err)

	list, err := f.svc.List(f.ctx, f.uid)
	testdb.Require(t, err == nil && len(list) == 1, "list %+v %v", list, err)
	testdb.Require(t, f.changeCount() == changes, "changes logged by Validate")

	// 與 Create 相同的錯誤：格式、他人分類、重複名稱；修改時：類型不可變、他人定義。
	d := simpleRatio("D")
	d.Denominator = nil
	_, err = f.svc.Validate(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")
	ub := testdb.NewUser(t, f.pool)
	cat, err := f.cat.Create(f.ctx, ub, categories.CreateInput{Kind: categories.KindIncome, Name: "薪資"})
	testdb.Require(t, err == nil, "other category: %v", err)
	d = simpleRatio("D")
	d.Numerator = []metrics.Term{{Sign: 1, Source: metrics.SourceIncome, Filter: metrics.Filter{CategoryIDs: []uuid.UUID{cat.ID}}}}
	_, err = f.svc.Validate(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")
	_, err = f.svc.Validate(f.ctx, f.uid, simpleRatio("A"))
	wantApp(t, err, "conflict")
	_, err = f.svc.Validate(f.ctx, f.uid, metrics.Definition{ID: existing.ID, Kind: "report", Name: "A",
		Items: []metrics.Item{{Name: "x", Terms: []metrics.Term{incomeAll()}}}})
	wantApp(t, err, "invalid")
	_, err = f.svc.Validate(f.ctx, ub, metrics.Definition{ID: existing.ID, Name: "X",
		Numerator: []metrics.Term{incomeAll()}, Denominator: []metrics.Term{incomeAll()}})
	wantApp(t, err, "not_found")
}

func TestCreate_DedupesFilterIDs(t *testing.T) {
	f := setup(t)
	food := f.category(categories.KindExpense, "伙食", nil, nil)
	d := simpleRatio("A")
	d.Numerator = []metrics.Term{{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{
		CategoryIDs: []uuid.UUID{food, food, food},
		Natures:     []string{"consumption", "consumption"},
	}}}
	got, err := f.svc.Create(f.ctx, f.uid, d)
	testdb.Require(t, err == nil, "create: %v", err)
	flt := got.Numerator[0].Filter
	testdb.Require(t, len(flt.CategoryIDs) == 1 && flt.CategoryIDs[0] == food && len(flt.Natures) == 1, "filter %+v", flt)
	stored, err := f.svc.Get(f.ctx, f.uid, got.ID)
	testdb.Require(t, err == nil && len(stored.Numerator[0].Filter.CategoryIDs) == 1, "get: %v %+v", err, stored)
}

func TestCreate_LimitsTermsAndFilterIDs(t *testing.T) {
	f := setup(t)
	food := f.category(categories.KindExpense, "伙食", nil, nil)

	// 篩選 ID 去重後超過 50 個。
	ids := make([]uuid.UUID, 51)
	for i := range ids {
		ids[i] = uuid.New()
	}
	d := simpleRatio("A")
	d.Numerator = []metrics.Term{{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{CategoryIDs: ids}}}
	_, err := f.svc.Create(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "50"), "message should mention limit: %v", err)

	// 重複的 ID 不計入上限。
	dup := make([]uuid.UUID, 200)
	for i := range dup {
		dup[i] = food
	}
	d = simpleRatio("B")
	d.Numerator = []metrics.Term{{Sign: 1, Source: metrics.SourceExpense, Filter: metrics.Filter{CategoryIDs: dup}}}
	_, err = f.svc.Create(f.ctx, f.uid, d)
	testdb.Require(t, err == nil, "duplicates within limit: %v", err)

	// 項數合計超過 40。
	d = simpleRatio("C")
	d.Numerator = make([]metrics.Term, 21)
	d.Denominator = make([]metrics.Term, 20)
	for i := range d.Numerator {
		d.Numerator[i] = incomeAll()
	}
	for i := range d.Denominator {
		d.Denominator[i] = incomeAll()
	}
	_, err = f.svc.Create(f.ctx, f.uid, d)
	wantApp(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "40"), "message should mention limit: %v", err)

	// 剛好 40 項可以儲存；報表的項目合計也適用同一上限。
	d.Numerator = d.Numerator[:20]
	_, err = f.svc.Create(f.ctx, f.uid, d)
	testdb.Require(t, err == nil, "40 terms: %v", err)
	items := make([]metrics.Item, 41)
	for i := range items {
		items[i] = metrics.Item{Name: fmt.Sprintf("項目%d", i), Terms: []metrics.Term{incomeAll()}}
	}
	_, err = f.svc.Create(f.ctx, f.uid, metrics.Definition{Kind: "report", Name: "R", Items: items})
	wantApp(t, err, "invalid")
}

func TestMetricsTx_RollsBackWithCaller(t *testing.T) {
	f := setup(t)
	existing, err := f.svc.Create(f.ctx, f.uid, simpleRatio("既有"))
	testdb.Require(t, err == nil, "create: %v", err)
	toArchive, err := f.svc.Create(f.ctx, f.uid, simpleRatio("待封存"))
	testdb.Require(t, err == nil, "create: %v", err)

	errRollback := errors.New("rollback for test")
	var createdID uuid.UUID
	err = db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		n, err := metrics.CreateTx(f.ctx, tx, f.uid, simpleRatio("新的"))
		if err != nil {
			return err
		}
		createdID = n.ID
		if _, err := metrics.UpdateTx(f.ctx, tx, f.uid, existing.ID, simpleRatio("改名")); err != nil {
			return err
		}
		if _, err := metrics.ArchiveTx(f.ctx, tx, f.uid, toArchive.ID); err != nil {
			return err
		}
		return errRollback
	})
	testdb.Require(t, errors.Is(err, errRollback), "want rollback error, got %v", err)

	_, err = f.svc.Get(f.ctx, f.uid, createdID)
	wantApp(t, err, "not_found")
	got, err := f.svc.Get(f.ctx, f.uid, existing.ID)
	testdb.Require(t, err == nil && got.Name == "既有", "update should roll back: %v %+v", err, got)
	got, err = f.svc.Get(f.ctx, f.uid, toArchive.ID)
	testdb.Require(t, err == nil && got.Status == "active", "archive should roll back: %v %+v", err, got)
}
