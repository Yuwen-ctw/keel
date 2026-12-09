package server

import (
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// inlineScript 只比對不帶任何屬性的 <script>：前端建置時內嵌的啟動看門狗就是這種形式（見 frontend/vite.config.ts）。
var inlineScript = regexp.MustCompile(`(?is)<script>(.*?)</script\s*>`)

// inlineScriptHashes 回傳 index.html 內嵌腳本的 CSP 雜湊來源（'sha256-…'）。
// 瀏覽器在計算雜湊前會把換行正規化成 LF，這裡照做，Windows 簽出的 CRLF 檔案也能對上。
func inlineScriptHashes(html []byte) []string {
	var out []string
	for _, m := range inlineScript.FindAllSubmatch(html, -1) {
		body := strings.ReplaceAll(string(m[1]), "\r\n", "\n")
		body = strings.ReplaceAll(body, "\r", "\n")
		sum := sha256.Sum256([]byte(body))
		out = append(out, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	return out
}

// sitePolicy 組出 CSP：靜態目錄 index.html 的內嵌腳本雜湊加進 script-src，額外來源加進 connect-src。
// index.html 只在啟動時讀一次（每次部署都是新容器）；讀不到時沿用基本政策。
// service worker 快取的 index.html 連同當時的標頭一起存下，所以快取內容與它的 CSP 一定是同一版。
func sitePolicy(staticDir string, extraConnectSrc []string) string {
	policy := csp
	if staticDir != "" {
		if b, err := os.ReadFile(filepath.Join(staticDir, "index.html")); err == nil {
			if hashes := inlineScriptHashes(b); len(hashes) > 0 {
				policy = strings.Replace(policy, "script-src 'self';", "script-src 'self' "+strings.Join(hashes, " ")+";", 1)
			}
		}
	}
	if len(extraConnectSrc) > 0 {
		policy = strings.Replace(policy, "securetoken.googleapis.com;", "securetoken.googleapis.com "+strings.Join(extraConnectSrc, " ")+";", 1)
	}
	return policy
}
