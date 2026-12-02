package agent_test

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"keel/internal/agent"
	"keel/internal/chat"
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
	mu     sync.Mutex
	calls  []*genai.CreateCachedContentConfig
	err    error
	tokens int32 // 建立成功時回傳的 UsageMetadata.TotalTokenCount
	now    func() time.Time
	block  map[string]chan struct{} // 系統提示 → 等到關閉才回傳

	deleted []string         // 依序記錄刪除的快取名稱
	delErr  map[string]error // 快取名稱 → 刪除時回傳的錯誤
	onDel   func()           // 每次刪除後呼叫（測試中途取消 context）
}

func (f *fakeCaches) Delete(_ context.Context, name string, _ *genai.DeleteCachedContentConfig) (*genai.DeleteCachedContentResponse, error) {
	f.mu.Lock()
	f.deleted = append(f.deleted, name)
	err := f.delErr[name]
	f.mu.Unlock()
	if f.onDel != nil {
		f.onDel()
	}
	if err != nil {
		return nil, err
	}
	return &genai.DeleteCachedContentResponse{}, nil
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
	return &genai.CachedContent{Name: fmt.Sprintf("caches/%d", len(f.calls)), ExpireTime: f.now().Add(cfg.TTL),
		UsageMetadata: &genai.CachedContentUsageMetadata{TotalTokenCount: f.tokens}}, nil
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
	f.callCtx(t, context.Background(), req)
}

func (f *cacheFixture) callCtx(t *testing.T, ctx context.Context, req *model.LLMRequest) {
	t.Helper()
	n := 0
	for resp, err := range f.llm.GenerateContent(ctx, req, false) {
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

// 建立快取的用量寫進 context 的收集器：TTL 內重用不再記；建立失敗、沒有 token 或沒有收集器時不記。
func TestCachingLLM_RecordsCreateUsage(t *testing.T) {
	f := newCacheFixture()
	f.caches.tokens = 5000
	ctx, rec := agent.WithUsageRecorder(context.Background())
	f.callCtx(t, ctx, toolReq("系統提示"))
	f.callCtx(t, ctx, toolReq("系統提示"))
	got := rec.Calls()
	testdb.Require(t, len(got) == 1 && got[0] == chat.LLMCall{Kind: "cache_create", Model: "gemini-test", PromptTokens: 5000}, "calls %+v", got)

	// 沒有收集器：照常建立，不 panic。
	f.call(t, toolReq("另一段提示"))
	testdb.Require(t, len(f.caches.calls) == 2, "creates %d", len(f.caches.calls))

	// 回傳 0 token：不記。
	f.caches.tokens = 0
	ctx, rec = agent.WithUsageRecorder(context.Background())
	f.callCtx(t, ctx, toolReq("第三段提示"))
	testdb.Require(t, len(rec.Calls()) == 0, "zero tokens %+v", rec.Calls())

	// 建立失敗：不記。
	f.caches.tokens, f.caches.err = 5000, errors.New("too small")
	ctx, rec = agent.WithUsageRecorder(context.Background())
	f.callCtx(t, ctx, toolReq("第四段提示"))
	testdb.Require(t, len(rec.Calls()) == 0, "create failed %+v", rec.Calls())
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
	testdb.Require(t, passedThrough(f.inner.reqs[0], req), "request not passed through")
}

// 只有內建工具（例如 Google 搜尋）、沒有 FunctionDeclarations 的請求不建立 cachedContents，原樣送出。
func TestCache_SkipsBuiltinOnlyTools(t *testing.T) {
	f := newCacheFixture()
	req := toolReq("查營養")
	req.Config.Tools, req.Config.ToolConfig = []*genai.Tool{{GoogleSearch: &genai.GoogleSearch{}}}, nil
	f.call(t, req)
	testdb.Require(t, len(f.caches.calls) == 0, "creates %d", len(f.caches.calls))
	testdb.Require(t, passedThrough(f.inner.reqs[0], req), "request not passed through")
}

func TestCachingLLM_FallsBackOnCreateError(t *testing.T) {
	f := newCacheFixture()
	f.caches.err = errors.New("too few tokens")
	req := toolReq("提示")
	f.call(t, req)
	testdb.Require(t, len(f.inner.reqs) == 1 && passedThrough(f.inner.reqs[0], req) && req.Config.CachedContent == "", "fallback req %+v", f.inner.reqs)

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
	testdb.Require(t, len(f.inner.reqs) == 2 && f.inner.reqs[0].Config.CachedContent != "" && passedThrough(f.inner.reqs[1], req), "retry reqs %+v", f.inner.reqs)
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

// passedThrough 回報 got 是否為 req 原樣送出（只多了標籤）：內容、系統提示、工具相同且沒有帶快取。
func passedThrough(got, req *model.LLMRequest) bool {
	g, r := got.Config, req.Config
	return len(got.Contents) == len(req.Contents) && got.Contents[0] == req.Contents[0] &&
		g.CachedContent == "" && g.SystemInstruction == r.SystemInstruction &&
		len(g.Tools) == len(r.Tools) && g.ToolConfig == r.ToolConfig && len(g.Labels) == 3
}

// 回覆請求帶模型設定的思考等級與 thinking 標籤；快取照常命中，不修改呼叫端的設定，建立快取不帶思考設定。
func TestCachingLLM_ThinkingOnReply(t *testing.T) {
	f := newCacheFixture()
	f.llm.Thinking = genai.ThinkingLevelMedium
	req := toolReq("系統提示")
	f.callCtx(t, agent.WithCallLabels(context.Background(), uuid.New(), "reply"), req)
	got := f.inner.reqs[0].Config
	testdb.Require(t, got.ThinkingConfig != nil && got.ThinkingConfig.ThinkingLevel == genai.ThinkingLevelMedium &&
		!got.ThinkingConfig.IncludeThoughts, "thinking %+v", got.ThinkingConfig)
	testdb.Require(t, got.CachedContent != "", "cache not used")
	testdb.Require(t, got.Labels["thinking"] == "medium", "labels %v", got.Labels)
	testdb.Require(t, req.Config.ThinkingConfig == nil && req.Config.Labels == nil, "caller config modified: %+v", req.Config)
	testdb.Require(t, len(f.caches.calls) == 1, "creates %d", len(f.caches.calls))
}

// 沒有設定等級時回覆請求不帶思考設定，thinking 標籤為 default。
func TestCachingLLM_ThinkingDefaultLabel(t *testing.T) {
	f := newCacheFixture()
	f.callCtx(t, agent.WithCallLabels(context.Background(), uuid.New(), "reply"), toolReq("系統提示"))
	got := f.inner.reqs[0].Config
	testdb.Require(t, got.ThinkingConfig == nil, "thinking %+v", got.ThinkingConfig)
	testdb.Require(t, got.Labels["thinking"] == "default", "labels %v", got.Labels)
}

// 回覆以外的請求（標題、摘要、營養查詢、圖片描述）不帶思考設定，也沒有 thinking 標籤。
func TestCachingLLM_NoThinkingForOtherKinds(t *testing.T) {
	for _, kind := range []string{"title", "summary", "food_lookup", "image_note"} {
		f := newCacheFixture()
		f.llm.Thinking = genai.ThinkingLevelHigh
		req := &model.LLMRequest{
			Contents: []*genai.Content{genai.NewContentFromText("你好", genai.RoleUser)},
			Config:   &genai.GenerateContentConfig{SystemInstruction: genai.NewContentFromText("標題", genai.RoleUser)},
		}
		f.callCtx(t, agent.WithCallLabels(context.Background(), uuid.New(), kind), req)
		got := f.inner.reqs[0].Config
		_, has := got.Labels["thinking"]
		testdb.Require(t, got.ThinkingConfig == nil && !has, "%s: thinking %+v labels %v", kind, got.ThinkingConfig, got.Labels)
	}
}
