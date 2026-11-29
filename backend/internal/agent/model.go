// Package agent 把對話、附件與工具接上 ADK 的 LLM agent，產生 AI 回覆。
package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/genai"
)

// ErrModelNotConfigured 表示缺少 GOOGLE_CLOUD_PROJECT。
var ErrModelNotConfigured = errors.New("agent: 模型未設定")

const (
	defaultLocation = "global"
	defaultModels   = "gemini-3.5-flash-lite"
)

// ModelNamesFromEnv 解析 KEEL_GEMINI_MODELS（以逗號分隔，第一個為預設模型）：
// 去除前後空白、略過空項目、去除重複（保留第一次出現的位置）；解析後為空時用 gemini-3.5-flash-lite。
// 不需要 GOOGLE_CLOUD_PROJECT，回傳值永遠非空。
func ModelNamesFromEnv(getenv func(string) string) []string {
	names := parseModelNames(getenv("KEEL_GEMINI_MODELS"))
	if len(names) == 0 {
		names = parseModelNames(defaultModels)
	}
	return names
}

func parseModelNames(s string) []string {
	var names []string
	for _, n := range strings.Split(s, ",") {
		n = strings.TrimSpace(n)
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return names
}

// Models 是可用模型的登記：以 Name() 為鍵，依登記順序排列，第一個為預設模型。
type Models struct {
	names []string
	llms  map[string]model.LLM
}

// NewModels 依序登記模型；名稱重複時保留第一個。
func NewModels(llms ...model.LLM) *Models {
	m := &Models{llms: make(map[string]model.LLM, len(llms))}
	for _, l := range llms {
		n := l.Name()
		if _, ok := m.llms[n]; ok {
			continue
		}
		m.names = append(m.names, n)
		m.llms[n] = l
	}
	return m
}

// Names 回傳模型名稱（依登記順序）。nil 的 Models 視為沒有任何模型。
func (m *Models) Names() []string {
	if m == nil {
		return nil
	}
	return slices.Clone(m.names)
}

// Default 回傳預設模型名稱（第一個）；沒有登記任何模型時為空字串。
func (m *Models) Default() string {
	if m == nil || len(m.names) == 0 {
		return ""
	}
	return m.names[0]
}

// Get 依名稱取得模型。
func (m *Models) Get(name string) (model.LLM, bool) {
	if m == nil {
		return nil, false
	}
	l, ok := m.llms[name]
	return l, ok
}

// Resolve 回傳實際要用的模型名稱：在清單內回傳原名，否則回傳預設模型。
func (m *Models) Resolve(name string) string {
	if _, ok := m.Get(name); ok {
		return name
	}
	return m.Default()
}

// NewModelsFromEnv 為 names 中每個模型建立 Vertex AI 上的 Gemini 模型，認證走 Application Default Credentials。
// 每個模型各自包一層 CachingLLM（顯式快取各自獨立），共用一個 genai.Client 的 Caches。
//   - GOOGLE_CLOUD_PROJECT：必填
//   - GOOGLE_CLOUD_LOCATION：預設 global
//
// env 是每次請求的 env 標籤（EnvProd、EnvDev、EnvTest）。
func NewModelsFromEnv(ctx context.Context, names []string, env string) (*Models, error) {
	project := os.Getenv("GOOGLE_CLOUD_PROJECT")
	if project == "" {
		return nil, ErrModelNotConfigured
	}
	location := envOr("GOOGLE_CLOUD_LOCATION", defaultLocation)
	cfg := genai.ClientConfig{
		Backend:  genai.BackendVertexAI,
		Project:  project,
		Location: location,
	}
	cc := cfg // gemini.NewModel 會修改自己的設定，快取用的 client 另外複製一份
	client, err := genai.NewClient(ctx, &cc)
	if err != nil {
		return nil, fmt.Errorf("agent: 建立快取用的 client: %w", err)
	}
	llms := make([]model.LLM, 0, len(names))
	for _, name := range names {
		mc := cfg
		m, err := gemini.NewModel(ctx, name, &mc)
		if err != nil {
			return nil, fmt.Errorf("agent: 建立模型 %s: %w", name, err)
		}
		// 系統提示與工具定義走顯式快取（global 端點的隱式快取不會命中）。
		llms = append(llms, &CachingLLM{Inner: m, Caches: client.Caches, Model: name, Env: env})
	}
	return NewModels(llms...), nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
