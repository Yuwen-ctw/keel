package server

import (
	"bytes"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"

	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; " +
	"connect-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; " +
	"form-action 'self'; object-src 'none'; manifest-src 'self'; worker-src 'self'"

func setSecurityHeaders(h http.Header) {
	h.Set("Strict-Transport-Security", "max-age=31536000")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Content-Security-Policy", csp)
}

// Site 是最外層的 handler：/healthz 與 /api/* 交給 api（/api 前綴會被移除），
// 其餘路徑在 staticDir 非空時提供前端靜態檔並回退到 index.html。
// 所有回應都帶安全標頭；後端不內含前端檔案。
func Site(api http.Handler, staticDir string) http.Handler {
	var static fs.FS
	if staticDir != "" {
		static = os.DirFS(staticDir)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w.Header())
		p := r.URL.Path
		switch {
		case p == "/healthz":
			api.ServeHTTP(w, r)
		case p == "/api" || strings.HasPrefix(p, "/api/"):
			w.Header().Set("Cache-Control", "no-store")
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/" + strings.TrimPrefix(strings.TrimPrefix(p, "/api"), "/")
			r2.URL.RawPath = ""
			api.ServeHTTP(w, r2)
		default:
			serveStatic(w, r, static)
		}
	})
}

func notFound(w http.ResponseWriter) {
	httpx.WriteError(w, apperr.NotFound("找不到此路徑"))
}

func serveStatic(w http.ResponseWriter, r *http.Request, static fs.FS) {
	if static == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		notFound(w)
		return
	}
	p := path.Clean("/" + r.URL.Path)
	for _, seg := range strings.Split(r.URL.Path, "/") {
		if strings.HasPrefix(seg, ".") { // 含 ".."、點檔與點目錄
			notFound(w)
			return
		}
	}
	name := strings.TrimPrefix(p, "/")
	if name == "" {
		name = "index.html"
	}
	if info, err := fs.Stat(static, name); err == nil && !info.IsDir() {
		sendFile(w, r, static, name)
		return
	}
	// 缺少的資源檔（有副檔名）回 404；其餘視為前端路由，回 index.html。
	if path.Ext(name) != "" && name != "index.html" {
		if info, err := fs.Stat(static, name); err != nil || !info.IsDir() {
			notFound(w)
			return
		}
	}
	if _, err := fs.Stat(static, "index.html"); err != nil {
		notFound(w)
		return
	}
	sendFile(w, r, static, "index.html")
}

func sendFile(w http.ResponseWriter, r *http.Request, static fs.FS, name string) {
	f, err := static.Open(name)
	if err != nil {
		notFound(w)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		notFound(w)
		return
	}
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		b, err := io.ReadAll(f)
		if err != nil {
			notFound(w)
			return
		}
		rs = bytes.NewReader(b)
	}
	base := path.Base(name)
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else { // index.html、sw.js、registerSW.js、manifest.webmanifest、workbox-*.js 與其他檔案
		w.Header().Set("Cache-Control", "no-cache")
	}
	if path.Ext(base) == ".webmanifest" {
		w.Header().Set("Content-Type", "application/manifest+json")
	} else if mime.TypeByExtension(path.Ext(base)) == "" {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	// ServeContent 不會做 index.html 轉址，也不列目錄。
	http.ServeContent(w, r, base, info.ModTime(), rs)
}
