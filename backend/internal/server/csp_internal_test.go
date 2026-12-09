package server

import (
	"reflect"
	"testing"
)

// 期望值以 Node 獨立計算：crypto.createHash('sha256').update('console.log("hi")\n').digest('base64')
const hiHash = "'sha256-jo7h/rwU2GFOH4v2OEo2Qd4wF/pDrQYA1kPSkbFKQrE='"

func TestInlineScriptHashes(t *testing.T) {
	cases := []struct {
		name string
		html string
		want []string
	}{
		{"內嵌腳本", "<head><script>console.log(\"hi\")\n</script></head>", []string{hiHash}},
		{"CRLF 正規化成 LF", "<script>console.log(\"hi\")\r\n</script>", []string{hiHash}},
		{"帶屬性的 script 不計入", `<script type="module" src="/assets/a.js"></script><script src="/x.js"></script>`, nil},
		{"沒有腳本", "<html>INDEX</html>", nil},
	}
	for _, c := range cases {
		if got := inlineScriptHashes([]byte(c.html)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
