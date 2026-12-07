package limits_test

import (
	"os"
	"strings"
	"testing"

	"keel/internal/platform/limits"
)

func TestFormat(t *testing.T) {
	for n, want := range map[int]string{0: "0", 20: "20", 200: "200", 1000: "1,000", 1234567: "1,234,567"} {
		if got := limits.Format(n); got != want {
			t.Errorf("Format(%d) = %q, want %q", n, got, want)
		}
	}
}

// docs/api.md 的「資源上限」段落要寫出單一事件明細與批次修改的上限，數字由常數產生。
func TestAPIDocMentionsLimits(t *testing.T) {
	b, err := os.ReadFile("../../../../docs/api.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	i := strings.Index(doc, "資源上限")
	if i < 0 {
		t.Fatal("docs/api.md 沒有「資源上限」段落")
	}
	// 段落是頂層清單項目：截到下一個同層項目或下一個 ## 標題。
	section := doc[i:]
	end := len(section)
	for _, sep := range []string{"\n- ", "\n## "} {
		if j := strings.Index(section, sep); j >= 0 && j < end {
			end = j
		}
	}
	section = section[:end]
	for _, want := range []string{
		limits.Format(limits.EventLines) + " 筆", limits.Format(limits.BatchLines) + " 筆",
		limits.Format(limits.SettingsOps) + " 項", limits.Format(limits.SearchRecords) + " 筆", limits.Format(limits.ReplyLLMCalls) + " 次",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("資源上限段落缺少 %q", want)
		}
	}
}
