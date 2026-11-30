package agent

import (
	"context"
	"fmt"
	"maps"

	"github.com/google/uuid"
)

// Vertex AI 請求的 env 標籤值，供 BigQuery 帳單匯出依環境拆分費用。
const (
	EnvProd = "prod"
	EnvDev  = "dev"
	EnvTest = "test" // 本機真模型測試固定使用，不由 KEEL_ENV 設定
)

// EnvFromEnv 讀取 KEEL_ENV：未設定為 dev，只接受 prod 與 dev。
func EnvFromEnv(getenv func(string) string) (string, error) {
	switch v := getenv("KEEL_ENV"); v {
	case "":
		return EnvDev, nil
	case EnvProd, EnvDev:
		return v, nil
	default:
		return "", fmt.Errorf("KEEL_ENV 必須是 prod 或 dev：%q", v)
	}
}

type callLabelsKey struct{}

type callLabels struct{ user, kind string }

// WithCallLabels 回傳帶有這次模型呼叫的使用者與用途的 context；uid 為 uuid.Nil 時使用者標籤為 none。
// kind 沿用 llm_usage 的種類（reply、title、summary、food_lookup、image_note）。
func WithCallLabels(ctx context.Context, uid uuid.UUID, kind string) context.Context {
	user := "none"
	if uid != uuid.Nil {
		user = uid.String()
	}
	return context.WithValue(ctx, callLabelsKey{}, callLabels{user: user, kind: kind})
}

// callKind 回傳 context 中這次模型呼叫的用途；沒有呼叫標籤時為 unknown。
func callKind(ctx context.Context) string {
	if l, ok := ctx.Value(callLabelsKey{}).(callLabels); ok {
		return l.kind
	}
	return "unknown"
}

// requestLabels 合併既有標籤與 env、user、kind，回傳新的 map，不修改 base。
func requestLabels(ctx context.Context, env string, base map[string]string) map[string]string {
	if env == "" {
		env = EnvDev
	}
	l, ok := ctx.Value(callLabelsKey{}).(callLabels)
	if !ok {
		l = callLabels{user: "none", kind: "unknown"}
	}
	out := maps.Clone(base)
	if out == nil {
		out = make(map[string]string, 3)
	}
	out["env"], out["user"], out["kind"] = env, l.user, l.kind
	return out
}
