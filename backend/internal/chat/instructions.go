package chat

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

type Instruction struct {
	ID        uuid.UUID `json:"id"`
	Text      string    `json:"text"`
	Status    string    `json:"status"`
	UpdatedAt time.Time `json:"updated_at"`
}

const instCols = `id, text, status, updated_at`

func scanInst(row pgx.Row) (Instruction, error) {
	var i Instruction
	err := row.Scan(&i.ID, &i.Text, &i.Status, &i.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return i, apperr.NotFound("找不到指示")
	}
	return i, err
}

func validInstText(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", apperr.Invalid("text", "指示不得為空")
	}
	if utf8.RuneCountInString(v) > 500 {
		return "", apperr.Invalid("text", "指示長度不得超過 500 字")
	}
	return v, nil
}

func (s *Service) CreateInstruction(ctx context.Context, uid uuid.UUID, text string) (Instruction, error) {
	var out Instruction
	text, err := validInstText(text)
	if err != nil {
		return out, err
	}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM chat.user_instructions WHERE status = 'active'`).Scan(&n); err != nil {
			return err
		}
		if n >= MaxActiveInstructions {
			return apperr.Invalid("text", "啟用中的分析指示最多 50 條")
		}
		var err error
		out, err = scanInst(tx.QueryRow(ctx,
			`INSERT INTO chat.user_instructions (user_id, text) VALUES ($1, $2) RETURNING `+instCols, uid, text))
		return err
	})
	return out, err
}

// MaxActiveInstructions 是啟用中的指示數量上限，也是帶入系統指示的上限。
const MaxActiveInstructions = 50

func (s *Service) ListInstructions(ctx context.Context, uid uuid.UUID, includeArchived bool) ([]Instruction, error) {
	var out []Instruction
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		out, err = listInstructions(ctx, tx, includeArchived)
		return err
	})
	return out, err
}

func listInstructions(ctx context.Context, tx pgx.Tx, includeArchived bool) ([]Instruction, error) {
	rows, err := tx.Query(ctx,
		`SELECT `+instCols+` FROM chat.user_instructions WHERE ($1 OR status = 'active') ORDER BY created_at, id`, includeArchived)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Instruction{}
	for rows.Next() {
		i, err := scanInst(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// GetInstruction 依 ID 取得指示；不存在或屬於其他使用者回 not_found。
func (s *Service) GetInstruction(ctx context.Context, uid, id uuid.UUID) (Instruction, error) {
	var out Instruction
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		out, err = scanInst(tx.QueryRow(ctx, `SELECT `+instCols+` FROM chat.user_instructions WHERE id = $1`, id))
		return err
	})
	return out, err
}

func (s *Service) UpdateInstruction(ctx context.Context, uid, id uuid.UUID, text, status *string) (Instruction, error) {
	var out Instruction
	if text != nil {
		t, err := validInstText(*text)
		if err != nil {
			return out, err
		}
		text = &t
	}
	if status != nil && *status != "active" && *status != "archived" {
		return out, apperr.Invalid("status", "狀態只能是 active 或 archived")
	}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		out, err = scanInst(tx.QueryRow(ctx,
			`UPDATE chat.user_instructions SET text = coalesce($2, text), status = coalesce($3, status), updated_at = now()
			 WHERE id = $1 RETURNING `+instCols, id, text, status))
		return err
	})
	return out, err
}

// ActiveInstructions 回傳目前使用者啟用中的指示（由 RLS 限定使用者），由新到舊最多 MaxActiveInstructions 條。
// 新增時已限制數量；這裡再設上限，避免同時新增等情況讓系統指示無限增長。
func ActiveInstructions(ctx context.Context, tx pgx.Tx) ([]Instruction, error) {
	rows, err := tx.Query(ctx,
		`SELECT `+instCols+` FROM chat.user_instructions WHERE status = 'active' ORDER BY created_at DESC, id DESC LIMIT $1`, MaxActiveInstructions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Instruction{}
	for rows.Next() {
		i, err := scanInst(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}
