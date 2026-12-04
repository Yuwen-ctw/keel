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

func mk(t *testing.T, s *accounts.Service, uid uuid.UUID, name string, ty accounts.Type) accounts.Account {
	t.Helper()
	a, err := s.Create(context.Background(), uid, accounts.Account{Name: name, Type: ty, Currency: "TWD"})
	testdb.Require(t, err == nil, "create %s: %v", name, err)
	return a
}

func names(t *testing.T, s *accounts.Service, uid uuid.UUID) string {
	t.Helper()
	list, err := s.List(context.Background(), uid)
	testdb.Require(t, err == nil, "list: %v", err)
	var out []string
	for _, a := range list {
		out = append(out, a.Name)
	}
	return strings.Join(out, ",")
}

func TestList_TypeThenSortOrder(t *testing.T) {
	s, uid := setup(t)
	mk(t, s, uid, "信用卡A", accounts.TypeCreditCard)
	mk(t, s, uid, "現金B", accounts.TypeCash)
	mk(t, s, uid, "現金C", accounts.TypeCash)
	got := names(t, s, uid)
	testdb.Require(t, got == "現金B,現金C,信用卡A", "got %s", got)
}

func TestReorder_RewritesOrder(t *testing.T) {
	s, uid := setup(t)
	b := mk(t, s, uid, "現金B", accounts.TypeCash)
	c := mk(t, s, uid, "現金C", accounts.TypeCash)
	err := s.Reorder(context.Background(), uid, accounts.TypeCash, []uuid.UUID{c.ID, b.ID})
	testdb.Require(t, err == nil, "reorder: %v", err)
	got := names(t, s, uid)
	testdb.Require(t, got == "現金C,現金B", "got %s", got)
}

func TestReorder_IncludesClosed(t *testing.T) {
	s, uid := setup(t)
	ctx := context.Background()
	b := mk(t, s, uid, "現金B", accounts.TypeCash)
	c := mk(t, s, uid, "現金C", accounts.TypeCash)
	closed := "closed"
	_, err := s.Update(ctx, uid, c.ID, nil, nil, &closed)
	testdb.Require(t, err == nil, "close: %v", err)
	wantApp(t, s.Reorder(ctx, uid, accounts.TypeCash, []uuid.UUID{b.ID}), "conflict", "")
	err = s.Reorder(ctx, uid, accounts.TypeCash, []uuid.UUID{c.ID, b.ID})
	testdb.Require(t, err == nil, "reorder: %v", err)
	got := names(t, s, uid)
	testdb.Require(t, got == "現金C,現金B", "got %s", got)
}

func TestReorder_RejectsWrongSet(t *testing.T) {
	s, uid := setup(t)
	other := testdb.NewUser(t, s.Pool)
	ctx := context.Background()
	b := mk(t, s, uid, "現金B", accounts.TypeCash)
	c := mk(t, s, uid, "現金C", accounts.TypeCash)
	card := mk(t, s, uid, "信用卡A", accounts.TypeCreditCard)
	foreign := mk(t, s, other, "他人現金", accounts.TypeCash)
	cases := []struct {
		name string
		ids  []uuid.UUID
	}{
		{"缺少", []uuid.UUID{c.ID}},
		{"重複", []uuid.UUID{c.ID, c.ID}},
		{"混入信用卡", []uuid.UUID{c.ID, b.ID, card.ID}},
		{"混入他人", []uuid.UUID{c.ID, b.ID, foreign.ID}},
		{"換成他人", []uuid.UUID{c.ID, foreign.ID}},
	}
	for _, tc := range cases {
		wantApp(t, s.Reorder(ctx, uid, accounts.TypeCash, tc.ids), "conflict", "")
		got := names(t, s, uid)
		testdb.Require(t, got == "現金B,現金C,信用卡A", "%s 後順序變了：%s", tc.name, got)
	}
}

func TestReorder_InvalidType(t *testing.T) {
	s, uid := setup(t)
	wantApp(t, s.Reorder(context.Background(), uid, accounts.Type("x"), nil), "invalid", "type")
}

func TestCreate_AppendsToTypeEnd(t *testing.T) {
	s, uid := setup(t)
	b := mk(t, s, uid, "現金B", accounts.TypeCash)
	c := mk(t, s, uid, "現金C", accounts.TypeCash)
	err := s.Reorder(context.Background(), uid, accounts.TypeCash, []uuid.UUID{c.ID, b.ID})
	testdb.Require(t, err == nil, "reorder: %v", err)
	mk(t, s, uid, "現金D", accounts.TypeCash)
	got := names(t, s, uid)
	testdb.Require(t, got == "現金C,現金B,現金D", "got %s", got)
}
