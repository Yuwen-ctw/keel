// Package agenttest 提供依腳本回應的假模型，讓自動化測試不必連到真正的模型。
package agenttest

import (
	"context"
	"errors"
	"iter"
	"sync"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

// ErrScriptExhausted 表示腳本已用完，又收到一次模型呼叫。
var ErrScriptExhausted = errors.New("agenttest: 腳本已用完")

// Step 是一次模型呼叫的回應：文字、工具呼叫，或錯誤（Err 不為 nil 時忽略其他欄位）。
// Block 為 true 時這次呼叫一直等到 ctx 結束，再回傳 ctx 的錯誤（模擬卡住的模型）。
type Step struct {
	Text  string
	Calls []genai.FunctionCall
	Err   error
	Block bool
	// Usage 附在最後的非 Partial 回應上；PartialUsage 為 true 時 Partial 片段也帶同一份（模擬重複出現）。
	Usage        *genai.GenerateContentResponseUsageMetadata
	PartialUsage bool
	// Grounding 附在最後的非 Partial 回應上（模擬 Google 搜尋的來源）。
	Grounding *genai.GroundingMetadata
}

// Scripted 依序以 Steps 回應每次 GenerateContent（用掉的步驟會移除，剩下的仍在 Steps），並記錄每次請求供斷言。
// 串流模式比照 ADK 的串流彙整：文字先以 Partial 片段送出，最後送出完整的非 Partial 回應。
type Scripted struct {
	Steps    []Step
	Requests []*model.LLMRequest
	// ModelName 是 Name() 回傳的模型名稱；空白時為 "scripted"。
	ModelName string

	mu sync.Mutex
}

var _ model.LLM = (*Scripted)(nil)

func (s *Scripted) Name() string {
	if s.ModelName == "" {
		return "scripted"
	}
	return s.ModelName
}

func (s *Scripted) take(req *model.LLMRequest) (Step, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Requests = append(s.Requests, req)
	if len(s.Steps) == 0 {
		return Step{}, false
	}
	st := s.Steps[0]
	s.Steps = s.Steps[1:]
	return st, true
}

func (s *Scripted) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		st, ok := s.take(req)
		if !ok {
			yield(nil, ErrScriptExhausted)
			return
		}
		if st.Block {
			<-ctx.Done()
			yield(nil, ctx.Err())
			return
		}
		if st.Err != nil {
			yield(nil, st.Err)
			return
		}
		if stream {
			for _, chunk := range halves(st.Text) {
				part := &model.LLMResponse{Content: genai.NewContentFromText(chunk, genai.RoleModel), Partial: true}
				if st.PartialUsage {
					part.UsageMetadata = st.Usage
				}
				if !yield(part, nil) {
					return
				}
			}
		}
		content := &genai.Content{Role: genai.RoleModel}
		if st.Text != "" {
			content.Parts = append(content.Parts, genai.NewPartFromText(st.Text))
		}
		for i := range st.Calls {
			fc := st.Calls[i]
			content.Parts = append(content.Parts, &genai.Part{FunctionCall: &fc})
		}
		yield(&model.LLMResponse{Content: content, TurnComplete: true, FinishReason: genai.FinishReasonStop, UsageMetadata: st.Usage, GroundingMetadata: st.Grounding}, nil)
	}
}

// halves 把文字切成至多兩段，模擬串流片段。
func halves(text string) []string {
	r := []rune(text)
	switch {
	case len(r) == 0:
		return nil
	case len(r) == 1:
		return []string{text}
	default:
		return []string{string(r[:len(r)/2]), string(r[len(r)/2:])}
	}
}
