package accounts_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/auth/authtest"
	"keel/internal/finance/accounts"
	"keel/internal/platform/apperr"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func setup(t *testing.T) (*accounts.Service, uuid.UUID) {
	t.Helper()
	pool := testdb.New(t)
	return &accounts.Service{Pool: pool}, testdb.NewUser(t, pool)
}

func wantApp(t *testing.T, err error, code, field string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae), "want apperr, got %v", err)
	testdb.Require(t, ae.Code == code && ae.Field == field, "want %s/%s, got %s/%s", code, field, ae.Code, ae.Field)
}

func TestCreate_ValidatesTypeAndCurrency(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	_, err := s.Create(ctx, uid, accounts.Account{Name: "甲", Type: "bank", Currency: "TWD"})
	wantApp(t, err, "invalid", "type")
	_, err = s.Create(ctx, uid, accounts.Account{Name: "甲", Type: accounts.TypeCash, Currency: "JPY"})
	wantApp(t, err, "invalid", "currency")
	a, err := s.Create(ctx, uid, accounts.Account{Name: "甲", Institution: "某機構", Type: accounts.TypeCash, Currency: "USD"})
	testdb.Require(t, err == nil, "create: %v", err)
	testdb.Require(t, a.Status == "active" && a.Currency == "USD", "got %+v", a)
	_, err = s.Create(ctx, uid, accounts.Account{Name: "甲", Type: accounts.TypeCash, Currency: "TWD"})
	wantApp(t, err, "conflict", "")
}

func TestUpdate_CannotChangeTypeOrCurrency(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := do("POST", "/v1/accounts", `{"name":"甲","type":"cash","currency":"TWD"}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "create = %d %s", rec.Code, rec.Body)
	var id string
	body := rec.Body.String()
	i := strings.Index(body, `"id":"`)
	testdb.Require(t, i >= 0, "no id in %s", body)
	id = body[i+6 : i+6+36]

	for _, b := range []string{`{"type":"loan"}`, `{"currency":"USD"}`} {
		rec = do("PATCH", "/v1/accounts/"+id, b)
		testdb.Require(t, rec.Code == http.StatusBadRequest, "%s = %d %s", b, rec.Code, rec.Body)
	}
	rec = do("PATCH", "/v1/accounts/"+id, `{"name":"乙"}`)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "乙"), "rename = %d %s", rec.Code, rec.Body)
}

func TestClose_KeepsAccountListed(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	a, err := s.Create(ctx, uid, accounts.Account{Name: "甲", Type: accounts.TypeLoan, Currency: "TWD"})
	testdb.Require(t, err == nil, "create: %v", err)
	closed := "closed"
	got, err := s.Update(ctx, uid, a.ID, nil, nil, &closed)
	testdb.Require(t, err == nil && got.Status == "closed", "close: %v %+v", err, got)
	list, err := s.List(ctx, uid)
	testdb.Require(t, err == nil && len(list) == 1 && list[0].ID == a.ID && list[0].Status == "closed", "list: %v %+v", err, list)
	bad := "deleted"
	_, err = s.Update(ctx, uid, a.ID, nil, nil, &bad)
	wantApp(t, err, "invalid", "status")
}

func TestUpdate_OtherUserNotFound(t *testing.T) {
	s, uidA := setup(t)
	uidB := testdb.NewUser(t, s.Pool)
	a, err := s.Create(context.Background(), uidA, accounts.Account{Name: "甲", Type: accounts.TypeCash, Currency: "TWD"})
	testdb.Require(t, err == nil, "create: %v", err)
	n := "x"
	_, err = s.Update(context.Background(), uidB, a.ID, &n, nil, nil)
	wantApp(t, err, "not_found", "")
	list, _ := s.List(context.Background(), uidB)
	testdb.Require(t, len(list) == 0, "B sees %d", len(list))
}

func TestIsLiability(t *testing.T) {
	want := map[accounts.Type]bool{
		accounts.TypeCash: false, accounts.TypeBrokerage: false, accounts.TypeValuedAsset: false,
		accounts.TypeLoan: true, accounts.TypeCreditCard: true,
	}
	for ty, w := range want {
		testdb.Require(t, ty.IsLiability() == w, "%s IsLiability want %v", ty, w)
	}
}

func TestCreate_BrokerageRequiresBasketMode(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	_, err := s.Create(ctx, uid, accounts.Account{Name: "券商", Type: accounts.TypeBrokerage, Currency: "TWD"})
	wantApp(t, err, "invalid", "basket_mode")
	bad := "other"
	_, err = s.Create(ctx, uid, accounts.Account{Name: "券商", Type: accounts.TypeBrokerage, Currency: "TWD", BasketMode: &bad})
	wantApp(t, err, "invalid", "basket_mode")
	m := accounts.BasketHoldings
	_, err = s.Create(ctx, uid, accounts.Account{Name: "現金", Type: accounts.TypeCash, Currency: "TWD", BasketMode: &m})
	wantApp(t, err, "invalid", "basket_mode")
	a, err := s.Create(ctx, uid, accounts.Account{Name: "券商", Type: accounts.TypeBrokerage, Currency: "TWD", BasketMode: &m})
	testdb.Require(t, err == nil && a.BasketMode != nil && *a.BasketMode == "holdings", "create: %v %+v", err, a)
}

func TestUpdate_CannotChangeBasketMode(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	req := httptest.NewRequest("POST", "/v1/accounts", strings.NewReader(`{"name":"券商","type":"brokerage","currency":"TWD","basket_mode":"account"}`))
	req.Header.Set("Authorization", "Bearer test:alice")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	testdb.Require(t, rec.Code == http.StatusCreated, "create = %d %s", rec.Code, rec.Body)
	body := rec.Body.String()
	i := strings.Index(body, `"id":"`)
	id := body[i+6 : i+6+36]
	req = httptest.NewRequest("PATCH", "/v1/accounts/"+id, strings.NewReader(`{"basket_mode":"holdings"}`))
	req.Header.Set("Authorization", "Bearer test:alice")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	testdb.Require(t, rec.Code == http.StatusBadRequest, "patch = %d %s", rec.Code, rec.Body)
}
