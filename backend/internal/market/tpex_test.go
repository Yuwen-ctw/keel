package market

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func tpexServer(body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/openapi/v1/tpex_mainboard_daily_close_quotes" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
}

func TestTPEx_ParsesROCDateAndNoTradeRows(t *testing.T) {
	srv := tpexServer(`[{"Date":"1151119","SecuritiesCompanyCode":"6488","Close":"345.50"},{"Date":"1151119","SecuritiesCompanyCode":"00679B","Close":"---"},{"Date":"1151119","SecuritiesCompanyCode":"00687B","Close":"0.00"},{"Date":"1151119","SecuritiesCompanyCode":"9999","Close":"10"}]`)
	defer srv.Close()
	got, listed, err := TPEx{BaseURL: srv.URL}.DailyClose(context.Background(), []string{"6488", "00679B", "00687B", "1111"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	p := got[0]
	if p.Market != "TW" || p.Symbol != "6488" || p.Date != "2026-11-19" || p.Close.String() != "345.5" || p.Source != "tpex" {
		t.Fatalf("got %+v", p)
	}
	if !slices.Equal(listed, []string{"6488", "00679B", "00687B"}) {
		t.Fatalf("listed %v", listed)
	}
}

func TestTPEx_Non200IsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	_, _, err := TPEx{BaseURL: srv.URL}.DailyClose(context.Background(), []string{"6488"})
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != 503 {
		t.Fatalf("err=%v", err)
	}
}

func TestTPEx_UnparsableCloseSkipsRowOnly(t *testing.T) {
	srv := tpexServer(`[{"Date":"1151119","SecuritiesCompanyCode":"6488","Close":"345.50"},{"Date":"1151119","SecuritiesCompanyCode":"00679B","Close":"--"},{"Date":"1151119","SecuritiesCompanyCode":"3105","Close":"N/A"}]`)
	defer srv.Close()
	got, listed, err := TPEx{BaseURL: srv.URL}.DailyClose(context.Background(), []string{"6488", "00679B", "3105"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Symbol != "6488" {
		t.Fatalf("got %+v", got)
	}
	if !slices.Equal(listed, []string{"6488", "00679B", "3105"}) {
		t.Fatalf("listed %v", listed)
	}
}

func TestTPEx_BadDateRowSkippedOthersKept(t *testing.T) {
	srv := tpexServer(`[{"Date":"x","SecuritiesCompanyCode":"6488","Close":"345.50"},{"Date":"1151119","SecuritiesCompanyCode":"3105","Close":"100"}]`)
	defer srv.Close()
	got, _, err := TPEx{BaseURL: srv.URL}.DailyClose(context.Background(), []string{"6488", "3105"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Symbol != "3105" {
		t.Fatalf("got %+v", got)
	}
}
