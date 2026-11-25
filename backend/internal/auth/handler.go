package auth

import (
	"net/http"

	"keel/internal/platform/httpx"
)

type publicConfig struct {
	ProjectID      string `json:"projectId"`
	APIKey         string `json:"apiKey"`
	GoogleClientID string `json:"googleClientId"`
	EmulatorHost   string `json:"emulatorHost,omitempty"`
}

// ConfigHandler 回傳前端初始化 Firebase 所需的公開設定；不含允許名單。
func ConfigHandler(cfg Config) http.Handler {
	body := publicConfig{
		ProjectID:      cfg.ProjectID,
		APIKey:         cfg.APIKey,
		GoogleClientID: cfg.GoogleClientID,
		EmulatorHost:   cfg.EmulatorHost,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, body)
	})
}
