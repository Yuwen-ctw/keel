package agent

import (
	"context"
	"sync"

	"keel/internal/chat"
)

// UsageRecorder 收集不經過模型回應事件的用量（目前是建立顯式快取），由回覆流程併入這一輪的用量。並行安全。
type UsageRecorder struct {
	mu    sync.Mutex
	calls []chat.LLMCall
}

type usageRecorderKey struct{}

// WithUsageRecorder 回傳帶有新收集器的 context。
func WithUsageRecorder(ctx context.Context) (context.Context, *UsageRecorder) {
	r := &UsageRecorder{}
	return context.WithValue(ctx, usageRecorderKey{}, r), r
}

// Calls 回傳目前收集到的用量複本。
func (r *UsageRecorder) Calls() []chat.LLMCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]chat.LLMCall(nil), r.calls...)
}

// recordUsage 把一筆用量寫進 ctx 的收集器；ctx 沒有收集器時不做事。
func recordUsage(ctx context.Context, c chat.LLMCall) {
	r, ok := ctx.Value(usageRecorderKey{}).(*UsageRecorder)
	if !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, c)
}
