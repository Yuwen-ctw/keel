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
	// At 是呼叫時間，用來選價；寫入時以資料庫的 created_at 為準，不另存欄位。
	At time.Time
}

// MessageUsage 是一則 AI 回覆的用量摘要。CostUSD 為估算的美金金額，任一呼叫的模型沒有價格時為 nil。
type MessageUsage struct {
	Calls   int      `json:"calls"`
	Tokens  int64    `json:"tokens"`
	CostUSD *float64 `json:"cost_usd"`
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
	var cost float64
	priced := true
	for _, c := range calls {
		u.Tokens += int64(c.PromptTokens) + int64(c.OutputTokens) + int64(c.ThinkingTokens) + int64(c.ToolPromptTokens)
		if v, ok := CostUSD(c); ok {
			cost += v
		} else {
			priced = false
		}
	}
	if priced {
		u.CostUSD = &cost
	}
	return u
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
		`SELECT assistant_message_id, kind, model, prompt_tokens, cached_tokens, output_tokens, thinking_tokens, tool_prompt_tokens, created_at
		 FROM chat.llm_usage WHERE assistant_message_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	calls := map[uuid.UUID][]LLMCall{}
	for rows.Next() {
		var id uuid.UUID
		var c LLMCall
		if err := rows.Scan(&id, &c.Kind, &c.Model, &c.PromptTokens, &c.CachedTokens, &c.OutputTokens, &c.ThinkingTokens, &c.ToolPromptTokens, &c.At); err != nil {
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
