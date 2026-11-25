package server_test

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"keel/internal/auth/authtest"
	"keel/internal/blob"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func TestRateLimit_SendPerUser(t *testing.T) {
	h := server.New(testdb.New(t), authtest.Verifier{}) // 未設定 AI：通過限制的請求回 500，但仍計入次數
	send := func(user string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/conversations/00000000-0000-0000-0000-000000000001/messages", strings.NewReader(`{"text":"x"}`))
		req.Header.Set("Authorization", "Bearer test:"+user)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for i := 1; i <= 10; i++ {
		if rec := send("alice"); rec.Code == 429 {
			t.Fatalf("第 %d 次不應被限制", i)
		}
	}
	rec := send("alice")
	if rec.Code != 429 || errCode(t, rec) != "rate_limited" {
		t.Fatalf("第 11 次 = %d %s", rec.Code, rec.Body)
	}
	if n, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || n < 1 {
		t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	if rec := send("bob"); rec.Code == 429 {
		t.Fatal("不同使用者互不影響")
	}
}

func TestRateLimit_UnauthPerIP_OnlyAPI(t *testing.T) {
	site := server.Site(server.New(testdb.New(t), authtest.Verifier{}), "")
	get := func(path, xff string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("X-Forwarded-For", xff)
		rec := httptest.NewRecorder()
		site.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < 30; i++ {
		if rec := get("/api/v1/ping", "1.1.1."+strconv.Itoa(i)+", 8.8.8.8"); rec.Code != 401 {
			t.Fatalf("第 %d 次 = %d", i+1, rec.Code) // 偽造的前段每次不同，仍算同一個 IP
		}
	}
	rec := get("/api/v1/ping", "2.2.2.2, 8.8.8.8")
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || errCode(t, rec) != "rate_limited" {
		t.Fatalf("第 31 次 = %d %s", rec.Code, rec.Body)
	}
	if rec := get("/api/v1/ping", "8.8.4.4"); rec.Code != 401 {
		t.Fatalf("其他 IP = %d", rec.Code)
	}
	for _, p := range []string{"/healthz", "/", "/assets/x.js"} {
		if rec := get(p, "8.8.8.8"); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("%s 不應受 /api 限制", p)
		}
	}
}

func tokenGet(site http.Handler, path, token, xff string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Forwarded-For", xff)
	rec := httptest.NewRecorder()
	site.ServeHTTP(rec, req)
	return rec
}

func TestRateLimit_InvalidTokenCountsAgainstStrictIP(t *testing.T) {
	site := server.Site(server.New(testdb.New(t), authtest.Verifier{}), "")
	for i := 1; i <= 30; i++ {
		if rec := tokenGet(site, "/api/v1/ping", "garbage", "8.8.8.8"); rec.Code != 401 {
			t.Fatalf("第 %d 次 = %d", i, rec.Code)
		}
	}
	rec := tokenGet(site, "/api/v1/ping", "garbage", "8.8.8.8")
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || errCode(t, rec) != "rate_limited" {
		t.Fatalf("第 31 次 = %d %s", rec.Code, rec.Body)
	}
}

func TestRateLimit_ValidUserBehindSameIPNotBlockedByInvalidTokens(t *testing.T) {
	site := server.Site(server.New(testdb.New(t), authtest.Verifier{}), "")
	for i := 0; i < 40; i++ { // 另一個用戶端用無效 token 耗盡嚴格額度
		tokenGet(site, "/api/v1/ping", "garbage", "8.8.8.8")
	}
	if rec := tokenGet(site, "/api/v1/ping", "test:alice", "8.8.8.8"); rec.Code != 200 {
		t.Fatalf("有效使用者 = %d %s", rec.Code, rec.Body)
	}
}

func TestRateLimit_LooseIPCapAt601(t *testing.T) {
	site := server.Site(server.New(testdb.New(t), authtest.Verifier{}), "")
	// 用 /api 底下不存在的路徑（帶 token，不經驗證、不扣每人額度）只觸發寬鬆上限。
	for i := 1; i <= 600; i++ {
		if rec := tokenGet(site, "/api/nope", "test:alice", "8.8.8.8"); rec.Code == 429 {
			t.Fatalf("第 %d 次不應被限制", i)
		}
	}
	if rec := tokenGet(site, "/api/nope", "test:alice", "8.8.8.8"); rec.Code != 429 {
		t.Fatalf("第 601 次 = %d", rec.Code)
	}
	if rec := tokenGet(site, "/api/nope", "test:alice", "8.8.4.4"); rec.Code == 429 {
		t.Fatal("其他 IP 不受影響")
	}
}

func TestRateLimit_UploadPerUser(t *testing.T) {
	h := server.New(testdb.New(t), authtest.Verifier{}, server.WithBlob(blob.Local{Dir: t.TempDir()}))
	up := func(user string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/attachments", strings.NewReader("x")) // 非 multipart：通過限制後回 400
		req.Header.Set("Authorization", "Bearer test:"+user)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for i := 1; i <= 10; i++ {
		if rec := up("alice"); rec.Code != 400 {
			t.Fatalf("第 %d 次 = %d", i, rec.Code)
		}
	}
	rec := up("alice")
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("第 11 次 = %d %s", rec.Code, rec.Body)
	}
	if rec := up("bob"); rec.Code == 429 {
		t.Fatal("不同使用者互不影響")
	}
}

func TestRateLimit_429AppearsInAccessLog(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	site := server.Site(server.New(testdb.New(t), authtest.Verifier{}), "")
	time.Sleep(1100 * time.Millisecond) // 429 日誌每秒最多一筆；避開前面測試剛記過的那一秒
	for i := 0; i < 31; i++ {
		tokenGet(site, "/api/v1/ping", "garbage", "8.8.8.8")
	}
	if !strings.Contains(buf.String(), " 429 ") {
		t.Fatalf("存取日誌沒有 429: %q", buf.String())
	}
}

func TestRouter_ForbiddenCountsAgainstStrictIPLimit(t *testing.T) {
	site := server.Site(server.New(testdb.New(t), authtest.Verifier{}), "")
	for i := 1; i <= 30; i++ { // unauthPerIPPerMinute
		if rec := tokenGet(site, "/api/v1/ping", "test-denied:x", "8.8.8.8"); rec.Code != 403 {
			t.Fatalf("第 %d 次 = %d", i, rec.Code)
		}
	}
	rec := tokenGet(site, "/api/v1/ping", "test-denied:x", "8.8.8.8")
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("第 31 次 = %d %s", rec.Code, rec.Body)
	}
}

func TestRouter_UnavailableDoesNotCountAgainstStrictIPLimit(t *testing.T) {
	site := server.Site(server.New(testdb.New(t), authtest.Verifier{}), "")
	for i := 1; i <= 35; i++ { // 超過 unauthPerIPPerMinute 仍是 503
		if rec := tokenGet(site, "/api/v1/ping", "test-unavailable:x", "8.8.4.4"); rec.Code != 503 {
			t.Fatalf("第 %d 次 = %d", i, rec.Code)
		}
	}
}
