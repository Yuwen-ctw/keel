package reports

import (
	"context"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// HistoryAccount 是歷史頁頂端的帳戶摘要；Balance 與 AsOf 取自最新一筆已入帳快照，沒有快照時為 nil。
type HistoryAccount struct {
	ID       uuid.UUID        `json:"id"`
	Name     string           `json:"name"`
	Type     string           `json:"type"`
	Currency string           `json:"currency"`
	Balance  *decimal.Decimal `json:"balance"`
	AsOf     *string          `json:"as_of"`
}

// SnapshotExpense 是扣款快照所對應支出的摘要。
type SnapshotExpense struct {
	Merchant   string `json:"merchant"`
	Item       string `json:"item"`
	OccurredOn string `json:"occurred_on"`
}

// SnapshotItem 是一筆已入帳快照；Change 為與前一筆（較舊）快照的差額，Delta 與 Expense 僅扣款快照有值。
type SnapshotItem struct {
	ID      uuid.UUID        `json:"id"`
	EventID uuid.UUID        `json:"event_id"`
	Date    string           `json:"date"`
	Amount  decimal.Decimal  `json:"amount"`
	Delta   *decimal.Decimal `json:"delta"`
	Change  *decimal.Decimal `json:"change"`
	Source  string           `json:"source"`
	Note    string           `json:"note"`
	Expense *SnapshotExpense `json:"expense"`
}

// AccountSnapshotsResult 是帳戶快照歷史的一頁；Next 為下一頁的游標（本頁最後一筆的 ID）。
type AccountSnapshotsResult struct {
	Account   HistoryAccount `json:"account"`
	Snapshots []SnapshotItem `json:"snapshots"`
	Next      *string        `json:"next"`
}

// TransferItem 是證券帳戶（帳戶模式）的一筆轉移；Amount 為此帳戶角度，投入為正、提出為負。
type TransferItem struct {
	ID               uuid.UUID       `json:"id"`
	EventID          uuid.UUID       `json:"event_id"`
	Date             string          `json:"date"`
	Amount           decimal.Decimal `json:"amount"`
	CounterpartyName string          `json:"counterparty_name"`
	Note             string          `json:"note"`
}

// AccountTransfersResult 是證券帳戶轉移的一頁。
type AccountTransfersResult struct {
	Transfers []TransferItem `json:"transfers"`
	Next      *string        `json:"next"`
}

const (
	defaultHistoryLimit = 50
	maxHistoryLimit     = 200
)

func historyLimit(limit int) (int, error) {
	if limit == 0 {
		return defaultHistoryLimit, nil
	}
	if limit < 0 || limit > maxHistoryLimit {
		return 0, apperr.Invalid("limit", "invalid limit：必須是 1 到 "+strconv.Itoa(maxHistoryLimit)+" 的整數")
	}
	return limit, nil
}

func historyCursor(before string) (*uuid.UUID, error) {
	if before == "" {
		return nil, nil
	}
	id, err := uuid.Parse(before)
	if err != nil {
		return nil, apperr.Invalid("before", "invalid before")
	}
	return &id, nil
}

// historyAccount 讀取帳戶；不存在、不屬於使用者，或模式不符（snapshots 排除持股模式的證券帳戶、
// transfers 只接受帳戶模式的證券帳戶）都回找不到。
func historyAccount(ctx context.Context, tx pgx.Tx, accountID uuid.UUID, transfers bool) (HistoryAccount, error) {
	var a HistoryAccount
	var mode *string
	err := tx.QueryRow(ctx, `SELECT id, name, type, currency, basket_mode FROM finance.accounts WHERE id = $1`, accountID).
		Scan(&a.ID, &a.Name, &a.Type, &a.Currency, &mode)
	if err == pgx.ErrNoRows {
		return a, apperr.NotFound("找不到此帳戶")
	}
	if err != nil {
		return a, err
	}
	brokerage := a.Type == string(accounts.TypeBrokerage)
	accountBasket := brokerage && mode != nil && *mode == accounts.BasketAccount
	if (transfers && !accountBasket) || (!transfers && brokerage && !accountBasket) {
		return a, apperr.NotFound("找不到此帳戶")
	}
	return a, nil
}

// AccountSnapshots 回傳帳戶已入帳快照，由新到舊（生效日、確認時間、建立時間遞減）。
// Change 以整個帳戶的排序計算，所以分頁後差額仍正確；before 為上一頁最後一筆的 ID。
func (s *Service) AccountSnapshots(ctx context.Context, uid, accountID uuid.UUID, limit int, before string) (AccountSnapshotsResult, error) {
	lim, err := historyLimit(limit)
	if err != nil {
		return AccountSnapshotsResult{}, err
	}
	cursor, err := historyCursor(before)
	if err != nil {
		return AccountSnapshotsResult{}, err
	}
	out := AccountSnapshotsResult{Snapshots: []SnapshotItem{}}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		acct, err := historyAccount(ctx, tx, accountID, false)
		if err != nil {
			return err
		}
		out.Account = acct
		if cursor != nil {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM finance.posted_balance_snapshots WHERE id = $1 AND account_id = $2)`,
				*cursor, accountID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return apperr.Invalid("before", "invalid before")
			}
		}
		var bal decimal.Decimal
		var asOf string
		err = tx.QueryRow(ctx, `
SELECT amount, to_char(occurred_on, 'YYYY-MM-DD') FROM finance.posted_balance_snapshots
WHERE account_id = $1 ORDER BY occurred_on DESC, confirmed_at DESC, created_at DESC, id DESC LIMIT 1`, accountID).Scan(&bal, &asOf)
		if err != nil && err != pgx.ErrNoRows {
			return err
		}
		if err == nil {
			out.Account.Balance, out.Account.AsOf = &bal, &asOf
		}
		rows, err := tx.Query(ctx, `
WITH ranked AS (
  SELECT s.id, s.event_id, s.occurred_on, s.amount, s.delta,
         s.amount - lead(s.amount) OVER w AS change,
         row_number() OVER w AS rn
  FROM finance.posted_balance_snapshots s
  WHERE s.account_id = $1
  WINDOW w AS (ORDER BY s.occurred_on DESC, s.confirmed_at DESC, s.created_at DESC, s.id DESC)
)
SELECT r.id, r.event_id, to_char(r.occurred_on, 'YYYY-MM-DD'), r.amount, r.delta, r.change,
       coalesce(ev.source_type, ''), coalesce(ev.note, ''),
       x.id IS NOT NULL, coalesce(x.merchant, ''), coalesce(x.item, ''), to_char(ev.occurred_on, 'YYYY-MM-DD')
FROM ranked r
JOIN core.events ev ON ev.id = r.event_id
LEFT JOIN LATERAL (
  SELECT id, merchant, item FROM finance.posted_expense_lines
  WHERE event_id = r.event_id AND r.delta IS NOT NULL ORDER BY position, id LIMIT 1
) x ON true
WHERE r.rn > coalesce((SELECT rn FROM ranked WHERE id = $2), 0)
ORDER BY r.rn
LIMIT $3`, accountID, cursor, lim+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it SnapshotItem
			var hasExp bool
			var exp SnapshotExpense
			if err := rows.Scan(&it.ID, &it.EventID, &it.Date, &it.Amount, &it.Delta, &it.Change, &it.Source, &it.Note,
				&hasExp, &exp.Merchant, &exp.Item, &exp.OccurredOn); err != nil {
				return err
			}
			if hasExp {
				it.Expense = &exp
			}
			out.Snapshots = append(out.Snapshots, it)
		}
		return rows.Err()
	})
	if err != nil {
		return AccountSnapshotsResult{}, err
	}
	if len(out.Snapshots) > lim {
		out.Snapshots = out.Snapshots[:lim]
		next := out.Snapshots[lim-1].ID.String()
		out.Next = &next
	}
	return out, nil
}

// AccountTransfers 回傳帳戶模式證券帳戶的已入帳轉移，由新到舊；before 為上一頁最後一筆的 ID。
func (s *Service) AccountTransfers(ctx context.Context, uid, accountID uuid.UUID, limit int, before string) (AccountTransfersResult, error) {
	lim, err := historyLimit(limit)
	if err != nil {
		return AccountTransfersResult{}, err
	}
	cursor, err := historyCursor(before)
	if err != nil {
		return AccountTransfersResult{}, err
	}
	out := AccountTransfersResult{Transfers: []TransferItem{}}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if _, err := historyAccount(ctx, tx, accountID, true); err != nil {
			return err
		}
		if cursor != nil {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM finance.posted_transfers WHERE id = $1 AND (from_account_id = $2 OR to_account_id = $2))`,
				*cursor, accountID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return apperr.Invalid("before", "invalid before")
			}
		}
		rows, err := tx.Query(ctx, `
WITH ranked AS (
  SELECT t.id, t.event_id, t.occurred_on, t.note,
         CASE WHEN t.to_account_id = $1 THEN t.amount_to ELSE -t.amount_from END AS amount,
         CASE WHEN t.to_account_id = $1 THEN t.from_account_id ELSE t.to_account_id END AS other_id,
         row_number() OVER (ORDER BY t.occurred_on DESC, t.confirmed_at DESC, t.created_at DESC, t.id DESC) AS rn
  FROM finance.posted_transfers t
  WHERE t.from_account_id = $1 OR t.to_account_id = $1
)
SELECT r.id, r.event_id, to_char(r.occurred_on, 'YYYY-MM-DD'), r.amount, coalesce(a.name, ''), r.note
FROM ranked r
LEFT JOIN finance.accounts a ON a.id = r.other_id
WHERE r.rn > coalesce((SELECT rn FROM ranked WHERE id = $2), 0)
ORDER BY r.rn
LIMIT $3`, accountID, cursor, lim+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it TransferItem
			if err := rows.Scan(&it.ID, &it.EventID, &it.Date, &it.Amount, &it.CounterpartyName, &it.Note); err != nil {
				return err
			}
			out.Transfers = append(out.Transfers, it)
		}
		return rows.Err()
	})
	if err != nil {
		return AccountTransfersResult{}, err
	}
	if len(out.Transfers) > lim {
		out.Transfers = out.Transfers[:lim]
		next := out.Transfers[lim-1].ID.String()
		out.Next = &next
	}
	return out, nil
}
