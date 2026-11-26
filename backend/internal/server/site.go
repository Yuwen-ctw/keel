package server

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"keel/internal/platform/apperr"
	"keel/internal/platform/httpx"
)

const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; " +
	"connect-src 'self' https://identitytoolkit.googleapis.com https://securetoken.googleapis.com; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; " +
	"form-action 'self'; object-src 'none'; manifest-src 'self'; worker-src 'self'"

func setSecurityHeaders(h http.Header, policy string) {
	h.Set("Strict-Transport-Security", "max-age=31536000")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Content-Security-Policy", policy)
}

// Site 是最外層的 handler：/healthz 與 /api/* 交給 api（/api 前綴會被移除），
// 其餘路徑在 staticDir 非空時提供前端靜態檔並回退到 index.html。
// 所有回應都帶安全標頭；後端不內含前端檔案。
// extraConnectSrc 為額外允許的 connect-src 來源（例如 Firebase 模擬器）。
func Site(api http.Handler, staticDir string, extraConnectSrc ...string) http.Handler {
	policy := csp
	if len(extraConnectSrc) > 0 {
		policy = strings.Replace(csp, "securetoken.googleapis.com;", "securetoken.googleapis.com "+strings.Join(extraConnectSrc, " ")+";", 1)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w.Header(), policy)
		p := r.URL.Path
		switch {
		case p == "/healthz":
			api.ServeHTTP(w, r)
		case p == "/api" || strings.HasPrefix(p, "/api/"):
			w.Header().Set("Cache-Control", "no-store")
			stripped := "/" + strings.TrimPrefix(strings.TrimPrefix(p, "/api"), "/")
			// 非正規路徑（//、/./、/../）交給 ServeMux 會被 307 導向不含 /api 的路徑而落到 SPA，直接回 API 的 404。
			if c := path.Clean(stripped); c != stripped && c+"/" != stripped {
				notFound(w)
				return
			}
			r2 := r.Clone(r.Context())
			r2.URL.Path = stripped
			r2.URL.RawPath = ""
			api.ServeHTTP(w, r2)
		default:
			serveStatic(w, r, staticDir)
		}
	})
}

// assetNotFound 是前端資源檔不存在時的 404：回純文字，避免瀏覽器把 JSON 當成 CSS／JS 載入而顯示誤導的 MIME 錯誤。
func assetNotFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, "找不到此檔案\n")
}

func notFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteError(w, apperr.NotFound("找不到此路徑"))
}

func serveStatic(w http.ResponseWriter, r *http.Request, staticDir string) {
	if staticDir == "" || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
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
	// 每個請求開啟一次 Root（不長期持有目錄控制代碼）；符號連結無法指到靜態目錄之外。
	root, err := os.OpenRoot(staticDir)
	if err != nil {
		log.Printf("KEEL_STATIC_DIR 無法開啟: %v", err)
		notFound(w)
		return
	}
	defer root.Close()
	static := root.FS()
	name := strings.TrimPrefix(p, "/")
	if name == "" {
		name = "index.html"
	}
	info, err := fs.Stat(static, name)
	if err == nil && !info.IsDir() {
		sendFile(w, r, static, name)
		return
	}
	// 缺少的資源檔（有副檔名）回 404；其餘（含目錄）視為前端路由，回 index.html。
	if err != nil && path.Ext(name) != "" {
		if strings.HasPrefix(name, "assets/") {
			assetNotFound(w)
			return
		}
		notFound(w)
		return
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

// CheckStaticDir 確認靜態目錄存在且含 index.html；給啟動時快速失敗用。
func CheckStaticDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("KEEL_STATIC_DIR %q 無法使用: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("KEEL_STATIC_DIR %q 不是目錄", dir)
	}
	if fi, err := os.Stat(filepath.Join(dir, "index.html")); err != nil || fi.IsDir() {
		return fmt.Errorf("KEEL_STATIC_DIR %q 找不到 index.html", dir)
	}
	return nil
}
