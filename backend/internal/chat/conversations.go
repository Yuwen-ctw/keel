// Package chat 管理對話、訊息與使用者自訂分析指示。
package chat

import (
	"context"
	"errors"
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
	Archived     bool      `json:"archived"`
	Model        string    `json:"model"`
	CreatedAt    time.Time `json:"created_at"`
	LastActiveAt time.Time `json:"last_active_at"`
}

type Service struct{ Pool *pgxpool.Pool }

const convCols = `id, title, summary, summary_upto_seq, archived, model, created_at, last_active_at`

func scanConv(row pgx.Row) (Conversation, error) {
	var c Conversation
	err := row.Scan(&c.ID, &c.Title, &c.Summary, &c.SummaryUpto, &c.Archived, &c.Model, &c.CreatedAt, &c.LastActiveAt)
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

func (s *Service) ListConversations(ctx context.Context, uid uuid.UUID, includeArchived bool) ([]Conversation, error) {
	out := []Conversation{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT `+convCols+` FROM chat.conversations WHERE ($1 OR NOT archived) ORDER BY last_active_at DESC, id DESC`, includeArchived)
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

func (s *Service) UpdateConversation(ctx context.Context, uid, id uuid.UUID, title *string, archived *bool, model *string) (Conversation, error) {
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
			`UPDATE chat.conversations SET title = coalesce($2, title), archived = coalesce($3, archived), model = coalesce($4, model)
			 WHERE id = $1 RETURNING `+convCols, id, title, archived, model))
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

// ConversationUsage 回傳對話的累計用量；對話不存在（或不屬於該使用者）回 not_found。
func (s *Service) ConversationUsage(ctx context.Context, uid, id uuid.UUID) (ConversationUsage, error) {
	var out ConversationUsage
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM chat.conversations WHERE id = $1`, id).Scan(&one); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return apperr.NotFound("找不到對話")
			}
			return err
		}
		var err error
		out, err = ConversationUsageOf(ctx, tx, id)
		return err
	})
	return out, err
}
