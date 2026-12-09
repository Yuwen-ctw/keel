package server_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"keel/internal/auth/authtest"
	"keel/internal/blob"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// siteFixture 建立靜態目錄（其上一層放一個不該被讀到的 secret）。
func siteFixture(t *testing.T) (root, static string) {
	t.Helper()
	root = t.TempDir()
	static = filepath.Join(root, "dist")
	writeFile(t, root, "secret", "TOP-SECRET")
	writeFile(t, static, "index.html", "<html>INDEX</html>")
	writeFile(t, static, "sw.js", "// sw")
	writeFile(t, static, "manifest.webmanifest", "{}")
	writeFile(t, static, "assets/a.js", "console.log(1)")
	writeFile(t, static, ".env", "KEY=1")
	writeFile(t, static, ".hidden/x.txt", "hidden")
	return root, static
}

func newSite(t *testing.T, static string) http.Handler {
	return server.Site(server.New(testdb.New(t), authtest.Verifier{}), static)
}

func TestSite_API(t *testing.T) {
	_, static := siteFixture(t)
	h := newSite(t, static)

	if rec := do(h, "GET", "/api/v1/ping", "test:alice"); rec.Code != 200 {
		t.Errorf("ping = %d %s", rec.Code, rec.Body)
	}
	for _, p := range []string{"/api/nope", "/api", "/api/", "/api/../go.mod", "/api/v1/nope", "/api/v1//ping", "/api/x/../v1/ping", "/api/v1/./ping"} {
		rec := do(h, "GET", p, "test:alice")
		if rec.Code != 404 || errCode(t, rec) != "not_found" {
			t.Errorf("%s = %d %s", p, rec.Code, rec.Body)
		}
	}
	if rec := do(h, "GET", "/healthz", ""); rec.Code != 200 {
		t.Errorf("healthz = %d", rec.Code)
	}
	rec := do(h, "GET", "/api/v1/ping", "test:alice")
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("api cache-control = %q", got)
	}
}

func TestSite_NoStaticDir(t *testing.T) {
	h := newSite(t, "")
	rec := do(h, "GET", "/", "")
	if rec.Code != 404 || errCode(t, rec) != "not_found" {
		t.Fatalf("/ = %d %s", rec.Code, rec.Body)
	}
}

func TestSite_Static(t *testing.T) {
	_, static := siteFixture(t)
	h := newSite(t, static)

	for _, p := range []string{"/", "/chat/abc", "/index.html", "/assets"} {
		rec := do(h, "GET", p, "")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "INDEX") {
			t.Errorf("%s = %d %q", p, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%s cache-control = %q", p, got)
		}
	}
	rec := do(h, "GET", "/assets/a.js", "")
	if rec.Code != 200 || rec.Body.String() != "console.log(1)" {
		t.Fatalf("a.js = %d %q", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("a.js cache-control = %q", got)
	}
	for _, p := range []string{"/sw.js", "/manifest.webmanifest"} {
		rec := do(h, "GET", p, "")
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s = %d cc=%q", p, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
	if ct := do(h, "GET", "/manifest.webmanifest", "").Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/manifest+json") {
		t.Errorf("manifest content-type = %q", ct)
	}
	// 缺少的資源檔（有副檔名）不應回 index.html。
	if rec := do(h, "GET", "/assets/missing.js", ""); rec.Code != 404 {
		t.Errorf("missing asset = %d", rec.Code)
	}
	if rec := do(h, "POST", "/", ""); rec.Code != 404 {
		t.Errorf("POST / = %d", rec.Code)
	}
}

func TestSite_PathSafety(t *testing.T) {
	_, static := siteFixture(t)
	h := newSite(t, static)
	for _, p := range []string{
		"/../secret", "/%2e%2e/secret", "/..%2fsecret", "/assets/../../secret",
		"/.env", "/.hidden/x.txt", "/assets/.%2e/.%2e/secret", "/%2eenv",
	} {
		rec := do(h, "GET", p, "")
		body := rec.Body.String()
		if rec.Code != 404 {
			t.Errorf("%s = %d %q", p, rec.Code, body)
		}
		if strings.Contains(body, "TOP-SECRET") || strings.Contains(body, "KEY=1") || strings.Contains(body, "hidden") {
			t.Errorf("%s leaked %q", p, body)
		}
	}
}

func TestSite_SecurityHeaders(t *testing.T) {
	_, static := siteFixture(t)
	h := newSite(t, static)
	want := map[string]string{
		"Strict-Transport-Security":  "max-age=31536000",
		"X-Content-Type-Options":     "nosniff",
		"Referrer-Policy":            "no-referrer",
		"Permissions-Policy":         "camera=(), microphone=(), geolocation=()",
		"Cross-Origin-Opener-Policy": "same-origin",
		"Content-Security-Policy":    "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; connect-src 'self' https://identitytoolkit.googleapis.com https://securetoken.googleapis.com; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'; manifest-src 'self'; worker-src 'self'",
	}
	for _, p := range []string{"/", "/assets/a.js", "/api/nope", "/api/v1/ping", "/healthz", "/.env", "/assets/missing.js"} {
		rec := do(h, "GET", p, "")
		for k, v := range want {
			if got := rec.Header().Get(k); got != v {
				t.Errorf("%s %s = %q", p, k, got)
			}
		}
	}
	h2 := newSite(t, "")
	if rec := do(h2, "GET", "/", ""); rec.Header().Get("Content-Security-Policy") == "" {
		t.Error("no CSP without static dir")
	}
}

func TestSite_StreamingFlush(t *testing.T) {
	second := make(chan struct{})
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: one\n\n"))
		w.(http.Flusher).Flush()
		select {
		case <-second:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte("data: two\n\n"))
		w.(http.Flusher).Flush()
	})
	srv := httptest.NewServer(server.Site(api, ""))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	got := make(chan string, 1)
	go func() {
		line, _ := br.ReadString('\n')
		got <- line
	}()
	select {
	case line := <-got:
		if line != "data: one\n" {
			t.Fatalf("first line = %q", line)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first chunk not flushed before handler finished")
	}
	close(second)
}

func TestSite_AttachmentDownloadNoStore(t *testing.T) {
	h := server.Site(server.New(testdb.New(t), authtest.Verifier{}, server.WithBlob(blob.Local{Dir: t.TempDir()})), "")
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	hd := textproto.MIMEHeader{}
	hd.Set("Content-Disposition", `form-data; name="file"; filename="a.png"`)
	hd.Set("Content-Type", "image/png")
	p, _ := mw.CreatePart(hd)
	p.Write([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"))
	mw.Close()
	req := httptest.NewRequest("POST", "/api/v1/attachments", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer test:alice")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 201 {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	var a struct{ ID string }
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || a.ID == "" {
		t.Fatalf("upload body %q", rec.Body)
	}
	rec = do(h, "GET", "/api/v1/attachments/"+a.ID, "test:alice")
	if rec.Code != 200 {
		t.Fatalf("download = %d %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Errorf("attachment cache-control = %q", got)
	}
}

func TestSite_SymlinkCannotEscape(t *testing.T) {
	root, static := siteFixture(t)
	if err := os.Symlink(filepath.Join(root, "secret"), filepath.Join(static, "leak.txt")); err != nil {
		t.Skipf("symlink 不可用: %v", err)
	}
	if err := os.Symlink(root, filepath.Join(static, "outdir")); err != nil {
		t.Skipf("symlink 不可用: %v", err)
	}
	h := newSite(t, static)
	for _, p := range []string{"/leak.txt", "/outdir/secret"} {
		rec := do(h, "GET", p, "")
		if strings.Contains(rec.Body.String(), "TOP-SECRET") {
			t.Errorf("%s leaked via symlink: %d %q", p, rec.Code, rec.Body)
		}
	}
	if rec := do(h, "GET", "/leak.txt", ""); rec.Code != 404 {
		t.Errorf("/leak.txt = %d", rec.Code)
	}
}

func TestSite_StaticEdgeCases(t *testing.T) {
	_, static := siteFixture(t)
	writeFile(t, static, "registerSW.js", "// reg")
	writeFile(t, static, "workbox-abc.js", "// wb")
	h := newSite(t, static)

	rec := do(h, "HEAD", "/", "")
	if rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD / = %d body %q", rec.Code, rec.Body)
	}
	rec = do(h, "POST", "/index.html", "")
	if rec.Code != 404 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("POST /index.html = %d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	for _, p := range []string{"/registerSW.js", "/workbox-abc.js"} {
		rec := do(h, "GET", p, "")
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s = %d cc=%q", p, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
	for _, p := range []string{"/assets/missing.js", "/.env"} {
		rec := do(h, "GET", p, "")
		if rec.Code != 404 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s = %d cc=%q", p, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
	for _, p := range []string{`/..\x`, "//etc/passwd"} {
		rec := do(h, "GET", p, "")
		if strings.Contains(rec.Body.String(), "TOP-SECRET") || strings.Contains(rec.Body.String(), "root:") {
			t.Errorf("%s leaked %q", p, rec.Body)
		}
	}
}

func TestCheckStaticDir(t *testing.T) {
	_, static := siteFixture(t)
	if err := server.CheckStaticDir(static); err != nil {
		t.Errorf("valid dir: %v", err)
	}
	if err := server.CheckStaticDir(filepath.Join(static, "nope")); err == nil {
		t.Error("missing dir should fail")
	}
	empty := t.TempDir()
	if err := server.CheckStaticDir(empty); err == nil {
		t.Error("dir without index.html should fail")
	}
	if err := server.CheckStaticDir(filepath.Join(static, "index.html")); err == nil {
		t.Error("file instead of dir should fail")
	}
}

func TestSite_CSPAddsExtraConnectSrc(t *testing.T) {
	h := server.Site(server.New(testdb.New(t), authtest.Verifier{}), "", "http://localhost:9099")
	got := do(h, "GET", "/healthz", "").Header().Get("Content-Security-Policy")
	want := "connect-src 'self' https://identitytoolkit.googleapis.com https://securetoken.googleapis.com http://localhost:9099; font-src 'self'"
	if !strings.Contains(got, want) {
		t.Errorf("CSP = %q", got)
	}
	if !strings.HasPrefix(got, "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; ") ||
		!strings.HasSuffix(got, "font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'; manifest-src 'self'; worker-src 'self'") {
		t.Errorf("other directives changed: %q", got)
	}
}

func TestSite_CSPAllowsInlineBootScript(t *testing.T) {
	_, static := siteFixture(t)
	// 期望值以 Node 獨立計算：crypto.createHash('sha256').update('console.log("hi")\n').digest('base64')
	writeFile(t, static, "index.html", "<head><script>console.log(\"hi\")\n</script><script type=\"module\" src=\"/assets/a.js\"></script></head>")
	h := server.Site(server.New(testdb.New(t), authtest.Verifier{}), static, "http://localhost:9099")
	for _, p := range []string{"/", "/assets/a.js", "/api/v1/ping"} {
		got := do(h, "GET", p, "").Header().Get("Content-Security-Policy")
		if !strings.HasPrefix(got, "default-src 'self'; script-src 'self' 'sha256-jo7h/rwU2GFOH4v2OEo2Qd4wF/pDrQYA1kPSkbFKQrE='; style-src 'self'; ") {
			t.Errorf("%s CSP = %q", p, got)
		}
		if !strings.Contains(got, "securetoken.googleapis.com http://localhost:9099; font-src") {
			t.Errorf("%s extra connect-src lost: %q", p, got)
		}
	}
}

func TestSite_MissingAssetPlainText(t *testing.T) {
	_, static := siteFixture(t)
	h := newSite(t, static)

	rec := do(h, "GET", "/assets/missing.css", "")
	if rec.Code != 404 {
		t.Fatalf("missing asset = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("missing asset content-type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("missing asset cache-control = %q", cc)
	}
	if strings.HasPrefix(strings.TrimSpace(rec.Body.String()), "{") {
		t.Errorf("missing asset body is JSON: %q", rec.Body)
	}

	rec = do(h, "GET", "/api/v1/nope", "")
	if rec.Code != 404 || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Errorf("api 404 = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	rec = do(h, "GET", "/.env", "")
	if rec.Code != 404 || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Errorf("/.env 404 = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}
