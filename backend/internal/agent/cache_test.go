package agent_test

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"sync"
	"testing"
	"time"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"keel/internal/agent"
	"keel/internal/platform/testdb"
)

// recordLLM 記錄收到的請求，回傳一個固定回應。
type recordLLM struct {
	mu         sync.Mutex
	reqs       []*model.LLMRequest
	failCached bool // 帶 CachedContent 的請求回錯（模擬快取在伺服器端失效）
}

func (r *recordLLM) Name() string { return "gemini-test" }
func (r *recordLLM) GenerateContent(_ context.Context, req *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	return func(yield func(*model.LLMResponse, error) bool) {
		if r.failCached && req.Config != nil && req.Config.CachedContent != "" {
			yield(nil, errors.New("cached content not found"))
			return
		}
		yield(&model.LLMResponse{Content: genai.NewContentFromText("ok", genai.RoleModel)}, nil)
	}
}

type fakeCaches struct {
	mu    sync.Mutex
	calls []*genai.CreateCachedContentConfig
	err   error
	now   func() time.Time
	block map[string]chan struct{} // 系統提示 → 等到關閉才回傳
}

func (f *fakeCaches) Create(_ context.Context, _ string, cfg *genai.CreateCachedContentConfig) (*genai.CachedContent, error) {
	if ch := f.block[cfg.SystemInstruction.Parts[0].Text]; ch != nil {
		<-ch
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, cfg)
	if f.err != nil {
		return nil, f.err
	}
	return &genai.CachedContent{Name: fmt.Sprintf("caches/%d", len(f.calls)), ExpireTime: f.now().Add(cfg.TTL)}, nil
}

type cacheFixture struct {
	inner  *recordLLM
	caches *fakeCaches
	llm    *agent.CachingLLM
	now    time.Time
}

func newCacheFixture() *cacheFixture {
	f := &cacheFixture{inner: &recordLLM{}, now: time.Date(2026, 11, 25, 6, 0, 0, 0, time.UTC)}
	f.caches = &fakeCaches{now: func() time.Time { return f.now }}
	f.llm = &agent.CachingLLM{Inner: f.inner, Caches: f.caches, Model: "gemini-test", Now: func() time.Time { return f.now }}
	return f
}

func toolReq(system string) *model.LLMRequest {
	return &model.LLMRequest{
		Contents: []*genai.Content{genai.NewContentFromText("午餐 120", genai.RoleUser)},
		Config: &genai.GenerateContentConfig{
			SystemInstruction: genai.NewContentFromText(system, genai.RoleUser),
			Tools:             []*genai.Tool{{FunctionDeclarations: []*genai.FunctionDeclaration{{Name: "create_draft"}}}},
			ToolConfig:        &genai.ToolConfig{FunctionCallingConfig: &genai.FunctionCallingConfig{Mode: genai.FunctionCallingConfigModeAuto}},
		},
	}
}

func (f *cacheFixture) call(t *testing.T, req *model.LLMRequest) {
	t.Helper()
	n := 0
	for resp, err := range f.llm.GenerateContent(context.Background(), req, false) {
		testdb.Require(t, err == nil && resp != nil, "generate: %v", err)
		n++
	}
	testdb.Require(t, n == 1, "responses %d", n)
}

func TestCachingLLM_ReusesCache(t *testing.T) {
	f := newCacheFixture()
	r1, r2 := toolReq("系統提示"), toolReq("系統提示")
	f.call(t, r1)
	f.call(t, r2)
	testdb.Require(t, len(f.caches.calls) == 1, "creates %d", len(f.caches.calls))
	cfg := f.caches.calls[0]
	testdb.Require(t, cfg.TTL == 10*time.Minute && cfg.SystemInstruction != nil && len(cfg.Tools) == 1 && cfg.ToolConfig != nil, "cache cfg %+v", cfg)
	for i, got := range f.inner.reqs {
		c := got.Config
		testdb.Require(t, c.CachedContent == "caches/1" && c.SystemInstruction == nil && c.Tools == nil && c.ToolConfig == nil,
			"req %d config %+v", i, c)
		testdb.Require(t, len(got.Contents) == 1, "req %d contents", i)
	}
	// 呼叫端的請求不被修改。
	testdb.Require(t, r1.Config.CachedContent == "" && r1.Config.SystemInstruction != nil && r1.Config.Tools != nil, "caller req mutated %+v", r1.Config)
	testdb.Require(t, f.llm.Name() == "gemini-test", "name %q", f.llm.Name())
}

func TestCachingLLM_NewCacheWhenPrefixChanges(t *testing.T) {
	f := newCacheFixture()
	f.call(t, toolReq("提示 A"))
	f.call(t, toolReq("提示 B"))
	f.call(t, toolReq("提示 A"))
	testdb.Require(t, len(f.caches.calls) == 2, "creates %d", len(f.caches.calls))
	testdb.Require(t, f.inner.reqs[2].Config.CachedContent == "caches/1", "reuse A: %q", f.inner.reqs[2].Config.CachedContent)
}

func TestCachingLLM_RecreatesNearExpiry(t *testing.T) {
	f := newCacheFixture()
	f.call(t, toolReq("提示"))
	f.now = f.now.Add(8 * time.Minute)
	f.call(t, toolReq("提示"))
	testdb.Require(t, len(f.caches.calls) == 1, "creates after 8m %d", len(f.caches.calls))
	f.now = f.now.Add(90 * time.Second) // 剩不到 1 分鐘
	f.call(t, toolReq("提示"))
	testdb.Require(t, len(f.caches.calls) == 2 && f.inner.reqs[2].Config.CachedContent == "caches/2", "recreate %d", len(f.caches.calls))
}

func TestCachingLLM_SkipsWithoutTools(t *testing.T) {
	f := newCacheFixture()
	req := toolReq("標題提示")
	req.Config.Tools, req.Config.ToolConfig = nil, nil
	f.call(t, req)
	testdb.Require(t, len(f.caches.calls) == 0, "creates %d", len(f.caches.calls))
	testdb.Require(t, f.inner.reqs[0] == req, "request not passed through")
}

// 只有內建工具（例如 Google 搜尋）、沒有 FunctionDeclarations 的請求不建立 cachedContents，原樣送出。
func TestCache_SkipsBuiltinOnlyTools(t *testing.T) {
	f := newCacheFixture()
	req := toolReq("查營養")
	req.Config.Tools, req.Config.ToolConfig = []*genai.Tool{{GoogleSearch: &genai.GoogleSearch{}}}, nil
	f.call(t, req)
	testdb.Require(t, len(f.caches.calls) == 0, "creates %d", len(f.caches.calls))
	testdb.Require(t, f.inner.reqs[0] == req, "request not passed through")
}

func TestCachingLLM_FallsBackOnCreateError(t *testing.T) {
	f := newCacheFixture()
	f.caches.err = errors.New("too few tokens")
	req := toolReq("提示")
	f.call(t, req)
	testdb.Require(t, len(f.inner.reqs) == 1 && f.inner.reqs[0] == req && req.Config.CachedContent == "", "fallback req %+v", f.inner.reqs)

	// 同樣的內容在 TTL 內不再嘗試建立（例如不到 4,096 token 的最低門檻），過了 TTL 才重試。
	f.call(t, toolReq("提示"))
	testdb.Require(t, len(f.caches.calls) == 1, "retried within TTL: %d", len(f.caches.calls))
	f.now = f.now.Add(11 * time.Minute)
	f.call(t, toolReq("提示"))
	testdb.Require(t, len(f.caches.calls) == 2, "no retry after TTL: %d", len(f.caches.calls))
}

// 命中快取後呼叫失敗（快取在伺服器端被刪除等）：改用原請求重試一次，且 TTL 內不再使用這個快取。
func TestCachingLLM_RetriesWithoutCacheOnError(t *testing.T) {
	f := newCacheFixture()
	f.inner.failCached = true
	req := toolReq("提示")
	f.call(t, req)
	testdb.Require(t, len(f.inner.reqs) == 2 && f.inner.reqs[0].Config.CachedContent != "" && f.inner.reqs[1] == req, "retry reqs %+v", f.inner.reqs)
	f.call(t, toolReq("提示"))
	testdb.Require(t, len(f.inner.reqs) == 3 && f.inner.reqs[2].Config.CachedContent == "" && len(f.caches.calls) == 1, "cache still used: %+v", f.inner.reqs[2].Config)
}

// 建立快取的網路請求進行中，不同內容的請求不必排隊等待。
func TestCachingLLM_CreateDoesNotBlockOtherKeys(t *testing.T) {
	f := newCacheFixture()
	release := make(chan struct{})
	f.caches.block = map[string]chan struct{}{"慢": release}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range f.llm.GenerateContent(context.Background(), toolReq("慢"), false) {
		}
	}()
	time.Sleep(50 * time.Millisecond) // 讓「慢」先進入 Create
	fast := make(chan struct{})
	go func() {
		defer close(fast)
		for range f.llm.GenerateContent(context.Background(), toolReq("快"), false) {
		}
	}()
	select {
	case <-fast:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("other key blocked by an in-flight cache create")
	}
	close(release)
	<-done
}
