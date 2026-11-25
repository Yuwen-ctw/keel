// Package agent 把對話、附件與工具接上 ADK 的 LLM agent，產生 AI 回覆。
package agent

import (
	"context"
	"errors"
	"fmt"
	"os"

	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/genai"
)

// ErrModelNotConfigured 表示缺少 GOOGLE_CLOUD_PROJECT。
var ErrModelNotConfigured = errors.New("agent: 模型未設定")

const (
	defaultLocation = "global"
	defaultModel    = "gemini-3.8-flash"
)

// NewModelFromEnv 以環境變數建立 Vertex AI 上的 Gemini 模型，認證走 Application Default Credentials。
//   - GOOGLE_CLOUD_PROJECT：必填
//   - GOOGLE_CLOUD_LOCATION：預設 global
//   - KEEL_GEMINI_MODEL：預設 gemini-3.8-flash
func NewModelFromEnv(ctx context.Context) (model.LLM, error) {
	project := os.Getenv("GOOGLE_CLOUD_PROJECT")
	if project == "" {
		return nil, ErrModelNotConfigured
	}
	location := envOr("GOOGLE_CLOUD_LOCATION", defaultLocation)
	name := envOr("KEEL_GEMINI_MODEL", defaultModel)
	m, err := gemini.NewModel(ctx, name, &genai.ClientConfig{
		Backend:  genai.BackendVertexAI,
		Project:  project,
		Location: location,
	})
	if err != nil {
		return nil, fmt.Errorf("agent: 建立模型: %w", err)
	}
	return m, nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
