package agent_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"keel/internal/agent"
	"keel/internal/agent/agenttest"
	"keel/internal/platform/testdb"
)

func TestModelNamesFromEnv(t *testing.T) {
	cases := []struct {
		name string
		env  string
		want []string
	}{
		{"未設定用預設", "", []string{"gemini-3.5-flash-lite"}},
		{"去空白、略過空項目、去重複", " a , ,b,a ", []string{"a", "b"}},
		{"解析後為空用預設", " , ", []string{"gemini-3.5-flash-lite"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := agent.ModelNamesFromEnv(func(key string) string {
				if key == "KEEL_GEMINI_MODELS" {
					return c.env
				}
				return ""
			})
			testdb.Require(t, slices.Equal(got, c.want), "got %q, want %q", got, c.want)
		})
	}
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
	_, err := agent.NewModelsFromEnv(context.Background(), []string{"a"}, agent.EnvDev)
	testdb.Require(t, errors.Is(err, agent.ErrModelNotConfigured), "got %v", err)
}
