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
	defaultModels   = "gemini-3.5-flash-lite:medium"
)

// ModelSpec 是模型清單中的一項：模型名稱與回覆時的思考等級（空字串為不設定，由模型使用預設值）。
// 等級不是模型名稱的一部分：API、對話、用量與快取都只用 Name。
type ModelSpec struct {
	Name     string
	Thinking genai.ThinkingLevel
}

// LevelLabel 回傳等級的文字（小寫，未設定為 default）；日誌、thinking 標籤與評估報表共用。
func (s ModelSpec) LevelLabel() string { return thinkingLabel(s.Thinking) }

func thinkingLabel(level genai.ThinkingLevel) string {
	if level == "" {
		return "default"
	}
	return strings.ToLower(string(level))
}

// thinkingLevels 是可設定的思考等級（小寫）對應的 genai 值。
var thinkingLevels = map[string]genai.ThinkingLevel{
	"minimal": genai.ThinkingLevelMinimal,
	"low":     genai.ThinkingLevelLow,
	"medium":  genai.ThinkingLevelMedium,
	"high":    genai.ThinkingLevelHigh,
	"xhigh":   genai.ThinkingLevelXhigh,
}

// ParseModelSpec 解析單一項目「模型名稱」或「模型名稱:等級」：去除前後空白，等級不分大小寫。
// 名稱為空、冒號後為空或等級不是 minimal、low、medium、high、xhigh 時回錯誤，訊息帶出原始項目。
// 只檢查格式，不檢查模型是否支援該等級。
func ParseModelSpec(item string) (ModelSpec, error) {
	raw := strings.TrimSpace(item)
	name, level, hasLevel := strings.Cut(raw, ":")
	name = strings.TrimSpace(name)
	if name == "" {
		return ModelSpec{}, fmt.Errorf("KEEL_GEMINI_MODELS 的 %q：缺少模型名稱", raw)
	}
	if !hasLevel {
		return ModelSpec{Name: name}, nil
	}
	tl, ok := thinkingLevels[strings.ToLower(strings.TrimSpace(level))]
	if !ok {
		return ModelSpec{}, fmt.Errorf("KEEL_GEMINI_MODELS 的 %q：思考等級必須是 minimal、low、medium、high 或 xhigh", raw)
	}
	return ModelSpec{Name: name, Thinking: tl}, nil
}

// ModelSpecsFromEnv 解析 KEEL_GEMINI_MODELS（以逗號分隔，第一個為預設模型）：
// 略過空項目、依名稱去除重複（保留第一次出現的項目與它的等級）；未設定或解析後為空時用 gemini-3.5-flash-lite:medium。
// 任一項格式錯誤時回錯誤。不需要 GOOGLE_CLOUD_PROJECT，成功時回傳值永遠非空。
func ModelSpecsFromEnv(getenv func(string) string) ([]ModelSpec, error) {
	specs, err := parseModelSpecs(getenv("KEEL_GEMINI_MODELS"))
	if err != nil {
		return nil, err
	}
	if len(specs) == 0 {
		return parseModelSpecs(defaultModels)
	}
	return specs, nil
}

func parseModelSpecs(s string) ([]ModelSpec, error) {
	var specs []ModelSpec
	for item := range strings.SplitSeq(s, ",") {
		if strings.TrimSpace(item) == "" {
			continue
		}
		sp, err := ParseModelSpec(item)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(specs, func(x ModelSpec) bool { return x.Name == sp.Name }) {
			specs = append(specs, sp)
		}
	}
	return specs, nil
}

// SpecNames 依序回傳各項的模型名稱。
func SpecNames(specs []ModelSpec) []string {
	names := make([]string, len(specs))
	for i, s := range specs {
		names[i] = s.Name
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

// Release 對每個 CachingLLM 呼叫 Release，刪除它們建立的顯式快取；其他模型略過。nil 的 Models 不做事。
func (m *Models) Release(ctx context.Context) {
	if m == nil {
		return
	}
	for _, n := range m.names {
		if c, ok := m.llms[n].(*CachingLLM); ok {
			c.Release(ctx)
		}
	}
}

// Resolve 回傳實際要用的模型名稱：在清單內回傳原名，否則回傳預設模型。
func (m *Models) Resolve(name string) string {
	if _, ok := m.Get(name); ok {
		return name
	}
	return m.Default()
}

// NewModelsFromEnv 為 specs 中每個模型建立 Vertex AI 上的 Gemini 模型，認證走 Application Default Credentials。
// 每個模型各自包一層 CachingLLM（顯式快取各自獨立，帶該模型的思考等級），共用一個 genai.Client 的 Caches。
//   - GOOGLE_CLOUD_PROJECT：必填
//   - GOOGLE_CLOUD_LOCATION：預設 global
//
// env 是每次請求的 env 標籤（EnvProd、EnvDev、EnvTest）。
func NewModelsFromEnv(ctx context.Context, specs []ModelSpec, env string) (*Models, error) {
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
	llms := make([]model.LLM, 0, len(specs))
	for _, sp := range specs {
		mc := cfg
		m, err := gemini.NewModel(ctx, sp.Name, &mc)
		if err != nil {
			return nil, fmt.Errorf("agent: 建立模型 %s: %w", sp.Name, err)
		}
		// 系統提示與工具定義走顯式快取（global 端點的隱式快取不會命中）。
		llms = append(llms, &CachingLLM{Inner: m, Caches: client.Caches, Model: sp.Name, Env: env, Thinking: sp.Thinking})
	}
	return NewModels(llms...), nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
