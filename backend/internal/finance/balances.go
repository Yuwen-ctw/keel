package finance

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
)

// latestBalance 回傳帳戶在 onOrBefore（含）以前最新的已入帳餘額快照金額；onOrBefore 為空字串時不限日期。沒有快照回 nil。
// 排序與報表一致：快照日期、確認時間、建立時間，新的在前。
func latestBalance(ctx context.Context, tx pgx.Tx, accountID uuid.UUID, onOrBefore string) (*decimal.Decimal, error) {
	var amt decimal.Decimal
	err := tx.QueryRow(ctx, `
SELECT amount FROM finance.posted_balance_snapshots
WHERE account_id = $1 AND ($2 = '' OR occurred_on <= $2::date)
ORDER BY occurred_on DESC, confirmed_at DESC, created_at DESC
LIMIT 1`, accountID, onOrBefore).Scan(&amt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &amt, nil
}

// clearBalanceReadOnly 清掉輸入中不該由呼叫端提供的唯讀欄位；扣款快照的 Amount 由系統算出，一併歸零。
func clearBalanceReadOnly(b *BalanceInput) {
	b.BalanceOn, b.PrevAmount, b.Before = nil, nil, nil
	if b.Delta != nil {
		b.Amount = decimal.Zero
	}
}

// fillBalancePreview 為草稿事件的餘額快照填入即時的原本餘額；扣款快照的 Amount 改為原本餘額（無則 0）加增減。
func fillBalancePreview(ctx context.Context, tx pgx.Tx, eventID uuid.UUID, bs []BalanceInput) error {
	if len(bs) == 0 {
		return nil
	}
	var status, occurredOn string
	if err := tx.QueryRow(ctx, `SELECT status, to_char(occurred_on, 'YYYY-MM-DD') FROM core.events WHERE id=$1`, eventID).Scan(&status, &occurredOn); err != nil {
		return err
	}
	if status != "draft" {
		return nil
	}
	for i := range bs {
		on := occurredOn
		if bs[i].Delta != nil {
			on = ""
		}
		before, err := latestBalance(ctx, tx, bs[i].AccountID, on)
		if err != nil {
			return err
		}
		bs[i].Before = before
		if bs[i].Delta != nil {
			base := decimal.Zero
			if before != nil {
				base = *before
			}
			bs[i].Amount = base.Add(*bs[i].Delta)
		}
	}
	return nil
}

// checkSnapshotDate 檢查一般餘額快照的日期不可晚於今天（扣款快照以確認當下為準，不受限）。
func checkSnapshotDate(bs []BalanceInput, occurredOn string) error {
	if occurredOn <= clock.TodayTaipei(time.Now()) {
		return nil
	}
	for _, b := range bs {
		if b.Delta == nil {
			return apperr.Invalid("occurred_on", "餘額快照的日期不可晚於今天")
		}
	}
	return nil
}
