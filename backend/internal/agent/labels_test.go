package agent_test

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"keel/internal/agent"
	"keel/internal/platform/testdb"
)

func TestEnvFromEnv(t *testing.T) {
	for in, want := range map[string]string{"": agent.EnvDev, "prod": agent.EnvProd, "dev": agent.EnvDev} {
		got, err := agent.EnvFromEnv(func(string) string { return in })
		testdb.Require(t, err == nil && got == want, "%q → %q %v", in, got, err)
	}
	for _, in := range []string{"staging", "PROD", "test"} {
		_, err := agent.EnvFromEnv(func(string) string { return in })
		testdb.Require(t, err != nil && strings.Contains(err.Error(), "KEEL_ENV"), "%q: %v", in, err)
	}
}

func labelsOf(r *model.LLMRequest) map[string]string {
	if r.Config == nil {
		return nil
	}
	return r.Config.Labels
}

// 走快取與不走快取的請求都帶 env、user、kind；回覆請求另帶 thinking（未設定等級為 default）。
func TestCachingLLM_Labels(t *testing.T) {
	f := newCacheFixture()
	f.llm.Env = agent.EnvProd
	uid := uuid.New()
	ctx := agent.WithCallLabels(context.Background(), uid, "reply")
	f.callCtx(t, ctx, toolReq("系統提示"))
	plain := toolReq("標題")
	plain.Config.Tools, plain.Config.ToolConfig = nil, nil
	f.callCtx(t, ctx, plain)
	want := map[string]string{"env": "prod", "user": uid.String(), "kind": "reply", "thinking": "default"}
	testdb.Require(t, len(f.inner.reqs) == 2, "reqs %d", len(f.inner.reqs))
	testdb.Require(t, f.inner.reqs[0].Config.CachedContent != "", "first request should use cache")
	for i, r := range f.inner.reqs {
		testdb.Require(t, maps.Equal(labelsOf(r), want), "req %d labels %v", i, labelsOf(r))
	}
}

func TestCachingLLM_LabelsDefaults(t *testing.T) {
	f := newCacheFixture()
	f.call(t, toolReq("提示"))
	f.callCtx(t, agent.WithCallLabels(context.Background(), uuid.Nil, "title"), toolReq("提示"))
	testdb.Require(t, maps.Equal(labelsOf(f.inner.reqs[0]), map[string]string{"env": "dev", "user": "none", "kind": "unknown"}), "defaults %v", labelsOf(f.inner.reqs[0]))
	testdb.Require(t, maps.Equal(labelsOf(f.inner.reqs[1]), map[string]string{"env": "dev", "user": "none", "kind": "title"}), "nil uid %v", labelsOf(f.inner.reqs[1]))
}

func TestCachingLLM_LabelsDoNotMutateCaller(t *testing.T) {
	f := newCacheFixture()
	nilCfg := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)}}
	f.call(t, nilCfg)
	testdb.Require(t, nilCfg.Config == nil, "caller config set")
	testdb.Require(t, len(labelsOf(f.inner.reqs[0])) == 3, "nil config labels %v", labelsOf(f.inner.reqs[0]))

	req := toolReq("提示")
	req.Config.Labels = map[string]string{"a": "b"}
	f.call(t, req)
	got := labelsOf(f.inner.reqs[1])
	testdb.Require(t, len(got) == 4 && got["a"] == "b", "merged labels %v", got)
	testdb.Require(t, maps.Equal(req.Config.Labels, map[string]string{"a": "b"}), "caller labels mutated %v", req.Config.Labels)
}

// 快取失效改用原請求重試時同樣帶標籤。
func TestCachingLLM_LabelsOnRetry(t *testing.T) {
	f := newCacheFixture()
	f.inner.failCached = true
	uid := uuid.New()
	f.callCtx(t, agent.WithCallLabels(context.Background(), uid, "reply"), toolReq("提示"))
	testdb.Require(t, len(f.inner.reqs) == 2 && f.inner.reqs[1].Config.CachedContent == "", "reqs %+v", f.inner.reqs)
	testdb.Require(t, labelsOf(f.inner.reqs[1])["user"] == uid.String() && labelsOf(f.inner.reqs[1])["kind"] == "reply", "retry labels %v", labelsOf(f.inner.reqs[1]))
}
