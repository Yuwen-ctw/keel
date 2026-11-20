package market

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 2026-11-17、11-18、11-19 各日 14:30 UTC（紐約 09:30，同日），11-18 的收盤價為 null。
const yahooVT = `{"chart":{"result":[{"meta":{"exchangeTimezoneName":"America/New_York"},"timestamp":[1794925800,1795012200,1795098600],"indicators":{"quote":[{"close":[123.4567891,null,125.5]}],"adjclose":[{"adjclose":[1,2,3]}]}}],"error":null}}`

func yahooServer(status int, body string, onReq func(*http.Request)) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if onReq != nil {
			onReq(r)
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
}

func TestYahoo_DailyCloseSkipsNullAndUsesExchangeDate(t *testing.T) {
	var path, p1, p2, iv, ua string
	srv := yahooServer(200, yahooVT, func(r *http.Request) {
		path, p1, p2, iv, ua = r.URL.Path, r.URL.Query().Get("period1"), r.URL.Query().Get("period2"), r.URL.Query().Get("interval"), r.Header.Get("User-Agent")
	})
	defer srv.Close()
	got, err := Yahoo{BaseURL: srv.URL}.DailyClose(context.Background(), "VT", "2026-11-17", "2026-11-19")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/v8/finance/chart/VT" || iv != "1d" || p1 != "1794873600" || p2 != "1795132800" || ua == "" {
		t.Fatalf("path=%s iv=%s p1=%s p2=%s ua=%q", path, iv, p1, p2, ua)
	}
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Market != "US" || got[0].Symbol != "VT" || got[0].Date != "2026-11-17" || got[0].Close.String() != "123.456789" || got[0].Source != "yahoo" {
		t.Fatalf("got[0] %+v", got[0])
	}
	if got[1].Date != "2026-11-19" || got[1].Close.String() != "125.5" {
		t.Fatalf("got[1] %+v", got[1])
	}
}

func TestYahoo_DateFollowsExchangeTimezone(t *testing.T) {
	// 2026-11-20 03:00 UTC 為紐約 11-19 22:00。
	srv := yahooServer(200, `{"chart":{"result":[{"meta":{"exchangeTimezoneName":"America/New_York"},"timestamp":[1795143600],"indicators":{"quote":[{"close":[10]}]}}],"error":null}}`, nil)
	defer srv.Close()
	got, err := Yahoo{BaseURL: srv.URL}.DailyClose(context.Background(), "VT", "2026-11-19", "2026-11-20")
	if err != nil || len(got) != 1 || got[0].Date != "2026-11-19" {
		t.Fatalf("got %+v err=%v", got, err)
	}
}

func TestYahoo_FxDailyStoresUSDTWD(t *testing.T) {
	var path string
	srv := yahooServer(200, `{"chart":{"result":[{"meta":{"exchangeTimezoneName":"Europe/London"},"timestamp":[1794873600,1794960000],"indicators":{"quote":[{"close":[31.5,31.6]}]}}],"error":null}}`, func(r *http.Request) { path = r.URL.EscapedPath() })
	defer srv.Close()
	got, err := Yahoo{BaseURL: srv.URL}.FxDaily(context.Background(), "2026-11-17", "2026-11-18")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/v8/finance/chart/TWD=X" && path != "/v8/finance/chart/TWD%3DX" {
		t.Fatalf("path=%s", path)
	}
	if len(got) != 2 || got[0].Pair != "USDTWD" || got[0].Date != "2026-11-17" || got[0].Rate.String() != "31.5" || got[1].Rate.String() != "31.6" || got[1].Source != "yahoo" {
		t.Fatalf("got %+v", got)
	}
}

func TestYahoo_AbnormalResponses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		parse  bool
		http   int
	}{
		{"chart.error 有值", 200, `{"chart":{"result":null,"error":{"code":"Not Found","description":"x"}}}`, true, 0},
		{"result 為空", 200, `{"chart":{"result":[],"error":null}}`, true, 0},
		{"長度不一致", 200, `{"chart":{"result":[{"meta":{"exchangeTimezoneName":"America/New_York"},"timestamp":[1,2,3],"indicators":{"quote":[{"close":[1,2]}]}}],"error":null}}`, true, 0},
		{"時區為空", 200, `{"chart":{"result":[{"meta":{"exchangeTimezoneName":""},"timestamp":[1794925800],"indicators":{"quote":[{"close":[1]}]}}],"error":null}}`, true, 0},
		{"結構不符", 200, `{oops`, true, 0},
		{"HTTP 429", 429, `Too Many Requests`, false, 429},
	}
	for _, c := range cases {
		srv := yahooServer(c.status, c.body, nil)
		got, err := Yahoo{BaseURL: srv.URL}.DailyClose(context.Background(), "VT", "2026-11-17", "2026-11-19")
		srv.Close()
		if len(got) != 0 {
			t.Errorf("%s: 不應產生價格: %+v", c.name, got)
		}
		var he *HTTPError
		switch {
		case c.parse && !errors.Is(err, ErrParse):
			t.Errorf("%s: err=%v, want ErrParse", c.name, err)
		case c.http != 0 && (!errors.As(err, &he) || he.Status != c.http):
			t.Errorf("%s: err=%v, want HTTP %d", c.name, err, c.http)
		}
	}
}

func TestYahoo_FxDailyEmptyTimezoneIsParseError(t *testing.T) {
	srv := yahooServer(200, `{"chart":{"result":[{"meta":{},"timestamp":[1794925800],"indicators":{"quote":[{"close":[31.5]}]}}],"error":null}}`, nil)
	defer srv.Close()
	got, err := Yahoo{BaseURL: srv.URL}.FxDaily(context.Background(), "2026-11-17", "2026-11-19")
	if !errors.Is(err, ErrParse) || len(got) != 0 {
		t.Fatalf("got %+v err=%v", got, err)
	}
}
