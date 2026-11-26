package market

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetJSON_ResponseSizeLimit(t *testing.T) {
	old := maxResponseBytes
	maxResponseBytes = 64
	defer func() { maxResponseBytes = old }()

	body := `["` + strings.Repeat("a", 100) + `"]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
	defer srv.Close()
	var v []string
	err := getJSON(context.Background(), nil, srv.URL, &v)
	if !errors.Is(err, ErrTooLarge) || errCode(err) != "too_large" {
		t.Fatalf("err=%v code=%s, want ErrTooLarge", err, errCode(err))
	}

	// 剛好在上限內仍可解碼。
	small := `["` + strings.Repeat("a", 60) + `"]`
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(small)) }))
	defer srv2.Close()
	if err := getJSON(context.Background(), nil, srv2.URL, &v); err != nil || len(v) != 1 {
		t.Fatalf("within limit: err=%v v=%v", err, v)
	}
}
