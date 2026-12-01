package settingsdraft

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/budgetrules"
)

// OpBefore 是 op 套用前的值；鍵存在且值為 nil 代表原本沒有。
// nutrient_target_set：鍵 "min"、"max"；budget_rule_create：鍵 "budget_id"。
type OpBefore map[string]*string

// targetBefore 回傳營養素目前的下限與上限。
func targetBefore(ctx context.Context, tx pgx.Tx, nutrient string) (OpBefore, error) {
	var lo, hi *decimal.Decimal
	err := tx.QueryRow(ctx, `SELECT min, max FROM diet.nutrient_targets WHERE nutrient = $1`, nutrient).Scan(&lo, &hi)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	str := func(d *decimal.Decimal) *string {
		if d == nil {
			return nil
		}
		s := d.String()
		return &s
	}
	return OpBefore{"min": str(lo), "max": str(hi)}, nil
}

// ruleBefore 回傳支出分類在 effectiveFrom 當天原本扣款的預算（含上層分類繼承的規則）；
// 回傳的 ID 供呼叫端把預算名稱放進 names，沒有規則時為 nil。
func ruleBefore(ctx context.Context, tx pgx.Tx, expenseCategoryID uuid.UUID, effectiveFrom string) (OpBefore, *uuid.UUID, error) {
	budgetID, _, err := budgetrules.Lookup(ctx, tx, expenseCategoryID, effectiveFrom)
	if err != nil {
		return nil, nil, err
	}
	if budgetID == nil {
		return OpBefore{"budget_id": nil}, nil, nil
	}
	s := budgetID.String()
	return OpBefore{"budget_id": &s}, budgetID, nil
}

// opBefore 計算單一 op 套用前的值；不是營養門檻或預算規則時回傳 nil。
// 預算規則的消費類型是 ref:（同草稿新建的分類）時，由 refCategory 給出要查規則的分類（沒有時原本值為 null）：
// 確認時是新建後的分類本身，草稿時是它的上層分類（分類最多兩層，新分類只會繼承上層的規則）。
// ID 或日期格式不正確時原本值為 null，不查詢，格式錯誤由套用時回報。budgetName 用來記下原本預算的名稱。
func opBefore(ctx context.Context, tx pgx.Tx, o Op, refCategory func(ref string) (uuid.UUID, bool), budgetName func(uuid.UUID) error) (OpBefore, error) {
	switch o.Op {
	case "nutrient_target_set":
		return targetBefore(ctx, tx, o.Nutrient)
	case "budget_rule_create":
		none := OpBefore{"budget_id": nil}
		if _, err := time.Parse(time.DateOnly, o.EffectiveFrom); err != nil {
			return none, nil
		}
		var id uuid.UUID
		if ref, ok := strings.CutPrefix(o.ExpenseCategoryID, refPrefix); ok {
			if id, ok = refCategory(ref); !ok {
				return none, nil
			}
		} else {
			var err error
			if id, err = uuid.Parse(o.ExpenseCategoryID); err != nil {
				return none, nil
			}
		}
		b, budgetID, err := ruleBefore(ctx, tx, id, o.EffectiveFrom)
		if err != nil || budgetID == nil {
			return b, err
		}
		return b, budgetName(*budgetID)
	}
	return nil, nil
}
