// Package chat 管理對話、訊息與使用者自訂分析指示。
package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

type Conversation struct {
	ID           uuid.UUID `json:"id"`
	Title        string    `json:"title"`
	Summary      string    `json:"summary"`
	SummaryUpto  int64     `json:"-"` // 摘要已涵蓋到的訊息 seq（含）
	Model        string    `json:"model"`
	CreatedAt    time.Time `json:"created_at"`
	LastActiveAt time.Time `json:"last_active_at"`
}

type Service struct{ Pool *pgxpool.Pool }

const convCols = `id, title, summary, summary_upto_seq, model, created_at, last_active_at`

func scanConv(row pgx.Row) (Conversation, error) {
	var c Conversation
	err := row.Scan(&c.ID, &c.Title, &c.Summary, &c.SummaryUpto, &c.Model, &c.CreatedAt, &c.LastActiveAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, apperr.NotFound("找不到對話")
	}
	return c, err
}

func (s *Service) CreateConversation(ctx context.Context, uid uuid.UUID, model string) (Conversation, error) {
	var out Conversation
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		out, err = scanConv(tx.QueryRow(ctx,
			`INSERT INTO chat.conversations (user_id, model) VALUES ($1, $2) RETURNING `+convCols, uid, model))
		return err
	})
	return out, err
}

// ListConversations 列出使用者全部對話，最近活動的在前。
func (s *Service) ListConversations(ctx context.Context, uid uuid.UUID) ([]Conversation, error) {
	out := []Conversation{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT `+convCols+` FROM chat.conversations ORDER BY last_active_at DESC, id DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			c, err := scanConv(rows)
			if err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Service) GetConversation(ctx context.Context, uid, id uuid.UUID) (Conversation, error) {
	var out Conversation
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		out, err = scanConv(tx.QueryRow(ctx, `SELECT `+convCols+` FROM chat.conversations WHERE id = $1`, id))
		return err
	})
	return out, err
}

func (s *Service) UpdateConversation(ctx context.Context, uid, id uuid.UUID, title *string, model *string) (Conversation, error) {
	var out Conversation
	if title != nil {
		t := strings.TrimSpace(*title)
		if utf8.RuneCountInString(t) > 60 {
			return out, apperr.Invalid("title", "標題長度不得超過 60 字")
		}
		title = &t
	}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		out, err = scanConv(tx.QueryRow(ctx,
			`UPDATE chat.conversations SET title = coalesce($2, title), model = coalesce($3, model)
			 WHERE id = $1 RETURNING `+convCols, id, title, model))
		return err
	})
	return out, err
}

// SetTitleIfEmpty 只在標題仍為空白時寫入（自動標題使用），不覆寫使用者設定的標題。
// 回傳是否已寫入；對話不存在時同樣回 false。
func (s *Service) SetTitleIfEmpty(ctx context.Context, uid, id uuid.UUID, title string) (bool, error) {
	title = strings.TrimSpace(title)
	if title == "" || utf8.RuneCountInString(title) > 60 {
		return false, apperr.Invalid("title", "標題長度須為 1 到 60 字")
	}
	var ok bool
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE chat.conversations SET title = $2 WHERE id = $1 AND title = ''`, id, title)
		ok = tag.RowsAffected() > 0
		return err
	})
	return ok, err
}

// SetSummary 同時保存摘要與它涵蓋到的訊息 seq（uptoSeq）。
// 涵蓋範圍只能前進：uptoSeq 不大於目前值時回 conflict（例如兩次濃縮同時進行），不覆寫較新的摘要。
func (s *Service) SetSummary(ctx context.Context, uid, id uuid.UUID, summary string, uptoSeq int64) error {
	return db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE chat.conversations SET summary = $2, summary_upto_seq = $3 WHERE id = $1 AND summary_upto_seq < $3`,
			id, summary, uptoSeq)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			return nil
		}
		var one int
		err = tx.QueryRow(ctx, `SELECT 1 FROM chat.conversations WHERE id = $1`, id).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("找不到對話")
		}
		if err != nil {
			return err
		}
		return apperr.Conflict("摘要已涵蓋到更新的訊息")
	})
}

// SetConversationModel 在呼叫端的 RLS 交易內寫入對話目前使用的模型（與儲存使用者訊息同一個交易，在呼叫模型之前寫入）。
func SetConversationModel(ctx context.Context, tx pgx.Tx, convID uuid.UUID, model string) error {
	tag, err := tx.Exec(ctx, `UPDATE chat.conversations SET model = $2 WHERE id = $1`, convID, model)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound("找不到對話")
	}
	return nil
}

// ConversationStats 是對話資訊：訊息數（使用者與 AI 合計）、累計 token 與各模型明細。
type ConversationStats struct {
	Messages int64        `json:"messages"`
	Tokens   int64        `json:"tokens"`
	ByModel  []ModelUsage `json:"by_model"`
}

// ConversationStats 回傳對話資訊；對話不存在（或不屬於該使用者）回 not_found。
func (s *Service) ConversationStats(ctx context.Context, uid, id uuid.UUID) (ConversationStats, error) {
	var out ConversationStats
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM chat.conversations WHERE id = $1`, id).Scan(&one); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return apperr.NotFound("找不到對話")
			}
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM chat.messages WHERE conversation_id = $1`, id).Scan(&out.Messages); err != nil {
			return err
		}
		cu, err := ConversationUsageOf(ctx, tx, id)
		if err != nil {
			return err
		}
		out.Tokens, out.ByModel = cu.Tokens, cu.ByModel
		return nil
	})
	return out, err
}

// DeleteConversation 刪除對話與其所有訊息；對話還有未處理的草稿時回 conflict，不刪除任何東西。
// 事件（含 finance）與用量不在刪除範圍：用量列的對話與訊息 ID 由外鍵清為 NULL，每日 token 上限照常計入。
// 工具建立草稿時不鎖對話列，計數之後並行的回覆仍可能新增草稿；前端在回覆串流中不允許刪除來避免這種情況。
// 草稿本身永不刪除，即使對話已刪，仍留在待審清單中可確認或捨棄。
func (s *Service) DeleteConversation(ctx context.Context, uid, id uuid.UUID) error {
	return db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		// 鎖住對話列：AppendMessage 同樣先鎖對話列，同一對話的新訊息須等刪除結束。
		var locked uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id FROM chat.conversations WHERE id = $1 FOR UPDATE`, id).Scan(&locked)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("找不到對話")
		}
		if err != nil {
			return err
		}
		// 草稿以訊息的 event_ids 或事件的 source_ref（訊息 ID 文字）連結到對話；同一筆兩種都連到時只算一次。
		var drafts int64
		err = tx.QueryRow(ctx,
			`SELECT count(*) FROM (
				SELECT e.id FROM core.events e
				JOIN chat.messages m ON e.id = ANY (m.event_ids)
				WHERE m.conversation_id = $1 AND e.status = 'draft'
				UNION
				SELECT e.id FROM core.events e
				JOIN chat.messages m ON e.source_type = 'chat' AND e.source_ref = m.id::text
				WHERE m.conversation_id = $1 AND e.status = 'draft'
			) d`, id).Scan(&drafts)
		if err != nil {
			return err
		}
		if drafts > 0 {
			return apperr.Conflict(fmt.Sprintf("這個對話還有 %d 筆草稿，請先確認或捨棄", drafts))
		}
		if _, err := tx.Exec(ctx, `DELETE FROM chat.messages WHERE conversation_id = $1`, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM chat.conversations WHERE id = $1`, id)
		return err
	})
}
