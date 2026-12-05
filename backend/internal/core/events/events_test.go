package events_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"keel/internal/core/events"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

// fakeModule 把草稿內容存在記憶體，用來驗證事件生命週期而不依賴 finance。
type fakeModule struct {
	mu       sync.Mutex
	drafts   map[uuid.UUID]json.RawMessage
	writes   []json.RawMessage
	writeErr error
	// validateErr 非 nil 時，Validate 回傳此錯誤。
	validateErr error
	// onConfirm 非 nil 時，OnConfirm 會呼叫它。
	onConfirm func(ctx context.Context, tx pgx.Tx) error
}

func newFake() *fakeModule { return &fakeModule{drafts: map[uuid.UUID]json.RawMessage{}} }

func (f *fakeModule) Name() string { return "fake" }

func (f *fakeModule) WriteDraft(_ context.Context, _ pgx.Tx, _, eventID uuid.UUID, _ string, payload json.RawMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return f.writeErr
	}
	f.writes = append(f.writes, payload)
	f.drafts[eventID] = payload
	return nil
}

func (f *fakeModule) ReadDraft(_ context.Context, _ pgx.Tx, eventID uuid.UUID) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.drafts[eventID], nil
}

func (f *fakeModule) Validate(context.Context, pgx.Tx, uuid.UUID, events.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.validateErr
}
func (f *fakeModule) OnConfirm(ctx context.Context, tx pgx.Tx, _ uuid.UUID, _ events.Event) error {
	if f.onConfirm != nil {
		return f.onConfirm(ctx, tx)
	}
	return nil
}

func setup(t *testing.T) (*events.Service, *fakeModule, uuid.UUID) {
	t.Helper()
	pool := testdb.New(t)
	f := newFake()
	return &events.Service{Pool: pool, Modules: []events.Module{f}}, f, testdb.NewUser(t, pool)
}

func wantApp(t *testing.T, err error, code, field string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae), "want apperr, got %v", err)
	testdb.Require(t, ae.Code == code && ae.Field == field, "want %s/%s, got %s/%s", code, field, ae.Code, ae.Field)
}

func input(kind, payload string) events.CreateInput {
	return events.CreateInput{
		Kind:       kind,
		OccurredOn: "2026-11-01",
		Note:       "備註",
		Source:     events.Source{Type: "manual"},
		Payload:    map[string]json.RawMessage{"fake": json.RawMessage(payload)},
	}
}

func TestCreateDraft_ThenList(t *testing.T) {
	s, _, uid := setup(t)
	ctx := context.Background()
	ev, err := s.CreateDraft(ctx, uid, input("general", `{"a":1}`))
	testdb.Require(t, err == nil, "create: %v", err)
	testdb.Require(t, ev.Status == "draft" && ev.OccurredOn == "2026-11-01" && ev.Source.Type == "manual", "got %+v", ev)

	list, err := s.List(ctx, uid, events.ListFilter{Status: "draft"})
	testdb.Require(t, err == nil, "list: %v", err)
	testdb.Require(t, len(list) == 1 && list[0].ID == ev.ID && list[0].Status == "draft", "list = %+v", list)

	got, err := s.Get(ctx, uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	testdb.Require(t, string(got.Payload["fake"]) == `{"a":1}`, "payload = %s", got.Payload["fake"])
}

func TestList_FilterByKind(t *testing.T) {
	s, _, uid := setup(t)
	ctx := context.Background()
	_, err := s.CreateDraft(ctx, uid, input("salary", `{}`))
	testdb.Require(t, err == nil, "create salary: %v", err)
	_, err = s.CreateDraft(ctx, uid, input("general", `{}`))
	testdb.Require(t, err == nil, "create general: %v", err)

	list, err := s.List(ctx, uid, events.ListFilter{Kind: "salary"})
	testdb.Require(t, err == nil, "list: %v", err)
	testdb.Require(t, len(list) == 1 && list[0].Kind == "salary", "list = %+v", list)

	all, err := s.List(ctx, uid, events.ListFilter{})
	testdb.Require(t, err == nil && len(all) == 2, "all = %v %+v", err, all)
	testdb.Require(t, all[0].Kind == "general", "newest first, got %+v", all)

	_, err = s.List(ctx, uid, events.ListFilter{Status: "bogus"})
	wantApp(t, err, "invalid", "status")
}

func TestReplaceDraft_ReplacesLines(t *testing.T) {
	s, f, uid := setup(t)
	ctx := context.Background()
	ev, err := s.CreateDraft(ctx, uid, input("general", `{"v":1}`))
	testdb.Require(t, err == nil, "create: %v", err)

	in := input("salary", `{"v":2}`)
	in.OccurredOn = "2026-11-05"
	got, err := s.ReplaceDraft(ctx, uid, ev.ID, in)
	testdb.Require(t, err == nil, "replace: %v", err)
	testdb.Require(t, got.ID == ev.ID && got.Kind == "salary" && got.OccurredOn == "2026-11-05", "got %+v", got)
	writes := f.writesSnapshot()
	testdb.Require(t, len(writes) == 2 && string(writes[1]) == `{"v":2}`, "writes = %s", writes)
	testdb.Require(t, string(got.Payload["fake"]) == `{"v":2}`, "payload = %s", got.Payload["fake"])
}

func TestDiscard_ThenReplaceIsConflict(t *testing.T) {
	s, _, uid := setup(t)
	ctx := context.Background()
	ev, err := s.CreateDraft(ctx, uid, input("general", `{}`))
	testdb.Require(t, err == nil, "create: %v", err)
	testdb.Require(t, s.Discard(ctx, uid, ev.ID) == nil, "discard")

	got, err := s.Get(ctx, uid, ev.ID)
	testdb.Require(t, err == nil && got.Status == "discarded", "get: %v %+v", err, got)
	_, err = s.ReplaceDraft(ctx, uid, ev.ID, input("general", `{}`))
	wantApp(t, err, "conflict", "")
	wantApp(t, s.Discard(ctx, uid, ev.ID), "conflict", "")
}

func TestCheckDraft_LeavesNothingBehind(t *testing.T) {
	s, f, uid := setup(t)
	ctx := context.Background()
	testdb.Require(t, s.CheckDraft(ctx, uid, input("general", `{}`)) == nil, "check")
	list, err := s.List(ctx, uid, events.ListFilter{})
	testdb.Require(t, err == nil && len(list) == 0, "list = %v %+v", err, list)

	boom := apperr.Invalid("fake.x", "壞掉了")
	f.writeErr = boom
	err = s.CheckDraft(ctx, uid, input("general", `{}`))
	testdb.Require(t, errors.Is(err, boom), "want module error, got %v", err)
	list, err = s.List(ctx, uid, events.ListFilter{})
	testdb.Require(t, err == nil && len(list) == 0, "list after failure = %v %+v", err, list)
}

func TestEvents_OtherUserCannotSeeOrConfirm(t *testing.T) {
	s, _, a := setup(t)
	b := testdb.NewUser(t, s.Pool)
	ctx := context.Background()
	ev, err := s.CreateDraft(ctx, a, input("general", `{}`))
	testdb.Require(t, err == nil, "create: %v", err)

	_, err = s.Get(ctx, b, ev.ID)
	wantApp(t, err, "not_found", "")
	_, err = s.ReplaceDraft(ctx, b, ev.ID, input("general", `{}`))
	wantApp(t, err, "not_found", "")
	wantApp(t, s.Discard(ctx, b, ev.ID), "not_found", "")
	_, err = s.Confirm(ctx, b, ev.ID)
	wantApp(t, err, "not_found", "")
	list, err := s.List(ctx, b, events.ListFilter{})
	testdb.Require(t, err == nil && len(list) == 0, "b list = %v %+v", err, list)

	got, err := s.Get(ctx, a, ev.ID)
	testdb.Require(t, err == nil && got.Status == "draft", "a still owns draft: %v %+v", err, got)
}

func TestCreateDraft_UnknownModuleKeyIsInvalid(t *testing.T) {
	s, _, uid := setup(t)
	in := input("general", `{}`)
	in.Payload["nope"] = json.RawMessage(`{}`)
	_, err := s.CreateDraft(context.Background(), uid, in)
	wantApp(t, err, "invalid", "payload")
}

func TestCreateDraft_ValidatesFields(t *testing.T) {
	s, _, uid := setup(t)
	ctx := context.Background()
	in := input("bogus", `{}`)
	_, err := s.CreateDraft(ctx, uid, in)
	wantApp(t, err, "invalid", "kind")
	in = input("general", `{}`)
	in.OccurredOn = "2026/11/01"
	_, err = s.CreateDraft(ctx, uid, in)
	wantApp(t, err, "invalid", "occurred_on")
	in = input("general", `{}`)
	in.Source.Type = "fax"
	_, err = s.CreateDraft(ctx, uid, in)
	wantApp(t, err, "invalid", "source.type")
}

// source.type=recurring 只能由週期性排程在內部產生；公開的 CreateDraft／ReplaceDraft 拒絕。
// 已由排程產生的草稿修改時一律保留原來源（傳入別的 ref 也一樣）。
func TestDrafts_RejectClientRecurringSource(t *testing.T) {
	s, _, uid := setup(t)
	ctx := context.Background()
	rec := input("general", `{}`)
	rec.Source = events.Source{Type: "recurring", Ref: uuid.NewString() + ":2026-11-01"}
	_, err := s.CreateDraft(ctx, uid, rec)
	wantApp(t, err, "invalid", "source.type")

	manual, err := s.CreateDraft(ctx, uid, input("general", `{}`))
	testdb.Require(t, err == nil, "create: %v", err)
	_, err = s.ReplaceDraft(ctx, uid, manual.ID, rec)
	wantApp(t, err, "invalid", "source.type")

	// 排程產生的草稿（以 CreateDraftTx 建立）：修改後來源不變。
	var gen events.Event
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		gen, err = s.CreateDraftTx(ctx, tx, uid, rec)
		return err
	})
	testdb.Require(t, err == nil, "create tx: %v", err)
	keep := input("general", `{"x":1}`)
	keep.Source = rec.Source
	got, err := s.ReplaceDraft(ctx, uid, gen.ID, keep)
	testdb.Require(t, err == nil && got.Source == rec.Source, "replace keep: %v %+v", err, got.Source)
	other := keep
	other.Source.Ref = uuid.NewString() + ":2026-11-01"
	got, err = s.ReplaceDraft(ctx, uid, gen.ID, other)
	testdb.Require(t, err == nil && got.Source == rec.Source, "replace other ref keeps original: %v %+v", err, got.Source)
}

// 公開的 ReplaceDraft（HTTP 也走這裡）修改排程產生的草稿：一律保留原類型與週期性來源。
func TestReplaceDraft_RecurringKeepsKindAndSource(t *testing.T) {
	s, _, uid := setup(t)
	ctx := context.Background()
	rec := input("salary", `{}`)
	rec.Source = events.Source{Type: "recurring", Ref: uuid.NewString() + ":2026-11-01"}
	var gen events.Event
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		gen, err = s.CreateDraftTx(ctx, tx, uid, rec)
		return err
	})
	testdb.Require(t, err == nil, "create tx: %v", err)
	got, err := s.ReplaceDraft(ctx, uid, gen.ID, input("general", `{"x":1}`)) // 來源為 manual、類型 general
	testdb.Require(t, err == nil && got.Kind == "salary" && got.Source == rec.Source, "replace: %v kind %s source %+v", err, got.Kind, got.Source)
	stored, err := s.Get(ctx, uid, gen.ID)
	testdb.Require(t, err == nil && stored.Kind == "salary" && stored.Source == rec.Source, "stored %+v %v", stored, err)
}

// 驗證通過後、寫入前引用的項目剛好被刪除（外鍵違反）：回 conflict 而不是內部錯誤。
func TestWriteDraft_ForeignKeyViolationIsConflict(t *testing.T) {
	s, f, uid := setup(t)
	f.writeErr = &pgconn.PgError{Code: "23503"}
	_, err := s.CreateDraft(context.Background(), uid, input("general", `{}`))
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "conflict" && ae.Message == "引用的項目已被刪除，請重新整理後再試", "got %v", err)
}

// scopingFake 在 fakeModule 之上實作 ManualScoper。
type scopingFake struct {
	*fakeModule
	scopeErr    error
	gotKind     string
	gotPayload  json.RawMessage
	checkCalled bool
}

func (f *scopingFake) CheckManual(_ context.Context, _ pgx.Tx, kind, _ string, payload json.RawMessage) error {
	f.gotKind, f.gotPayload, f.checkCalled = kind, payload, true
	return f.scopeErr
}

func (f *fakeModule) writesSnapshot() []json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]json.RawMessage(nil), f.writes...)
}

func (f *fakeModule) writeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.writes)
}

func TestCreateConfirmed_PassesKindAndPayloadToScoper(t *testing.T) {
	pool := testdb.New(t)
	f := &scopingFake{fakeModule: newFake()}
	s := &events.Service{Pool: pool, Modules: []events.Module{f}}
	uid := testdb.NewUser(t, pool)
	ctx := context.Background()
	_, _, err := s.CreateConfirmed(ctx, uid, uuid.New(), input("general", `{"a":1}`))
	testdb.Require(t, err == nil, "create: %v", err)
	testdb.Require(t, f.checkCalled && f.gotKind == "general" && string(f.gotPayload) == `{"a":1}`, "got %q %s", f.gotKind, f.gotPayload)
	in := input("meal", `{}`)
	in.Payload = nil
	_, _, err = s.CreateConfirmed(ctx, uid, uuid.New(), in)
	testdb.Require(t, err == nil, "create meal: %v", err)
	testdb.Require(t, f.gotKind == "meal" && f.gotPayload == nil, "got %q %s", f.gotKind, f.gotPayload)
}

func TestCreateConfirmed_ExistingIDSkipsValidation(t *testing.T) {
	pool := testdb.New(t)
	f := &scopingFake{fakeModule: newFake()}
	s := &events.Service{Pool: pool, Modules: []events.Module{f}}
	uid := testdb.NewUser(t, pool)
	ctx := context.Background()
	id := uuid.New()
	_, created, err := s.CreateConfirmed(ctx, uid, id, input("general", `{"a":1}`))
	testdb.Require(t, err == nil && created, "first: %v %v", err, created)

	ev, created, err := s.CreateConfirmed(ctx, uid, id, input("salary", `{"a":2}`))
	testdb.Require(t, err == nil && !created && ev.Kind == "general", "salary retry: %v %v %+v", err, created, ev)

	f.scopeErr = apperr.Invalid("payload", "x")
	ev, created, err = s.CreateConfirmed(ctx, uid, id, input("general", `{"a":3}`))
	testdb.Require(t, err == nil && !created && string(ev.Payload["fake"]) == `{"a":1}`, "scope retry: %v %v %+v", err, created, ev)
	testdb.Require(t, f.writeCount() == 1, "writes = %d", f.writeCount())
}

func TestCreateConfirmed_ConcurrentSameID(t *testing.T) {
	s, f, uid := setup(t)
	ctx := context.Background()
	id := uuid.New()
	type res struct {
		created bool
		err     error
	}
	out := make(chan res, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			_, created, err := s.CreateConfirmed(ctx, uid, id, input("general", `{"a":1}`))
			out <- res{created, err}
		}()
	}
	close(start)
	n := 0
	for range 2 {
		r := <-out
		testdb.Require(t, r.err == nil, "err: %v", r.err)
		if r.created {
			n++
		}
	}
	testdb.Require(t, n == 1, "created count = %d", n)
	testdb.Require(t, f.writeCount() == 1, "writes = %d", f.writeCount())
}

func TestCreateConfirmed_CreatesConfirmedManual(t *testing.T) {
	s, _, uid := setup(t)
	ctx := context.Background()
	id := uuid.New()
	in := input("general", `{"a":1}`)
	in.Source = events.Source{Type: "chat", Ref: "x"}
	ev, created, err := s.CreateConfirmed(ctx, uid, id, in)
	testdb.Require(t, err == nil, "create: %v", err)
	testdb.Require(t, created && ev.ID == id && ev.Status == "confirmed" && ev.Source.Type == "manual" && ev.ConfirmedAt != nil, "got %+v created=%v", ev, created)
	testdb.Require(t, string(ev.Payload["fake"]) == `{"a":1}`, "payload = %s", ev.Payload["fake"])
	drafts, err := s.List(ctx, uid, events.ListFilter{Status: "draft"})
	testdb.Require(t, err == nil && len(drafts) == 0, "drafts = %v %+v", err, drafts)
}

func TestCreateConfirmed_SameIDReturnsExisting(t *testing.T) {
	s, f, uid := setup(t)
	ctx := context.Background()
	id := uuid.New()
	_, created, err := s.CreateConfirmed(ctx, uid, id, input("general", `{"a":1}`))
	testdb.Require(t, err == nil && created, "first: %v %v", err, created)
	ev, created, err := s.CreateConfirmed(ctx, uid, id, input("general", `{"a":2}`))
	testdb.Require(t, err == nil && !created, "second: %v %v", err, created)
	testdb.Require(t, string(ev.Payload["fake"]) == `{"a":1}`, "payload = %s", ev.Payload["fake"])
	testdb.Require(t, f.writeCount() == 1, "writes = %d", f.writeCount())
}

func TestCreateConfirmed_DraftOrDiscardedIDIsConflict(t *testing.T) {
	s, _, uid := setup(t)
	ctx := context.Background()
	d, err := s.CreateDraft(ctx, uid, input("general", `{}`))
	testdb.Require(t, err == nil, "draft: %v", err)
	_, _, err = s.CreateConfirmed(ctx, uid, d.ID, input("general", `{}`))
	wantApp(t, err, "conflict", "")
	testdb.Require(t, s.Discard(ctx, uid, d.ID) == nil, "discard")
	_, _, err = s.CreateConfirmed(ctx, uid, d.ID, input("general", `{}`))
	wantApp(t, err, "conflict", "")
}

func TestCreateConfirmed_RejectsOtherKinds(t *testing.T) {
	s, _, uid := setup(t)
	for _, k := range []string{"salary", "amendment"} {
		_, _, err := s.CreateConfirmed(context.Background(), uid, uuid.New(), input(k, `{}`))
		wantApp(t, err, "invalid", "kind")
	}
}

func TestCreateConfirmed_ScopeErrorWritesNothing(t *testing.T) {
	pool := testdb.New(t)
	f := &scopingFake{fakeModule: newFake(), scopeErr: apperr.Invalid("payload", "x")}
	s := &events.Service{Pool: pool, Modules: []events.Module{f}}
	uid := testdb.NewUser(t, pool)
	id := uuid.New()
	_, _, err := s.CreateConfirmed(context.Background(), uid, id, input("general", `{}`))
	wantApp(t, err, "invalid", "payload")
	_, err = s.Get(context.Background(), uid, id)
	wantApp(t, err, "not_found", "")
}

func TestCreateConfirmed_ConfirmFailureRollsBack(t *testing.T) {
	s, f, uid := setup(t)
	ctx := context.Background()
	f.validateErr = apperr.Invalid("payload", "bad")
	id := uuid.New()
	_, _, err := s.CreateConfirmed(ctx, uid, id, input("general", `{}`))
	wantApp(t, err, "invalid", "payload")
	_, err = s.Get(ctx, uid, id)
	wantApp(t, err, "not_found", "")
	all, err := s.List(ctx, uid, events.ListFilter{})
	testdb.Require(t, err == nil && len(all) == 0, "list = %v %+v", err, all)
}

func TestCreateConfirmed_OtherUsersIDIsConflict(t *testing.T) {
	pool := testdb.New(t)
	f := newFake()
	s := &events.Service{Pool: pool, Modules: []events.Module{f}}
	a, b := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	ctx := context.Background()
	id := uuid.New()
	_, _, err := s.CreateConfirmed(ctx, a, id, input("general", `{"a":1}`))
	testdb.Require(t, err == nil, "a: %v", err)
	_, _, err = s.CreateConfirmed(ctx, b, id, input("general", `{"a":2}`))
	wantApp(t, err, "conflict", "")
	ev, err := s.Get(ctx, a, id)
	testdb.Require(t, err == nil && ev.Status == "confirmed" && string(ev.Payload["fake"]) == `{"a":1}`, "a's event = %v %+v", err, ev)
}

func TestConfirm_ConfirmedAtIsClockTime(t *testing.T) {
	s, f, uid := setup(t)
	ctx := context.Background()
	var txStart time.Time
	f.onConfirm = func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT now()`).Scan(&txStart); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `SELECT pg_sleep(0.05)`)
		return err
	}
	ev, err := s.CreateDraft(ctx, uid, input("general", `{}`))
	testdb.Require(t, err == nil, "create: %v", err)
	got, err := s.Confirm(ctx, uid, ev.ID)
	testdb.Require(t, err == nil && got.ConfirmedAt != nil, "confirm: %v", err)
	testdb.Require(t, got.ConfirmedAt.After(txStart), "confirmed_at %v 應晚於交易開始時間 %v", got.ConfirmedAt, txStart)
}
