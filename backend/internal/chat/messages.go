package chat

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

type Message struct {
	ID             uuid.UUID   `json:"id"`
	ConversationID uuid.UUID   `json:"conversation_id"`
	Seq            int64       `json:"seq"`
	Role           string      `json:"role"`
	Content        string      `json:"content"`
	AttachmentIDs  []uuid.UUID `json:"attachment_ids"`
	EventIDs       []uuid.UUID `json:"event_ids"`
	CreatedAt      time.Time   `json:"created_at"`
	// Usage 只有 AI 回覆才有：這一輪模型呼叫的用量摘要；沒有用量紀錄時為 nil。
	Usage *MessageUsage `json:"usage,omitempty"`
}

const msgCols = `id, conversation_id, seq, role, content, attachment_ids, event_ids, created_at`

func scanMsg(row pgx.Row) (Message, error) {
	var m Message
	err := row.Scan(&m.ID, &m.ConversationID, &m.Seq, &m.Role, &m.Content, &m.AttachmentIDs, &m.EventIDs, &m.CreatedAt)
	if m.AttachmentIDs == nil {
		m.AttachmentIDs = []uuid.UUID{}
	}
	if m.EventIDs == nil {
		m.EventIDs = []uuid.UUID{}
	}
	return m, err
}

// AppendMessage 在呼叫端的交易中新增訊息：先鎖對話列，seq 為目前最大值 + 1，並更新 last_active_at。
func AppendMessage(ctx context.Context, tx pgx.Tx, uid, convID uuid.UUID, role, content string, attachmentIDs, eventIDs []uuid.UUID) (Message, error) {
	var m Message
	if role != "user" && role != "assistant" {
		return m, apperr.Invalid("role", "角色不正確")
	}
	if attachmentIDs == nil {
		attachmentIDs = []uuid.UUID{}
	}
	if eventIDs == nil {
		eventIDs = []uuid.UUID{}
	}
	var locked uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM chat.conversations WHERE id = $1 FOR UPDATE`, convID).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, apperr.NotFound("找不到對話")
	}
	if err != nil {
		return m, err
	}
	if err := lockAttachments(ctx, tx, attachmentIDs); err != nil {
		return m, err
	}
	m, err = scanMsg(tx.QueryRow(ctx,
		`INSERT INTO chat.messages (user_id, conversation_id, seq, role, content, attachment_ids, event_ids)
		 VALUES ($1, $2, (SELECT coalesce(max(seq), 0) + 1 FROM chat.messages WHERE conversation_id = $2), $3, $4, $5, $6)
		 RETURNING `+msgCols, uid, convID, role, content, attachmentIDs, eventIDs))
	if err != nil {
		return m, err
	}
	_, err = tx.Exec(ctx, `UPDATE chat.conversations SET last_active_at = now() WHERE id = $1`, convID)
	return m, err
}

func queryMsgs(ctx context.Context, tx pgx.Tx, sql string, args ...any) ([]Message, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		m, err := scanMsg(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// clampMessageLimit 套用訊息列表的預設（50）與上限（200）。
func clampMessageLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	return min(limit, 200)
}

// ListMessages 依 seq 由新到舊；beforeSeq > 0 時只取 seq 小於它的訊息；limit 預設 50、上限 200。
func (s *Service) ListMessages(ctx context.Context, uid, convID uuid.UUID, beforeSeq int64, limit int) ([]Message, error) {
	limit = clampMessageLimit(limit)
	var out []Message
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM chat.conversations WHERE id = $1`, convID).Scan(&one); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return apperr.NotFound("找不到對話")
			}
			return err
		}
		var err error
		out, err = queryMsgs(ctx, tx,
			`SELECT `+msgCols+` FROM chat.messages WHERE conversation_id = $1 AND ($2 <= 0 OR seq < $2)
			 ORDER BY seq DESC LIMIT $3`, convID, beforeSeq, limit)
		if err != nil {
			return err
		}
		var ids []uuid.UUID
		for _, m := range out {
			if m.Role == "assistant" {
				ids = append(ids, m.ID)
			}
		}
		usage, err := UsageByAssistantMessage(ctx, tx, ids)
		if err != nil {
			return err
		}
		for i := range out {
			out[i].Usage = usage[out[i].ID]
		}
		return nil
	})
	return out, err
}

// RecentMessages 回傳最近 n 則，依 seq 由舊到新。
func RecentMessages(ctx context.Context, tx pgx.Tx, convID uuid.UUID, n int) ([]Message, error) {
	return queryMsgs(ctx, tx,
		`SELECT `+msgCols+` FROM (SELECT `+msgCols+` FROM chat.messages WHERE conversation_id = $1 ORDER BY seq DESC LIMIT $2) r ORDER BY seq`,
		convID, n)
}

// MessageInConversation 回傳訊息 msgID 是否屬於對話 convID（在呼叫端的 RLS 交易內查詢，只看得到本人的訊息）。
func MessageInConversation(ctx context.Context, tx pgx.Tx, msgID, convID uuid.UUID) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM chat.messages WHERE id = $1 AND conversation_id = $2)`, msgID, convID).Scan(&ok)
	return ok, err
}

// lockAttachments 對訊息要引用的每個附件取交易層級的共享 advisory lock（trigger
// chat.attachments_referenced_guard 刪除前取同 key 的排他鎖），再確認附件都存在：
// 刪除進行中時等它結束，之後看到已刪除而回 not_found；送出先取得鎖時，刪除等到訊息提交，trigger 看到引用而拒絕。
// 不用 SELECT … FOR KEY SHARE：列鎖需要 UPDATE 權限，而 keel_app 刻意沒有附件表的 UPDATE。
func lockAttachments(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	want := map[uuid.UUID]bool{}
	for _, id := range ids {
		want[id] = true
	}
	// 依 key 排序取鎖，避免多則訊息以不同順序引用同一組附件時死結。
	if _, err := tx.Exec(ctx,
		`SELECT pg_advisory_xact_lock_shared(k) FROM (SELECT DISTINCT hashtextextended(x::text, 0) AS k FROM unnest($1::uuid[]) x) s ORDER BY k`,
		ids); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM chat.attachments WHERE id = ANY($1)`, ids).Scan(&n); err != nil {
		return err
	}
	if n < len(want) {
		return apperr.NotFound("找不到附件")
	}
	return nil
}
