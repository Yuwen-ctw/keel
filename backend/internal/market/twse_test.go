package market

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func twseServer(body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/exchangeReport/STOCK_DAY_ALL" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
}

func TestTWSE_ParsesROCDateAndFiltersSymbols(t *testing.T) {
	srv := twseServer(`[{"Date":"1151118","Code":"006208","ClosingPrice":"212.00"},{"Date":"1151118","Code":"2330","ClosingPrice":"1000.00"}]`)
	defer srv.Close()
	got, _, err := TWSE{BaseURL: srv.URL}.DailyClose(context.Background(), []string{"006208"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("len=%d", len(got))
	}
	p := got[0]
	if p.Market != "TW" || p.Symbol != "006208" || p.Date != "2026-11-18" || p.Close.String() != "212" || p.Source != "twse" {
		t.Fatalf("got %+v", p)
	}
}

func TestTWSE_SkipsBlankAndDashPrices(t *testing.T) {
	srv := twseServer(`[{"Date":"1151118","Code":"006208","ClosingPrice":""},{"Date":"1151118","Code":"2330","ClosingPrice":"--"}]`)
	defer srv.Close()
	got, _, err := TWSE{BaseURL: srv.URL}.DailyClose(context.Background(), []string{"006208", "2330"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestTWSE_MalformedJSONIsError(t *testing.T) {
	srv := twseServer(`{not json`)
	defer srv.Close()
	if _, _, err := (TWSE{BaseURL: srv.URL}).DailyClose(context.Background(), []string{"006208"}); err == nil {
		t.Fatal("expected error")
	}
}

func TestTWSE_SkipsZeroAndNegativePricesKeepsOthers(t *testing.T) {
	srv := twseServer(`[{"Date":"1151118","Code":"006208","ClosingPrice":"0.00"},{"Date":"1151118","Code":"0050","ClosingPrice":"-1.00"},{"Date":"1151118","Code":"2330","ClosingPrice":"1000.00"}]`)
	defer srv.Close()
	got, _, err := TWSE{BaseURL: srv.URL}.DailyClose(context.Background(), []string{"006208", "0050", "2330"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Symbol != "2330" {
		t.Fatalf("got %+v", got)
	}
}

func TestTWSE_Non200IsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	_, _, err := TWSE{BaseURL: srv.URL}.DailyClose(context.Background(), []string{"006208"})
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != 503 {
		t.Fatalf("err=%v", err)
	}
}

func TestTWSE_BadRowSkippedOthersKept(t *testing.T) {
	srv := twseServer(`[{"Date":"abc","Code":"006208","ClosingPrice":"212.00"},{"Date":"1151118","Code":"0050","ClosingPrice":"N/A"},{"Date":"1151118","Code":"2330","ClosingPrice":"1000"}]`)
	defer srv.Close()
	got, _, err := (TWSE{BaseURL: srv.URL}).DailyClose(context.Background(), []string{"006208", "0050", "2330"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Symbol != "2330" {
		t.Fatalf("got %+v", got)
	}
}

// listed 回傳回應中出現的請求代號，含收盤價為空白或 "--" 的；不在回應中的代號不列入。
func TestTWSE_ListedIncludesNoTradeCodes(t *testing.T) {
	srv := twseServer(`[{"Date":"1151118","Code":"006208","ClosingPrice":"212.00"},{"Date":"1151118","Code":"00692","ClosingPrice":"--"},{"Date":"1151118","Code":"2330","ClosingPrice":"1000"}]`)
	defer srv.Close()
	got, listed, err := TWSE{BaseURL: srv.URL}.DailyClose(context.Background(), []string{"006208", "00692", "00679B"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Symbol != "006208" {
		t.Fatalf("got %+v", got)
	}
	if !slices.Equal(listed, []string{"006208", "00692"}) {
		t.Fatalf("listed %v", listed)
	}
}
