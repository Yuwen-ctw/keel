package investments_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/auth/authtest"
	"keel/internal/finance/investments"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func setup(t *testing.T) (*investments.Service, uuid.UUID) {
	t.Helper()
	pool := testdb.New(t)
	return &investments.Service{Pool: pool}, testdb.NewUser(t, pool)
}

func wantApp(t *testing.T, err error, code, field string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae), "want apperr, got %v", err)
	testdb.Require(t, ae.Code == code && ae.Field == field, "want %s/%s, got %s/%s", code, field, ae.Code, ae.Field)
}

func us(sym string) investments.Instrument {
	return investments.Instrument{Symbol: sym, Market: "US", Currency: "USD", AssetClass: "equity"}
}

// ensure 在使用者自己的交易中呼叫 EnsureInstrument。
func ensure(t *testing.T, s *investments.Service, uid uuid.UUID, market, symbol, assetClass, name string) (uuid.UUID, error) {
	t.Helper()
	var id uuid.UUID
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		id, err = investments.EnsureInstrument(context.Background(), tx, uid, market, symbol, assetClass, name, "trades[0].")
		return err
	})
	return id, err
}

func TestCreate_NormalizesSymbol(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	got, err := s.Create(ctx, uid, us(" vt "))
	testdb.Require(t, err == nil && got.Symbol == "VT", "got %v %+v", err, got)
	_, err = s.Create(ctx, uid, investments.Instrument{Symbol: "00 62", Market: "TW", Currency: "TWD", AssetClass: "equity"})
	wantApp(t, err, "invalid", "symbol")
}

func TestCreate_MarketCurrencyMustMatch(t *testing.T) {
	s, uid := setup(t)
	_, err := s.Create(context.Background(), uid, investments.Instrument{Symbol: "0050", Market: "TW", Currency: "USD", AssetClass: "equity"})
	wantApp(t, err, "invalid", "currency")
}

func TestCreate_DuplicateIsConflict(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	_, err := s.Create(ctx, uid, us("VT"))
	testdb.Require(t, err == nil, "create: %v", err)
	_, err = s.Create(ctx, uid, us("vt"))
	wantApp(t, err, "conflict", "")
}

func TestUpdate_OnlyNameAndAssetClass(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	// 新增標的的 API 已移除。
	rec := do("POST", "/v1/instruments", `{"symbol":"vt","market":"US","currency":"USD","asset_class":"equity"}`)
	testdb.Require(t, rec.Code == http.StatusMethodNotAllowed || rec.Code == http.StatusNotFound, "POST = %d %s", rec.Code, rec.Body)

	// 以 /v1/ping 取得 alice 的使用者 ID，再直接建立標的。
	rec = do("GET", "/v1/ping", "")
	b := rec.Body.String()
	k := strings.Index(b, `"user_id":"`)
	testdb.Require(t, rec.Code == http.StatusOK && k >= 0, "ping = %d %s", rec.Code, b)
	uid := uuid.MustParse(b[k+11 : k+11+36])
	s := &investments.Service{Pool: pool}
	i, err := s.Create(context.Background(), uid, us("VT"))
	testdb.Require(t, err == nil, "create: %v", err)
	id := i.ID.String()

	for _, b := range []string{`{"symbol":"X"}`, `{"market":"TW"}`, `{"currency":"TWD"}`, `{"status":"archived"}`} {
		rec = do("PATCH", "/v1/instruments/"+id, b)
		testdb.Require(t, rec.Code == http.StatusBadRequest, "%s = %d %s", b, rec.Code, rec.Body)
	}
	rec = do("PATCH", "/v1/instruments/"+id, `{"asset_class":"bond","name":"全世界"}`)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"asset_class":"bond"`) &&
		strings.Contains(rec.Body.String(), "全世界") && !strings.Contains(rec.Body.String(), "status"),
		"patch = %d %s", rec.Code, rec.Body)
}

func TestInstruments_OtherUserNotFound(t *testing.T) {
	s, uidA := setup(t)
	uidB := testdb.NewUser(t, s.Pool)
	ctx := context.Background()
	a, err := s.Create(ctx, uidA, us("VT"))
	testdb.Require(t, err == nil, "create: %v", err)
	n := "x"
	_, err = s.Update(ctx, uidB, a.ID, &n, nil)
	wantApp(t, err, "not_found", "")
	list, _ := s.List(ctx, uidB)
	testdb.Require(t, len(list) == 0, "B sees %d", len(list))
}

// seedTrade 以 SQL 直接寫入一筆交易（含事件）；voided 為 true 時交易已作廢。
func seedTrade(t *testing.T, s *investments.Service, uid, account, instrument uuid.UUID, qty, status string, voided bool) {
	t.Helper()
	ctx := context.Background()
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var ev uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on, confirmed_at)
			VALUES ($1, 'general', $2, '2026-11-01', CASE WHEN $2 = 'confirmed' THEN now() END) RETURNING id`, uid, status).Scan(&ev); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO finance.investment_trades (user_id, event_id, account_id, instrument_id, quantity, price, voided_at)
			VALUES ($1, $2, $3, $4, $5::numeric, 100, CASE WHEN $6 THEN now() END)`, uid, ev, account, instrument, qty, voided)
		return err
	})
	testdb.Require(t, err == nil, "seed trade: %v", err)
}

func brokerage(t *testing.T, s *investments.Service, uid uuid.UUID, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := db.WithUserTx(context.Background(), s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `INSERT INTO finance.accounts (user_id, name, type, currency, basket_mode)
			VALUES ($1, $2, 'brokerage', 'USD', 'account') RETURNING id`, uid, name).Scan(&id)
	})
	testdb.Require(t, err == nil, "account: %v", err)
	return id
}

func TestActiveSymbols_HeldOrPendingOnly(t *testing.T) {
	s, uidA := setup(t)
	uidB := testdb.NewUser(t, s.Pool)
	ctx := context.Background()
	inst := func(uid uuid.UUID, sym string) uuid.UUID {
		i, err := s.Create(ctx, uid, us(sym))
		testdb.Require(t, err == nil, "create %s: %v", sym, err)
		return i.ID
	}
	ax, ay := brokerage(t, s, uidA, "X"), brokerage(t, s, uidA, "Y")
	bx := brokerage(t, s, uidB, "X")

	seedTrade(t, s, uidA, ax, inst(uidA, "VT"), "10", "confirmed", false)
	seedTrade(t, s, uidB, bx, inst(uidB, "VT"), "3", "confirmed", false)
	seedTrade(t, s, uidB, bx, inst(uidB, "BWX"), "5", "draft", false)
	bnd := inst(uidB, "BND")
	seedTrade(t, s, uidB, bx, bnd, "10", "confirmed", false)
	seedTrade(t, s, uidB, bx, bnd, "-10", "confirmed", false)
	seedTrade(t, s, uidB, bx, inst(uidB, "VGIT"), "10", "confirmed", true)
	inst(uidB, "VOO")
	vti := inst(uidA, "VTI")
	seedTrade(t, s, uidA, ax, vti, "10", "confirmed", false)
	seedTrade(t, s, uidA, ax, vti, "-10", "confirmed", false)
	seedTrade(t, s, uidA, ay, vti, "5", "confirmed", false)

	rows, err := s.Pool.Query(ctx, `SELECT * FROM finance.active_symbols('US')`)
	testdb.Require(t, err == nil, "query: %v", err)
	testdb.Require(t, len(rows.FieldDescriptions()) == 1, "columns = %d", len(rows.FieldDescriptions()))
	var got []string
	for rows.Next() {
		var sym string
		testdb.Require(t, rows.Scan(&sym) == nil, "scan")
		got = append(got, sym)
	}
	rows.Close()
	testdb.Require(t, slices.Equal(got, []string{"BWX", "VT", "VTI"}), "got %v", got)

	// keel_app 直接 SELECT 仍只看得到自己的列（擁有者政策不會擴大 keel_app 的視野）。
	for _, c := range []struct {
		table string
		want  int
	}{{"finance.instruments", 5}, {"finance.investment_trades", 5}, {"core.events", 5}} {
		var n int
		err = db.WithUserTx(ctx, s.Pool, uidB, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM `+c.table).Scan(&n)
		})
		testdb.Require(t, err == nil && n == c.want, "B direct select %s saw %d rows (err %v), want only own %d", c.table, n, err, c.want)
	}
}

func TestEnsure_InstrumentLimit(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO finance.instruments (user_id, symbol, market, currency, asset_class, name)
			SELECT $1, 'S' || g, 'US', 'USD', 'equity', '' FROM generate_series(1, $2::int) g`, uid, investments.MaxInstruments)
		return err
	})
	testdb.Require(t, err == nil, "seed: %v", err)

	_, err = ensure(t, s, uid, "US", "VT", "equity", "")
	wantApp(t, err, "invalid", "trades[0].symbol")
	testdb.Require(t, strings.Contains(err.Error(), "200"), "message should mention limit: %v", err)

	// 已存在的代號照常沿用。
	_, err = ensure(t, s, uid, "US", "S1", "equity", "")
	testdb.Require(t, err == nil, "existing: %v", err)
}

// 已有入帳交易的標的，不因 AI 給了不同屬性而改動。
func TestEnsure_ExistingIgnoresAttributes(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	i, err := s.Create(ctx, uid, investments.Instrument{Symbol: "VT", Market: "US", Currency: "USD", AssetClass: "equity", Name: "全世界"})
	testdb.Require(t, err == nil, "create: %v", err)
	seedTrade(t, s, uid, brokerage(t, s, uid, "X"), i.ID, "10", "confirmed", false)
	id, err := ensure(t, s, uid, "US", "VT", "bond", "x")
	testdb.Require(t, err == nil && id == i.ID, "ensure: %v %v", err, id)
	got, err := s.Get(ctx, uid, i.ID)
	testdb.Require(t, err == nil && got.AssetClass == "equity" && got.Name == "全世界", "got %v %+v", err, got)
}

func TestEnsure_NewRequiresAssetClass(t *testing.T) {
	s, uid := setup(t)
	_, err := ensure(t, s, uid, "US", "VT", "", "")
	wantApp(t, err, "invalid", "trades[0].asset_class")
	_, err = ensure(t, s, uid, "US", "VT", "equity", strings.Repeat("名", 51))
	wantApp(t, err, "invalid", "trades[0].name")
	_, err = ensure(t, s, uid, "US", "V T", "equity", "")
	wantApp(t, err, "invalid", "trades[0].symbol")
}

func TestEnsure_NormalizesSymbol(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	id, err := ensure(t, s, uid, "TW", " 006208 ", "equity", "富邦台50")
	testdb.Require(t, err == nil, "ensure: %v", err)
	got, err := s.Get(ctx, uid, id)
	testdb.Require(t, err == nil && got.Symbol == "006208" && got.Market == "TW" && got.Currency == "TWD" && got.Name == "富邦台50",
		"got %v %+v", err, got)
	id2, err := ensure(t, s, uid, "US", "vt", "equity", "")
	testdb.Require(t, err == nil, "ensure vt: %v", err)
	id3, err := ensure(t, s, uid, "US", "VT", "", "")
	testdb.Require(t, err == nil && id3 == id2, "same instrument: %v %v %v", err, id2, id3)
}

// 標的清單只列出有未作廢、且事件未捨棄之交易的標的；捨棄草稿留下的標的不列出。
func TestList_OnlyInstrumentsWithLiveTrades(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	acct := brokerage(t, s, uid, "X")
	inst := func(sym string) uuid.UUID {
		i, err := s.Create(ctx, uid, us(sym))
		testdb.Require(t, err == nil, "create %s: %v", sym, err)
		return i.ID
	}
	seedTrade(t, s, uid, acct, inst("VT"), "10", "confirmed", false)
	seedTrade(t, s, uid, acct, inst("BWX"), "5", "draft", false)
	seedTrade(t, s, uid, acct, inst("VTT"), "5", "discarded", false)
	seedTrade(t, s, uid, acct, inst("VGIT"), "5", "confirmed", true)
	inst("VOO")
	list, err := s.List(ctx, uid)
	testdb.Require(t, err == nil, "list: %v", err)
	var got []string
	for _, i := range list {
		got = append(got, i.Symbol)
	}
	testdb.Require(t, slices.Equal(got, []string{"BWX", "VT"}), "got %v", got)
}
