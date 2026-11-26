package auth

import (
	"errors"
	"fmt"
	"strings"
)

// Config 是身分驗證的啟動設定。
type Config struct {
	ProjectID      string
	APIKey         string
	GoogleClientID string
	EmulatorHost   string
	Allowed        Allowlist
}

// ConfigFromEnv 由環境變數讀取設定；缺漏時回傳指出變數名稱的錯誤。
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	cfg := Config{
		ProjectID:      getenv("FIREBASE_PROJECT_ID"),
		APIKey:         getenv("KEEL_FIREBASE_API_KEY"),
		GoogleClientID: getenv("KEEL_GOOGLE_CLIENT_ID"),
		EmulatorHost:   getenv("FIREBASE_AUTH_EMULATOR_HOST"),
	}
	if cfg.ProjectID == "" {
		return Config{}, errors.New("FIREBASE_PROJECT_ID 未設定：需要 Firebase 專案 ID")
	}
	allowed, err := ParseAllowlist(getenv("KEEL_ALLOWED_EMAILS"))
	if err != nil {
		return Config{}, fmt.Errorf("KEEL_ALLOWED_EMAILS 設定錯誤：%w", err)
	}
	cfg.Allowed = allowed
	if cfg.EmulatorHost != "" && getenv("K_SERVICE") != "" {
		return Config{}, errors.New("FIREBASE_AUTH_EMULATOR_HOST 不可在 Cloud Run 上設定：模擬器不會驗證簽章，正式環境必須移除")
	}
	if cfg.EmulatorHost != "" && !strings.HasPrefix(cfg.ProjectID, "demo-") {
		return Config{}, errors.New("FIREBASE_PROJECT_ID 必須以 demo- 開頭：設定 FIREBASE_AUTH_EMULATOR_HOST（模擬器模式，不驗證簽章）時只能使用 demo- 專案")
	}
	if cfg.EmulatorHost == "" {
		if cfg.APIKey == "" {
			return Config{}, errors.New("KEEL_FIREBASE_API_KEY 未設定：未使用模擬器時必須提供")
		}
		if cfg.GoogleClientID == "" {
			return Config{}, errors.New("KEEL_GOOGLE_CLIENT_ID 未設定：未使用模擬器時必須提供")
		}
	}
	return cfg, nil
}
