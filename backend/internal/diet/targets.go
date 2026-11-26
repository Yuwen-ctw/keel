package diet

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// Target 是單一營養素的每日門檻；Min、Max 各自可選。
type Target struct {
	Nutrient string           `json:"nutrient"`
	Min      *decimal.Decimal `json:"min"`
	Max      *decimal.Decimal `json:"max"`
}

// TargetService 管理營養門檻。
type TargetService struct{ Pool *pgxpool.Pool }

// List 回傳使用者所有門檻，依營養素鍵的固定順序排列。
func (s *TargetService) List(ctx context.Context, uid uuid.UUID) ([]Target, error) {
	out := []Target{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT nutrient, min, max FROM diet.nutrient_targets`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t Target
			if err := rows.Scan(&t.Nutrient, &t.Min, &t.Max); err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	slices.SortFunc(out, func(a, b Target) int {
		return slices.Index(NutrientKeys, a.Nutrient) - slices.Index(NutrientKeys, b.Nutrient)
	})
	return out, err
}

// Set 設定門檻；Min、Max 都是 nil 時刪除該營養素的門檻。
func (s *TargetService) Set(ctx context.Context, uid uuid.UUID, t Target) error {
	return db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return SetTargetTx(ctx, tx, uid, t)
	})
}

// SetTargetTx 是 Set 的交易版。
func SetTargetTx(ctx context.Context, tx pgx.Tx, uid uuid.UUID, t Target) error {
	if !slices.Contains(NutrientKeys, t.Nutrient) {
		return apperr.Invalid("nutrient", "不支援的營養素")
	}
	if t.Min != nil && t.Min.IsNegative() {
		return apperr.Invalid("min", "下限不可為負數")
	}
	if t.Max != nil && t.Max.IsNegative() {
		return apperr.Invalid("max", "上限不可為負數")
	}
	if t.Min != nil && t.Max != nil && t.Min.GreaterThan(*t.Max) {
		return apperr.Invalid("min", "下限不可大於上限")
	}
	if t.Min == nil && t.Max == nil {
		_, err := tx.Exec(ctx, `DELETE FROM diet.nutrient_targets WHERE user_id = $1 AND nutrient = $2`, uid, t.Nutrient)
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO diet.nutrient_targets (user_id, nutrient, min, max) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, nutrient) DO UPDATE SET min = EXCLUDED.min, max = EXCLUDED.max`,
		uid, t.Nutrient, t.Min, t.Max)
	return err
}
