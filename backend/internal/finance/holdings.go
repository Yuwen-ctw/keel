package finance

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
)

// 持股不得在任何日期為負：同一證券帳戶、同一標的的交易依日期排序累加，任何一點都不得小於 0。

const msgOversold = "賣出股數超過持有股數"

type holdingKey struct{ account, instrument uuid.UUID }

// holdingStep 是持股累加中的一筆交易；idx 為本事件交易的索引，已入帳交易為 -1。
type holdingStep struct {
	on  string // YYYY-MM-DD
	qty decimal.Decimal
	idx int
}

// lockHoldingAccounts 依 id 排序鎖住相關的證券帳戶，讓影響同一帳戶持股的確認依序執行
// （後確認者在 READ COMMITTED 下會讀到先確認者已入帳的交易）。FOR NO KEY UPDATE 不會擋住只引用帳戶的寫入。
func lockHoldingAccounts(ctx context.Context, tx pgx.Tx, keys []holdingKey) error {
	ids := make([]uuid.UUID, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, k.account)
	}
	slices.SortFunc(ids, func(x, y uuid.UUID) int { return bytes.Compare(x[:], y[:]) })
	for _, id := range slices.Compact(ids) {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM finance.accounts WHERE id = $1 FOR NO KEY UPDATE`, id); err != nil {
			return err
		}
	}
	return nil
}

// postedSteps 讀取某個 (帳戶, 標的) 已入帳的交易，依 (日期, 確認時間, 事件內順序) 排序。
func postedSteps(ctx context.Context, tx pgx.Tx, k holdingKey) ([]holdingStep, error) {
	rows, err := tx.Query(ctx,
		`SELECT to_char(occurred_on, 'YYYY-MM-DD'), quantity FROM finance.posted_investment_trades
		 WHERE account_id = $1 AND instrument_id = $2
		 ORDER BY occurred_on, confirmed_at, event_id, position, id`, k.account, k.instrument)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (holdingStep, error) {
		s := holdingStep{idx: -1}
		return s, r.Scan(&s.on, &s.qty)
	})
}

// firstOversold 合併已入帳交易與本事件交易（同一天已入帳在前、本事件依輸入順序）後累加，
// 回傳持股第一次小於 0 之前最後一筆本事件交易的索引；都沒有時回傳 fallback。ok 為 false 表示持股從未為負。
func firstOversold(posted, own []holdingStep, fallback int) (idx int, ok bool) {
	var held decimal.Decimal
	last := fallback
	i, j := 0, 0
	for i < len(posted) || j < len(own) {
		var s holdingStep
		if j >= len(own) || (i < len(posted) && posted[i].on <= own[j].on) {
			s, i = posted[i], i+1
		} else {
			s, j = own[j], j+1
			last = s.idx
		}
		held = held.Add(s.qty)
		if held.IsNegative() {
			return last, true
		}
	}
	return 0, false
}

// checkTradeHoldings 在確認事件時核對本事件的交易（日期為事件的 occurredOn）加上已入帳交易後，持股不得為負。
func checkTradeHoldings(ctx context.Context, tx pgx.Tx, trades []TradeInput, occurredOn string) error {
	if len(trades) == 0 {
		return nil
	}
	own := map[holdingKey][]holdingStep{}
	var keys []holdingKey
	for i, t := range trades {
		k := holdingKey{t.AccountID, t.InstrumentID}
		if _, seen := own[k]; !seen {
			keys = append(keys, k)
		}
		own[k] = append(own[k], holdingStep{on: occurredOn, qty: t.Quantity, idx: i})
	}
	if err := lockHoldingAccounts(ctx, tx, keys); err != nil {
		return err
	}
	for _, k := range keys {
		posted, err := postedSteps(ctx, tx, k)
		if err != nil {
			return err
		}
		if idx, bad := firstOversold(posted, own[k], own[k][0].idx); bad {
			return apperr.Invalid(fmt.Sprintf("trades[%d].quantity", idx), msgOversold)
		}
	}
	return nil
}

// checkPostedHoldings 在修改提案套用後，以已入帳交易重新核對受影響的 (帳戶, 標的)；field 為對應修改項目的欄位路徑。
func checkPostedHoldings(ctx context.Context, tx pgx.Tx, keys []holdingKey, fields map[holdingKey]string) error {
	if err := lockHoldingAccounts(ctx, tx, keys); err != nil {
		return err
	}
	for _, k := range keys {
		posted, err := postedSteps(ctx, tx, k)
		if err != nil {
			return err
		}
		if _, bad := firstOversold(posted, nil, -1); bad {
			return apperr.Invalid(fields[k], msgOversold)
		}
	}
	return nil
}
