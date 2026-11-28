package tfda

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

// SyncResult 是一次同步的異動筆數。
type SyncResult struct{ Added, Updated, Archived int }

// existing 是資料庫裡一筆共用食品（user_id 為空）的現況。
type existing struct {
	food   Food
	status string
}

// Sync 把 foods 同步到 diet.foods 的共用列（user_id 為空、source 為 tfda）：
// 新的 INSERT；內容或狀態不同的 UPDATE（被停用的重新出現會恢復為 active）；
// 資料集不再有的停用（status 改 archived，列保留以免飲食紀錄的參照失效）。
// 內容相同的列完全不寫入，因此重複執行是冪等的。
// 須由能讀寫共用列的角色（keel_owner）在交易內呼叫，且不得設定 app.user_id。
func Sync(ctx context.Context, tx pgx.Tx, foods []Food) (SyncResult, error) {
	var res SyncResult

	rows, err := tx.Query(ctx, `
		SELECT external_id, name, aliases, category, description, status,
		       energy::text, protein::text, fat::text, saturated_fat::text, trans_fat::text,
		       carbohydrate::text, sugar::text, sodium::text, fiber::text
		FROM diet.foods WHERE user_id IS NULL`)
	if err != nil {
		return res, fmt.Errorf("讀取現有衛福部食品失敗：%w", err)
	}
	current := map[string]existing{}
	for rows.Next() {
		var e existing
		var n [9]string
		if err := rows.Scan(&e.food.ExternalID, &e.food.Name, &e.food.Aliases, &e.food.Category, &e.food.Description,
			&e.status, &n[0], &n[1], &n[2], &n[3], &n[4], &n[5], &n[6], &n[7], &n[8]); err != nil {
			rows.Close()
			return res, fmt.Errorf("讀取現有衛福部食品失敗：%w", err)
		}
		vals, err := parseDecimals(n)
		if err != nil {
			rows.Close()
			return res, err
		}
		setNutrients(&e.food, vals)
		current[e.food.ExternalID] = e
	}
	if err := rows.Err(); err != nil {
		return res, fmt.Errorf("讀取現有衛福部食品失敗：%w", err)
	}

	const insertSQL = `
		INSERT INTO diet.foods (user_id, kind, source, external_id, name, aliases, category, description,
			base_amount, base_unit, energy, protein, fat, saturated_fat, trans_fat, carbohydrate, sugar, sodium, fiber)
		VALUES (NULL, 'food', 'tfda', $1, $2, $3, $4, $5, 100, 'g', $6, $7, $8, $9, $10, $11, $12, $13, $14)`
	const updateSQL = `
		UPDATE diet.foods SET name = $2, aliases = $3, category = $4, description = $5,
			energy = $6, protein = $7, fat = $8, saturated_fat = $9, trans_fat = $10,
			carbohydrate = $11, sugar = $12, sodium = $13, fiber = $14,
			status = 'active', updated_at = now()
		WHERE user_id IS NULL AND external_id = $1`
	const archiveSQL = `
		UPDATE diet.foods SET status = 'archived', updated_at = now()
		WHERE user_id IS NULL AND external_id = $1`

	batch := &pgx.Batch{}
	seen := make(map[string]bool, len(foods))
	for _, f := range foods {
		if f.ExternalID == "" {
			return res, fmt.Errorf("食品「%s」的整合編號為空", f.Name)
		}
		if seen[f.ExternalID] {
			return res, fmt.Errorf("整合編號重複：%s", f.ExternalID)
		}
		seen[f.ExternalID] = true
	}
	for _, f := range foods {
		args := []any{f.ExternalID, f.Name, f.Aliases, f.Category, f.Description}
		for _, v := range nutrientValues(f) {
			args = append(args, v)
		}
		cur, ok := current[f.ExternalID]
		switch {
		case !ok:
			batch.Queue(insertSQL, args...)
			res.Added++
		case cur.status != "active" || !sameContent(cur.food, f):
			batch.Queue(updateSQL, args...)
			res.Updated++
		}
	}
	for id, cur := range current {
		if !seen[id] && cur.status == "active" {
			batch.Queue(archiveSQL, id)
			res.Archived++
		}
	}

	if batch.Len() == 0 {
		return res, nil
	}
	br := tx.SendBatch(ctx, batch)
	for i := 0; i < batch.Len(); i++ {
		if _, err := br.Exec(); err != nil {
			br.Close()
			return SyncResult{}, fmt.Errorf("寫入衛福部食品失敗：%w", err)
		}
	}
	if err := br.Close(); err != nil {
		return SyncResult{}, fmt.Errorf("寫入衛福部食品失敗：%w", err)
	}
	return res, nil
}

func nutrientValues(f Food) [9]decimal.Decimal {
	n := f.Nutrients
	return [9]decimal.Decimal{n.Energy, n.Protein, n.Fat, n.SaturatedFat, n.TransFat, n.Carbohydrate, n.Sugar, n.Sodium, n.Fiber}
}

func setNutrients(f *Food, v [9]decimal.Decimal) {
	n := &f.Nutrients
	n.Energy, n.Protein, n.Fat, n.SaturatedFat, n.TransFat = v[0], v[1], v[2], v[3], v[4]
	n.Carbohydrate, n.Sugar, n.Sodium, n.Fiber = v[5], v[6], v[7], v[8]
}

func parseDecimals(s [9]string) ([9]decimal.Decimal, error) {
	var out [9]decimal.Decimal
	for i, raw := range s {
		d, err := decimal.NewFromString(raw)
		if err != nil {
			return out, fmt.Errorf("解析現有營養素失敗：%w", err)
		}
		out[i] = d
	}
	return out, nil
}

// sameContent 比較同步會寫入的欄位；數值以十進位相等判斷，不受尾端零影響。
func sameContent(a, b Food) bool {
	if a.Name != b.Name || a.Aliases != b.Aliases || a.Category != b.Category || a.Description != b.Description {
		return false
	}
	av, bv := nutrientValues(a), nutrientValues(b)
	for i := range av {
		if !av[i].Equal(bv[i]) {
			return false
		}
	}
	return true
}
