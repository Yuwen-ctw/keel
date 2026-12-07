package refs

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// classified 是一個 UUID 的種類；使用者層級種類另帶 ref_no。
type classified struct {
	kind  Kind
	refNo int
}

// classifySQL 以一次 UNION ALL 判斷一批 UUID 屬於哪張資料表。RLS 讓查詢只看得到本人的記錄（與共用的衛福部食品）。
const classifySQL = `
SELECT id, 'c', ref_no FROM finance.categories WHERE id = ANY($1)
UNION ALL SELECT id, 'a', ref_no FROM finance.accounts WHERE id = ANY($1)
UNION ALL SELECT id, 'i', ref_no FROM finance.instruments WHERE id = ANY($1)
UNION ALL SELECT id, 'e', NULL::int FROM core.events WHERE id = ANY($1)
UNION ALL SELECT id, 'x', NULL::int FROM finance.expense_lines WHERE id = ANY($1)
UNION ALL SELECT id, 'x', NULL::int FROM finance.income_lines WHERE id = ANY($1)
UNION ALL SELECT id, 'x', NULL::int FROM finance.budget_entries WHERE id = ANY($1)
UNION ALL SELECT id, 'x', NULL::int FROM finance.transfers WHERE id = ANY($1)
UNION ALL SELECT id, 'x', NULL::int FROM finance.balance_snapshots WHERE id = ANY($1)
UNION ALL SELECT id, 'x', NULL::int FROM finance.investment_trades WHERE id = ANY($1)
UNION ALL SELECT id, 'm', NULL::int FROM diet.meal_entries WHERE id = ANY($1)
UNION ALL SELECT id, 'f', NULL::int FROM diet.foods WHERE id = ANY($1)
UNION ALL SELECT id, 'p', NULL::int FROM chat.attachments WHERE id = ANY($1)`

// classify 回傳 ids 中查得到種類者；查不到的不在結果中。
func classify(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]classified, error) {
	rows, err := tx.Query(ctx, classifySQL, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]classified{}
	for rows.Next() {
		var id uuid.UUID
		var kind string
		var refNo *int
		if err := rows.Scan(&id, &kind, &refNo); err != nil {
			return nil, err
		}
		c := classified{kind: Kind(kind)}
		if refNo != nil {
			c.refNo = *refNo
		}
		out[id] = c
	}
	return out, rows.Err()
}
