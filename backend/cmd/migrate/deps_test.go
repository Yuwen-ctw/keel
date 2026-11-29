package main

import (
	"os/exec"
	"strings"
	"testing"
)

// migrate 只需要資料庫與嵌入資料；誤引入驗證或 HTTP 模組會把 Firebase、gRPC 等依賴
// 一起編進執行檔，讓映像大幅變大。
var forbiddenDeps = []string{
	"keel/internal/auth",
	"keel/internal/platform/httpx",
	"firebase.google.com/",
	"google.golang.org/grpc",
	"net/http",
}

func TestMigrateDepsStayLean(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("找不到 go 指令")
	}
	out, err := exec.Command(goBin, "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list 失敗：%v", err)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		for _, bad := range forbiddenDeps {
			if dep == bad || (strings.HasSuffix(bad, "/") && strings.HasPrefix(dep, bad)) || strings.HasPrefix(dep, bad+"/") {
				t.Errorf("cmd/migrate 不應依賴 %s", dep)
			}
		}
	}
}
