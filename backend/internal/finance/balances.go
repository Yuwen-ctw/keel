package finance

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/finance/accounts"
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

// confirmBalances 在確認時處理事件中未作廢的餘額快照（從資料庫讀，payload 的金額只是預覽）：
//   - 所有快照（一般與扣款）依帳戶 id 排序逐一以 FOR NO KEY UPDATE 鎖住帳戶列，同一帳戶的並行確認因此依序計算，鎖的順序一致也不會死結；
//     不用 FOR UPDATE，因為它與外鍵檢查的 FOR KEY SHARE 衝突：同一交易先插入引用帳戶的明細再確認時，兩個並行交易會互相等待。
//     鎖住後以當下最新的已入帳餘額為原本值，寫入 amount = 原本值 + delta、balance_on = 確認當天、prev_amount = 原本值。
//   - 一般快照鎖住帳戶後，prev_amount 為事件日期（含）以前最新的金額，才不會讀到並行扣款確認前的舊值。
//
// 本事件自己的快照此時尚未入帳，不會被算進原本值。錯誤欄位的索引為快照原本的 position。
func confirmBalances(ctx context.Context, tx pgx.Tx, ev events.Event) error {
	type snapshot struct {
		id, accountID uuid.UUID
		position      int
		delta         *decimal.Decimal
	}
	rows, err := tx.Query(ctx, `SELECT id, account_id, position, delta FROM finance.balance_snapshots
		WHERE event_id=$1 AND voided_at IS NULL ORDER BY account_id, position`, ev.ID)
	if err != nil {
		return err
	}
	snaps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (snapshot, error) {
		var s snapshot
		err := r.Scan(&s.id, &s.accountID, &s.position, &s.delta)
		return s, err
	})
	if err != nil {
		return err
	}
	for _, s := range snaps {
		if s.delta == nil {
			if _, err := tx.Exec(ctx, `SELECT 1 FROM finance.accounts WHERE id=$1 FOR NO KEY UPDATE`, s.accountID); err != nil {
				return err
			}
			prev, err := latestBalance(ctx, tx, s.accountID, ev.OccurredOn)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE finance.balance_snapshots SET prev_amount=$2 WHERE id=$1`, s.id, prev); err != nil {
				return err
			}
			continue
		}
		p := fmt.Sprintf("balances[%d].", s.position)
		var typ, status, name, currency string
		if err := tx.QueryRow(ctx, `SELECT type, status, name, currency FROM finance.accounts WHERE id=$1 FOR NO KEY UPDATE`,
			s.accountID).Scan(&typ, &status, &name, &currency); err != nil {
			return err
		}
		if typ != string(accounts.TypeCash) {
			return apperr.Invalid(p+"delta", "增減只能用於現金帳戶")
		}
		if status != "active" {
			return apperr.Invalid(p+"account_id", "帳戶已關閉")
		}
		prev, err := latestBalance(ctx, tx, s.accountID, "")
		if err != nil {
			return err
		}
		base := decimal.Zero // 沒有快照時以 0 為原本值，prev_amount 寫 NULL
		if prev != nil {
			base = *prev
		}
		amount := base.Add(*s.delta)
		if amount.IsNegative() {
			return apperr.Invalid(p+"delta", fmt.Sprintf("%s 扣款後餘額為 %s（原本 %s），不可為負數",
				name, amountWithCurrency(amount, currency), amountWithCurrency(base, currency)))
		}
		if !inRange(amount) {
			return apperr.Invalid(p+"delta", msgTooLarge)
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.balance_snapshots
			SET amount=$2, balance_on=(clock_timestamp() AT TIME ZONE 'Asia/Taipei')::date, prev_amount=$3 WHERE id=$1`,
			s.id, amount, prev); err != nil {
			return err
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
