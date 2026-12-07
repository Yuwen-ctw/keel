package httpx_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

func TestWriteError_InternalHidesDetails(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.WriteError(rec, errors.New("pq: secret"))
	if rec.Code != 500 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "secret") || !strings.Contains(body, `"message":"系統錯誤"`) || !strings.Contains(body, `"code":"internal"`) {
		t.Fatalf("body = %s", body)
	}
}

func TestWriteError_AppErrStatuses(t *testing.T) {
	cases := map[int]error{
		400: apperr.Invalid("f", "壞"),
		404: apperr.NotFound("無"),
		409: apperr.Conflict("衝突"),
		401: apperr.Unauthorized(),
	}
	for want, err := range cases {
		rec := httptest.NewRecorder()
		httpx.WriteError(rec, err)
		if rec.Code != want {
			t.Errorf("want %d got %d", want, rec.Code)
		}
	}
}

func TestDecodeJSON_RejectsUnknownField(t *testing.T) {
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"x":1}`))
	var v struct{ A int }
	err := httpx.DecodeJSON(req, &v)
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid" {
		t.Fatalf("err = %v", err)
	}
}

func TestStatusWriter_FlushesThrough(t *testing.T) {
	rec := httptest.NewRecorder()
	h := httpx.Logging(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("包裝後的 ResponseWriter 沒有實作 http.Flusher")
		}
		_, _ = w.Write([]byte("x"))
		f.Flush()
		if !rec.Flushed {
			t.Error("Flush 沒有傳到底層")
		}
		if u, ok := w.(interface{ Unwrap() http.ResponseWriter }); !ok || u.Unwrap() != http.ResponseWriter(rec) {
			t.Error("Unwrap 應回傳底層 ResponseWriter")
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("ResponseController.Flush: %v", err)
		}
	}))
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
}

func TestWriteList(t *testing.T) {
	var nilSlice []string
	for _, c := range []struct {
		name  string
		items any
		next  string
		want  string
	}{
		{"nil", nil, "", `{"items":[]}`},
		{"nil slice", nilSlice, "", `{"items":[]}`},
		{"items", []string{"a"}, "", `{"items":["a"]}`},
		{"next", []int{1}, "c1", `{"items":[1],"next":"c1"}`},
	} {
		rec := httptest.NewRecorder()
		httpx.WriteList(rec, c.items, c.next)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != c.want {
			t.Errorf("%s: %d %s, want %s", c.name, rec.Code, got, c.want)
		}
	}
}

func TestDecodeJSONTrailing(t *testing.T) {
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"a":1} xyz`))
	var v struct{ A int }
	err := httpx.DecodeJSON(req, &v)
	if ae, ok := errors.AsType[*apperr.Error](err); !ok || ae.Code != "invalid" || ae.Message != "多餘的內容" || ae.Field != "body" {
		t.Fatalf("err = %#v", err)
	}
}

func TestDecodeJSONTypeField(t *testing.T) {
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"name":1}`))
	var v struct {
		Name string `json:"name"`
	}
	err := httpx.DecodeJSON(req, &v)
	if ae, ok := errors.AsType[*apperr.Error](err); !ok || ae.Code != "invalid" || ae.Field != "name" || ae.Message != "型別不符，應為字串" {
		t.Fatalf("err = %#v", err)
	}
}

func TestDecodeJSONBodyTooLarge(t *testing.T) {
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"`+strings.Repeat("x", 1<<20)+`"}`))
	var v struct {
		Name string `json:"name"`
	}
	err := httpx.DecodeJSON(req, &v)
	if ae, ok := errors.AsType[*apperr.Error](err); !ok || ae.Code != "invalid" || ae.Field != "body" || ae.Message != "請求內容超過 1 MiB" {
		t.Fatalf("err = %#v", err)
	}
}
