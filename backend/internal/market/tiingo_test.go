package market

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTiingo_SendsTokenHeaderAndParsesClose(t *testing.T) {
	var auth, path, start, end string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, path = r.Header.Get("Authorization"), r.URL.Path
		start, end = r.URL.Query().Get("startDate"), r.URL.Query().Get("endDate")
		w.Write([]byte(`[{"date":"2026-11-17T00:00:00.000Z","close":123.456789,"adjClose":120.1}]`))
	}))
	defer srv.Close()
	got, err := Tiingo{BaseURL: srv.URL, Token: "abc"}.DailyClose(context.Background(), "VT", "2026-11-17", "2026-11-18")
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Token abc" || path != "/tiingo/daily/VT/prices" || start != "2026-11-17" || end != "2026-11-18" {
		t.Fatalf("auth=%q path=%q %q %q", auth, path, start, end)
	}
	if len(got) != 1 || got[0].Market != "US" || got[0].Symbol != "VT" || got[0].Date != "2026-11-17" ||
		got[0].Close.String() != "123.456789" || got[0].Source != "tiingo" {
		t.Fatalf("got %+v", got)
	}
}

func TestTiingo_Non200IsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		w.Write([]byte(`{"detail":"Please supply a token"}`))
	}))
	defer srv.Close()
	_, err := Tiingo{BaseURL: srv.URL, Token: "x"}.DailyClose(context.Background(), "VT", "2026-11-17", "2026-11-18")
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != 401 {
		t.Fatalf("err=%v", err)
	}
}

func TestTiingo_EmptyTokenIsErrNoToken(t *testing.T) {
	c := Tiingo{BaseURL: "http://127.0.0.1:1"}
	if _, err := c.DailyClose(context.Background(), "VT", "a", "b"); !errors.Is(err, ErrNoToken) {
		t.Fatalf("err=%v", err)
	}
	if _, err := c.FxDaily(context.Background(), "a", "b"); !errors.Is(err, ErrNoToken) {
		t.Fatalf("err=%v", err)
	}
}

func TestTiingo_FxDaily(t *testing.T) {
	var path, freq string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, freq = r.URL.Path, r.URL.Query().Get("resampleFreq")
		w.Write([]byte(`[{"date":"2026-11-17T00:00:00.000Z","ticker":"usdtwd","close":31.52345678},{"date":"2026-11-18T00:00:00.000Z","ticker":"usdtwd","close":31.6}]`))
	}))
	defer srv.Close()
	got, err := Tiingo{BaseURL: srv.URL, Token: "abc"}.FxDaily(context.Background(), "2026-11-17", "2026-11-18")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/tiingo/fx/usdtwd/prices" || freq != "1day" {
		t.Fatalf("path=%q freq=%q", path, freq)
	}
	if len(got) != 2 || got[0].Pair != "USDTWD" || got[0].Date != "2026-11-17" || got[0].Rate.String() != "31.52345678" ||
		got[1].Rate.String() != "31.6" || got[1].Source != "tiingo" {
		t.Fatalf("got %+v", got)
	}
}

func tiingoServer(body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
}

func TestTiingo_SkipsNullAndMissingClose(t *testing.T) {
	srv := tiingoServer(`[{"date":"2026-11-16T00:00:00.000Z","close":null},{"date":"2026-11-17T00:00:00.000Z"},{"date":"2026-11-18T00:00:00.000Z","close":0},{"date":"2026-11-19T00:00:00.000Z","close":10.5}]`)
	defer srv.Close()
	got, err := Tiingo{BaseURL: srv.URL, Token: "x"}.DailyClose(context.Background(), "VT", "a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Date != "2026-11-19" {
		t.Fatalf("got %+v", got)
	}
}

func TestTiingo_FxSkipsZeroClose(t *testing.T) {
	srv := tiingoServer(`[{"date":"2026-11-17T00:00:00.000Z","close":0},{"date":"2026-11-18T00:00:00.000Z","close":31.6}]`)
	defer srv.Close()
	got, err := Tiingo{BaseURL: srv.URL, Token: "x"}.FxDaily(context.Background(), "a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Date != "2026-11-18" {
		t.Fatalf("got %+v", got)
	}
}

func TestTiingo_MalformedJSONIsError(t *testing.T) {
	srv := tiingoServer(`{oops`)
	defer srv.Close()
	if _, err := (Tiingo{BaseURL: srv.URL, Token: "x"}).DailyClose(context.Background(), "VT", "a", "b"); err == nil {
		t.Fatal("expected error")
	}
}
