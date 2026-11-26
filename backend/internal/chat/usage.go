package chat

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// LLMCall 是一次模型呼叫的 token 用量。Kind 為 "reply"、"title" 或 "summary"。
// PromptTokens 含 CachedTokens（快取命中的部分）。
type LLMCall struct {
	Kind             string
	Model            string
	PromptTokens     int32
	CachedTokens     int32
	OutputTokens     int32
	ThinkingTokens   int32
	ToolPromptTokens int32
}

// MessageUsage 是一則 AI 回覆的用量摘要。Model 為最後一次呼叫的模型。
type MessageUsage struct {
	Calls  int    `json:"calls"`
	Tokens int64  `json:"tokens"`
	Model  string `json:"model"`
}

// ModelUsage 是對話中單一模型的累計用量。
type ModelUsage struct {
	Model  string `json:"model"`
	Calls  int    `json:"calls"`
	Tokens int64  `json:"tokens"`
}

// ConversationUsage 是對話的累計 token 與各模型明細；ByModel 依 tokens 由多到少排列。
type ConversationUsage struct {
	Tokens  int64        `json:"tokens"`
	ByModel []ModelUsage `json:"by_model"`
}

// InsertUsage 寫入一組模型呼叫用量；calls 為空時不做事。
// userMsgID / assistantMsgID 可為 nil（標題、摘要，或回覆失敗而沒有保存 AI 回覆）。
func InsertUsage(ctx context.Context, tx pgx.Tx, uid, convID uuid.UUID, userMsgID, assistantMsgID *uuid.UUID, calls []LLMCall) error {
	if len(calls) == 0 {
		return nil
	}
	// 表有 RLS，不能用 COPY；以 batch 送出多筆 INSERT。
	var b pgx.Batch
	for _, c := range calls {
		b.Queue(`INSERT INTO chat.llm_usage (user_id, conversation_id, user_message_id, assistant_message_id, kind, model,
			prompt_tokens, cached_tokens, output_tokens, thinking_tokens, tool_prompt_tokens)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			uid, convID, userMsgID, assistantMsgID, c.Kind, c.Model,
			c.PromptTokens, c.CachedTokens, c.OutputTokens, c.ThinkingTokens, c.ToolPromptTokens)
	}
	return tx.SendBatch(ctx, &b).Close()
}

// SummarizeUsage 彙總一則回覆的所有呼叫；calls 為空時回傳 nil。
func SummarizeUsage(calls []LLMCall) *MessageUsage {
	if len(calls) == 0 {
		return nil
	}
	u := &MessageUsage{Calls: len(calls)}
	for _, c := range calls {
		u.Tokens += int64(c.PromptTokens) + int64(c.OutputTokens) + int64(c.ThinkingTokens) + int64(c.ToolPromptTokens)
		u.Model = c.Model
	}
	return u
}

// ConversationUsageOf 回傳對話所有模型呼叫（回覆、標題、摘要）的累計 token 與各模型明細，
// 算法與 MessageUsage.Tokens 相同。沒有紀錄時 ByModel 為空 slice。在呼叫端的 RLS 交易內查詢。
func ConversationUsageOf(ctx context.Context, tx pgx.Tx, convID uuid.UUID) (ConversationUsage, error) {
	rows, err := tx.Query(ctx,
		`SELECT model, count(*)::int,
			coalesce(sum(prompt_tokens::bigint + output_tokens + thinking_tokens + tool_prompt_tokens), 0)::bigint AS tokens
		 FROM chat.llm_usage WHERE conversation_id = $1
		 GROUP BY model ORDER BY tokens DESC, model`, convID)
	if err != nil {
		return ConversationUsage{}, err
	}
	defer rows.Close()
	cu := ConversationUsage{ByModel: []ModelUsage{}}
	for rows.Next() {
		var m ModelUsage
		if err := rows.Scan(&m.Model, &m.Calls, &m.Tokens); err != nil {
			return ConversationUsage{}, err
		}
		cu.Tokens += m.Tokens
		cu.ByModel = append(cu.ByModel, m)
	}
	return cu, rows.Err()
}

// TokensSince 回傳使用者 uid 自 since 起所有模型呼叫（回覆、標題、摘要）的 token 合計，
// 算法與 MessageUsage.Tokens 相同：prompt + output + thinking + tool_prompt（cached 已含在 prompt 內，不重複計）。
// 在呼叫端的 RLS 交易內查詢。
func TokensSince(ctx context.Context, tx pgx.Tx, uid uuid.UUID, since time.Time) (int64, error) {
	var n int64
	err := tx.QueryRow(ctx,
		`SELECT coalesce(sum(prompt_tokens::bigint + output_tokens + thinking_tokens + tool_prompt_tokens), 0)::bigint
		 FROM chat.llm_usage WHERE user_id = $1 AND created_at >= $2`, uid, since).Scan(&n)
	return n, err
}

// UsageByAssistantMessage 回傳每則 AI 回覆的用量摘要；沒有用量紀錄的訊息不在結果中。
func UsageByAssistantMessage(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]*MessageUsage, error) {
	out := map[uuid.UUID]*MessageUsage{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx,
		`SELECT assistant_message_id, kind, model, prompt_tokens, cached_tokens, output_tokens, thinking_tokens, tool_prompt_tokens
		 FROM chat.llm_usage WHERE assistant_message_id = ANY($1) ORDER BY created_at, id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	calls := map[uuid.UUID][]LLMCall{}
	for rows.Next() {
		var id uuid.UUID
		var c LLMCall
		if err := rows.Scan(&id, &c.Kind, &c.Model, &c.PromptTokens, &c.CachedTokens, &c.OutputTokens, &c.ThinkingTokens, &c.ToolPromptTokens); err != nil {
			return nil, err
		}
		calls[id] = append(calls[id], c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id, cs := range calls {
		out[id] = SummarizeUsage(cs)
	}
	return out, nil
}
