package investments_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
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

func TestCreate_NormalizesSymbol(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	got, err := s.Create(ctx, uid, us(" vt "))
	testdb.Require(t, err == nil && got.Symbol == "VT" && got.Status == "active", "got %v %+v", err, got)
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

func TestUpdate_CannotChangeSymbol(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := do("POST", "/v1/instruments", `{"symbol":"vt","market":"US","currency":"USD","asset_class":"equity"}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "create = %d %s", rec.Code, rec.Body)
	body := rec.Body.String()
	i := strings.Index(body, `"id":"`)
	testdb.Require(t, i >= 0, "no id in %s", body)
	id := body[i+6 : i+6+36]
	for _, b := range []string{`{"symbol":"X"}`, `{"market":"TW"}`, `{"currency":"TWD"}`} {
		rec = do("PATCH", "/v1/instruments/"+id, b)
		testdb.Require(t, rec.Code == http.StatusBadRequest, "%s = %d %s", b, rec.Code, rec.Body)
	}
	rec = do("PATCH", "/v1/instruments/"+id, `{"status":"archived","name":"全世界"}`)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "archived"), "patch = %d %s", rec.Code, rec.Body)
}

func TestInstruments_OtherUserNotFound(t *testing.T) {
	s, uidA := setup(t)
	uidB := testdb.NewUser(t, s.Pool)
	ctx := context.Background()
	a, err := s.Create(ctx, uidA, us("VT"))
	testdb.Require(t, err == nil, "create: %v", err)
	n := "x"
	_, err = s.Update(ctx, uidB, a.ID, &n, nil, nil)
	wantApp(t, err, "not_found", "")
	list, _ := s.List(ctx, uidB)
	testdb.Require(t, len(list) == 0, "B sees %d", len(list))
}

func TestActiveSymbols_ReturnsOnlySymbols(t *testing.T) {
	s, uidA := setup(t)
	uidB := testdb.NewUser(t, s.Pool)
	ctx := context.Background()
	for _, c := range []struct {
		u   uuid.UUID
		sym string
	}{{uidA, "VT"}, {uidB, "VT"}, {uidB, "BWX"}, {uidB, "BND"}} {
		_, err := s.Create(ctx, c.u, us(c.sym))
		testdb.Require(t, err == nil, "create %s: %v", c.sym, err)
	}
	list, _ := s.List(ctx, uidB)
	for _, i := range list {
		if i.Symbol == "BND" {
			st := "archived"
			_, err := s.Update(ctx, uidB, i.ID, nil, nil, &st)
			testdb.Require(t, err == nil, "archive: %v", err)
		}
	}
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
	testdb.Require(t, len(got) == 2 && got[0] == "BWX" && got[1] == "VT", "got %v", got)

	// keel_app 直接 SELECT 仍只看得到自己的列（擁有者政策不會擴大 keel_app 的視野）。
	var n int
	err = db.WithUserTx(ctx, s.Pool, uidB, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM finance.instruments`).Scan(&n)
	})
	testdb.Require(t, err == nil && n == 3, "B direct select saw %d rows (err %v), want only own 3", n, err)
}
