package agent_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"google.golang.org/genai"

	"keel/internal/agent"
	"keel/internal/agent/agenttest"
	"keel/internal/platform/testdb"
)

func TestModelSpecsFromEnv(t *testing.T) {
	cases := []struct {
		name    string
		env     string
		want    []agent.ModelSpec
		wantErr string // 錯誤訊息須包含的字串；空字串表示不應出錯
	}{
		{"未設定用預設", "", []agent.ModelSpec{{Name: "gemini-3.5-flash-lite", Thinking: genai.ThinkingLevelMedium}}, ""},
		{"去空白、略過空項目、去重複", " a , ,b,a ", []agent.ModelSpec{{Name: "a"}, {Name: "b"}}, ""},
		{"解析後為空用預設", " , ", []agent.ModelSpec{{Name: "gemini-3.5-flash-lite", Thinking: genai.ThinkingLevelMedium}}, ""},
		{"等級不分大小寫、去空白", "a: Medium ,b", []agent.ModelSpec{{Name: "a", Thinking: genai.ThinkingLevelMedium}, {Name: "b"}}, ""},
		{"五種等級", "a:minimal,b:low,c:high,d:xhigh", []agent.ModelSpec{
			{Name: "a", Thinking: genai.ThinkingLevelMinimal}, {Name: "b", Thinking: genai.ThinkingLevelLow},
			{Name: "c", Thinking: genai.ThinkingLevelHigh}, {Name: "d", Thinking: genai.ThinkingLevelXhigh}}, ""},
		{"重複名稱保留第一個等級", "a:low,a:high", []agent.ModelSpec{{Name: "a", Thinking: genai.ThinkingLevelLow}}, ""},
		{"等級拼錯", "gemini-3.5-flash-lite:mdium", nil, "gemini-3.5-flash-lite:mdium"},
		{"冒號後空白", "a:", nil, "a:"},
		{"名稱空白", ":low", nil, ":low"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := agent.ModelSpecsFromEnv(func(key string) string {
				if key == "KEEL_GEMINI_MODELS" {
					return c.env
				}
				return ""
			})
			if c.wantErr != "" {
				testdb.Require(t, err != nil && strings.Contains(err.Error(), c.wantErr), "err %v, want containing %q", err, c.wantErr)
				return
			}
			testdb.Require(t, err == nil && slices.Equal(got, c.want), "got %v %v, want %v", got, err, c.want)
		})
	}
}

func TestSpecNames(t *testing.T) {
	got := agent.SpecNames([]agent.ModelSpec{{Name: "a", Thinking: genai.ThinkingLevelLow}, {Name: "b"}})
	testdb.Require(t, slices.Equal(got, []string{"a", "b"}), "got %q", got)
}

func TestModels_Resolve(t *testing.T) {
	a := &agenttest.Scripted{ModelName: "a"}
	b := &agenttest.Scripted{ModelName: "b"}
	m := agent.NewModels(a, b)
	testdb.Require(t, slices.Equal(m.Names(), []string{"a", "b"}), "names %q", m.Names())
	testdb.Require(t, m.Default() == "a", "default %q", m.Default())
	testdb.Require(t, m.Resolve("b") == "b", "resolve b %q", m.Resolve("b"))
	testdb.Require(t, m.Resolve("zzz") == "a", "resolve zzz %q", m.Resolve("zzz"))
	testdb.Require(t, m.Resolve("") == "a", "resolve empty %q", m.Resolve(""))
	got, ok := m.Get("b")
	testdb.Require(t, ok && got == b, "get b %v %v", got, ok)
	_, ok = m.Get("zzz")
	testdb.Require(t, !ok, "get zzz 應不存在")
}

func TestNewModelsFromEnv_RequiresProject(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	_, err := agent.NewModelsFromEnv(context.Background(), []agent.ModelSpec{{Name: "a"}}, agent.EnvDev)
	testdb.Require(t, errors.Is(err, agent.ErrModelNotConfigured), "got %v", err)
}

// LevelLabel 是日誌、標籤與報表共用的等級文字：小寫，未設定為 default。
func TestModelSpec_LevelLabel(t *testing.T) {
	testdb.Require(t, agent.ModelSpec{Name: "a", Thinking: genai.ThinkingLevelMedium}.LevelLabel() == "medium", "medium")
	testdb.Require(t, agent.ModelSpec{Name: "a"}.LevelLabel() == "default", "default")
}
