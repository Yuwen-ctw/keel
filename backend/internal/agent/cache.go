package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"iter"
	"log"
	"sync"
	"time"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

const (
	defaultCacheTTL = 10 * time.Minute
	cacheMinLeft    = time.Minute // 快取剩不到這麼久就重建，避免請求途中過期
)

// CacheCreator 建立 Vertex AI 的顯式快取（cachedContents）。*genai.Caches 符合這個介面。
type CacheCreator interface {
	Create(ctx context.Context, model string, cfg *genai.CreateCachedContentConfig) (*genai.CachedContent, error)
}

// CachingLLM 把帶工具的請求的系統提示、工具定義與工具設定放進顯式快取，命中的部分以快取價計費。
// global 端點的隱式快取不會命中，所以由這一層自行建立與沿用快取：
// 以三者的雜湊為鍵，TTL 內重複使用；不帶工具的請求（標題、摘要）與建立失敗時照原請求呼叫。
type CachingLLM struct {
	Inner  model.LLM
	Caches CacheCreator
	Model  string        // 建立快取用的模型名稱
	TTL    time.Duration // 0 表示 10 分鐘
	Now    func() time.Time

	mu      sync.Mutex
	entries map[string]*genai.CachedContent
}

var _ model.LLM = (*CachingLLM)(nil)

func (c *CachingLLM) Name() string { return c.Inner.Name() }

func (c *CachingLLM) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	if req == nil || req.Config == nil || len(req.Config.Tools) == 0 {
		return c.Inner.GenerateContent(ctx, req, stream)
	}
	name := c.cacheFor(ctx, req.Config)
	if name == "" {
		return c.Inner.GenerateContent(ctx, req, stream)
	}
	// 複製請求與設定再改，不動呼叫端的物件。帶快取時不得同時帶系統提示、工具與工具設定。
	cfg := *req.Config
	cfg.CachedContent = name
	cfg.SystemInstruction, cfg.Tools, cfg.ToolConfig = nil, nil, nil
	r := *req
	r.Config = &cfg
	return c.Inner.GenerateContent(ctx, &r, stream)
}

// cacheFor 回傳可用的快取名稱；建立失敗時回傳空字串。
func (c *CachingLLM) cacheFor(ctx context.Context, cfg *genai.GenerateContentConfig) string {
	key, err := cacheKey(cfg)
	if err != nil {
		return ""
	}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if cc, ok := c.entries[key]; ok {
		if cc.Name == "" && cc.ExpireTime.After(now) {
			return "" // 先前建立失敗，TTL 內不重試
		}
		if cc.Name != "" && cc.ExpireTime.Sub(now) > cacheMinLeft {
			return cc.Name
		}
	}
	ttl := c.TTL
	if ttl <= 0 {
		ttl = defaultCacheTTL
	}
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
		c.remember(key, &genai.CachedContent{ExpireTime: now.Add(ttl)}, now)
		return ""
	}
	if cc.ExpireTime.IsZero() {
		cc.ExpireTime = now.Add(ttl)
	}
	c.remember(key, cc, now)
	return cc.Name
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
