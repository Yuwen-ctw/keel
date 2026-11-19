package finance

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/core/events"
)

// ModuleName 是事件 payload 中財務明細的 key。
const ModuleName = "finance"

// Module 把財務明細掛進事件生命週期。
type Module struct{}

var _ events.Module = Module{}

func (Module) Name() string { return ModuleName }

// WriteDraft 驗證明細後整份替換該草稿的明細。
func (Module) WriteDraft(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, kind string, payload json.RawMessage) error {
	l, err := DecodeLines(payload)
	if err != nil {
		return err
	}
	if err := l.Validate(ctx, tx, uid); err != nil {
		return err
	}
	if err := deleteDraftLines(ctx, tx, eventID); err != nil {
		return err
	}
	return l.insert(ctx, tx, uid, eventID)
}

// ReadDraft 回傳事件目前的明細（一律包含所有陣列，空的為 []）。
func (Module) ReadDraft(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (json.RawMessage, error) {
	l, err := readLines(ctx, tx, eventID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(l)
}

// Validate 在確認前重新驗證明細（分類可能已在草稿建立後封存）。
func (Module) Validate(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ev events.Event) error {
	l, err := DecodeLines(ev.Payload[ModuleName])
	if err != nil {
		return err
	}
	return l.Validate(ctx, tx, uid)
}

// OnConfirm 目前沒有額外動作。
func (Module) OnConfirm(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ev events.Event) error {
	return nil
}
