package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"iter"
	"log"
	"net/http"
	"sync"
	"time"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"keel/internal/chat"
)

const (
	defaultCacheTTL = 10 * time.Minute
	cacheMinLeft    = time.Minute // 快取剩不到這麼久就重建，避免請求途中過期
)

// CacheStore 建立與刪除 Vertex AI 的顯式快取（cachedContents）。*genai.Caches 符合這個介面。
type CacheStore interface {
	Create(ctx context.Context, model string, cfg *genai.CreateCachedContentConfig) (*genai.CachedContent, error)
	Delete(ctx context.Context, name string, cfg *genai.DeleteCachedContentConfig) (*genai.DeleteCachedContentResponse, error)
}

// CachingLLM 把帶工具的請求的系統提示、工具定義與工具設定放進顯式快取，命中的部分以快取價計費。
// global 端點的隱式快取不會命中，所以由這一層自行建立與沿用快取：
// 以三者的雜湊為鍵，TTL 內重複使用；沒有 FunctionDeclarations 的請求（標題、摘要、營養查詢）與建立失敗時照原請求呼叫。
// 用完時以 Release 刪除，儲存費只算實際使用的期間。
type CachingLLM struct {
	Inner  model.LLM
	Caches CacheStore
	Model  string        // 建立快取用的模型名稱
	TTL    time.Duration // 0 表示 10 分鐘
	Now    func() time.Time
	Env    string // 請求的 env 標籤；空字串視為 dev
	// Thinking 是回覆請求的思考等級；空字串為不設定（由模型使用預設值）。
	Thinking genai.ThinkingLevel

	mu      sync.Mutex
	entries map[string]*genai.CachedContent
}

var _ model.LLM = (*CachingLLM)(nil)

func (c *CachingLLM) Name() string { return c.Inner.Name() }

func (c *CachingLLM) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	req = c.labeled(ctx, req)
	if !hasFunctions(req.Config.Tools) {
		return c.Inner.GenerateContent(ctx, req, stream)
	}
	key, name := c.cacheFor(ctx, req.Config)
	if name == "" {
		return c.Inner.GenerateContent(ctx, req, stream)
	}
	// 複製請求與設定再改，不動呼叫端的物件。帶快取時不得同時帶系統提示、工具與工具設定。
	cfg := *req.Config
	cfg.CachedContent = name
	cfg.SystemInstruction, cfg.Tools, cfg.ToolConfig = nil, nil, nil
	r := *req
	r.Config = &cfg
	return func(yield func(*model.LLMResponse, error) bool) {
		yielded := false
		for resp, err := range c.Inner.GenerateContent(ctx, &r, stream) {
			if err != nil && !yielded && ctx.Err() == nil {
				// 還沒送出任何回應就失敗（例如快取在伺服器端已被刪除）：這個快取 TTL 內不再使用，改用原請求重試一次。
				log.Printf("agent cache use code=%s", errCode(err))
				c.invalidate(key, name)
				for resp, err := range c.Inner.GenerateContent(ctx, req, stream) {
					if !yield(resp, err) {
						return
					}
				}
				return
			}
			yielded = true
			if !yield(resp, err) {
				return
			}
		}
	}
}

// hasFunctions 回報工具中是否有 FunctionDeclarations。只有內建工具（例如營養查詢的 Google 搜尋）的請求是一次性的，不建立快取。
func hasFunctions(tools []*genai.Tool) bool {
	for _, t := range tools {
		if t != nil && len(t.FunctionDeclarations) > 0 {
			return true
		}
	}
	return false
}

// invalidate 把仍指向 name 的快取改記成失敗，TTL 內不再使用也不重建。
func (c *CachingLLM) invalidate(key, name string) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if cc, ok := c.entries[key]; ok && cc.Name == name {
		c.remember(key, &genai.CachedContent{ExpireTime: now.Add(c.ttl())}, now)
	}
}

// Release 刪除目前記住、已建立且未到期的快取，並清空記錄；之後的請求會重新建立快取。
// 依序刪除，失敗只記 log（NOT_FOUND 視為已刪除），沒刪到的快取照 TTL 到期；ctx 取消時停止。
func (c *CachingLLM) Release(ctx context.Context) {
	now := c.now()
	c.mu.Lock()
	var names []string
	for _, cc := range c.entries {
		if cc.Name != "" && cc.ExpireTime.After(now) {
			names = append(names, cc.Name)
		}
	}
	c.entries = nil
	c.mu.Unlock()
	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		_, err := c.Caches.Delete(ctx, name, nil)
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return // 期限到了，不是刪除失敗
		}
		var api genai.APIError
		if !(errors.As(err, &api) && api.Code == http.StatusNotFound) {
			log.Printf("agent cache delete code=%s", errCode(err))
		}
	}
}

func (c *CachingLLM) ttl() time.Duration {
	if c.TTL <= 0 {
		return defaultCacheTTL
	}
	return c.TTL
}

// cacheFor 回傳快取鍵與可用的快取名稱；建立失敗時名稱為空字串。
// 建立快取的網路請求不持有鎖，其他內容的請求不必排隊；同一內容同時建立時可能多建一個，到期後自動刪除。
func (c *CachingLLM) cacheFor(ctx context.Context, cfg *genai.GenerateContentConfig) (string, string) {
	key, err := cacheKey(cfg)
	if err != nil {
		return "", ""
	}
	now := c.now()
	c.mu.Lock()
	if cc, ok := c.entries[key]; ok {
		if cc.Name == "" && cc.ExpireTime.After(now) {
			c.mu.Unlock()
			return key, "" // 先前建立失敗，TTL 內不重試
		}
		if cc.Name != "" && cc.ExpireTime.Sub(now) > cacheMinLeft {
			c.mu.Unlock()
			return key, cc.Name
		}
	}
	c.mu.Unlock()
	ttl := c.ttl()
	cc, err := c.Caches.Create(ctx, c.Model, &genai.CreateCachedContentConfig{
		TTL:               ttl,
		DisplayName:       "keel-agent",
		SystemInstruction: cfg.SystemInstruction,
		Tools:             cfg.Tools,
		ToolConfig:        cfg.ToolConfig,
	})
	if err != nil {
		// 建立失敗（例如不到 4,096 token 的最低門檻）：同樣的內容在 TTL 內不再嘗試，避免每次多打一個失敗的請求。
		log.Printf("agent cache create code=%s", errCode(err))
		c.mu.Lock()
		c.remember(key, &genai.CachedContent{ExpireTime: now.Add(ttl)}, now)
		c.mu.Unlock()
		return key, ""
	}
	if cc.ExpireTime.IsZero() {
		cc.ExpireTime = now.Add(ttl)
	}
	// 建立快取的 token 也要計費：記成 cache_create，由回覆流程計入用量。
	if u := cc.UsageMetadata; u != nil && u.TotalTokenCount > 0 {
		recordUsage(ctx, chat.LLMCall{Kind: chat.KindCacheCreate, Model: c.Inner.Name(), PromptTokens: u.TotalTokenCount})
	}
	c.mu.Lock()
	c.remember(key, cc, now)
	c.mu.Unlock()
	return key, cc.Name
}

// labeled 回傳加上 env、user、kind 標籤的請求複本（帳單匯出依標籤拆分費用）；不修改呼叫端的請求與設定。
// 回覆請求（kind=reply）另加 thinking 標籤（小寫等級，未設定為 default），有設定等級時帶 ThinkingConfig（不回傳思考內容）；
// 帶快取的請求由這份複本再複製，所以同樣保留思考設定。
func (c *CachingLLM) labeled(ctx context.Context, req *model.LLMRequest) *model.LLMRequest {
	r := model.LLMRequest{}
	if req != nil {
		r = *req
	}
	cfg := genai.GenerateContentConfig{}
	if r.Config != nil {
		cfg = *r.Config
	}
	cfg.Labels = requestLabels(ctx, c.Env, cfg.Labels)
	if callKind(ctx) == "reply" {
		if c.Thinking != "" {
			cfg.ThinkingConfig = &genai.ThinkingConfig{ThinkingLevel: c.Thinking}
		}
		cfg.Labels["thinking"] = thinkingLabel(c.Thinking)
	}
	r.Config = &cfg
	return &r
}

// remember 記下 key 對應的快取（Name 為空表示建立失敗），並移除已過期的項目，避免長時間執行時累積。呼叫端須持有 mu。
func (c *CachingLLM) remember(key string, cc *genai.CachedContent, now time.Time) {
	if c.entries == nil {
		c.entries = map[string]*genai.CachedContent{}
	}
	for k, v := range c.entries {
		if !v.ExpireTime.After(now) {
			delete(c.entries, k)
		}
	}
	c.entries[key] = cc
}

func (c *CachingLLM) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func cacheKey(cfg *genai.GenerateContentConfig) (string, error) {
	b, err := json.Marshal(struct {
		System     *genai.Content
		Tools      []*genai.Tool
		ToolConfig *genai.ToolConfig
	}{cfg.SystemInstruction, cfg.Tools, cfg.ToolConfig})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
