package httpx_test

import (
	"errors"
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
