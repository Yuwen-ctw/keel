// Package budgetrules 管理預算對應規則：消費類型自某日起扣哪一個預算。
package budgetrules

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

type Rule struct {
	ID                uuid.UUID `json:"id"`
	ExpenseCategoryID uuid.UUID `json:"expense_category_id"`
	BudgetID          uuid.UUID `json:"budget_id"`
	EffectiveFrom     string    `json:"effective_from"` // 2006-01-02
	CreatedAt         time.Time `json:"created_at"`
}

type Service struct{ Pool *pgxpool.Pool }

const cols = `id, expense_category_id, budget_id, to_char(effective_from, 'YYYY-MM-DD'), created_at`

func scan(row pgx.Row) (Rule, error) {
	var r Rule
	err := row.Scan(&r.ID, &r.ExpenseCategoryID, &r.BudgetID, &r.EffectiveFrom, &r.CreatedAt)
	return r, err
}

// checkCategory 確認分類存在（RLS 限定使用者）、類型正確且未封存。
func checkCategory(ctx context.Context, tx pgx.Tx, field string, id uuid.UUID, kind, label string) error {
	var k, status string
	err := tx.QueryRow(ctx, `SELECT kind, status FROM finance.categories WHERE id=$1`, id).Scan(&k, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.Invalid(field, "分類不存在")
	}
	if err != nil {
		return err
	}
	if k != kind {
		return apperr.Invalid(field, "必須是"+label+"分類")
	}
	if status != "active" {
		return apperr.Invalid(field, "分類已封存")
	}
	return nil
}

// Create 新增規則；同一消費類型同一生效日已有規則時回 conflict。
func (s *Service) Create(ctx context.Context, uid, expenseCategoryID, budgetID uuid.UUID, effectiveFrom string) (Rule, error) {
	var out Rule
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		out, err = s.CreateTx(ctx, tx, uid, expenseCategoryID, budgetID, effectiveFrom)
		return err
	})
	return out, err
}

// CreateTx 在呼叫端的交易內新增規則；tx 須已設定 app.user_id。
func (s *Service) CreateTx(ctx context.Context, tx pgx.Tx, uid, expenseCategoryID, budgetID uuid.UUID, effectiveFrom string) (Rule, error) {
	if _, err := time.Parse(time.DateOnly, effectiveFrom); err != nil {
		return Rule{}, apperr.Invalid("effective_from", "日期格式須為 YYYY-MM-DD")
	}
	if err := checkCategory(ctx, tx, "expense_category_id", expenseCategoryID, "expense", "消費類型"); err != nil {
		return Rule{}, err
	}
	if err := checkCategory(ctx, tx, "budget_id", budgetID, "budget", "預算"); err != nil {
		return Rule{}, err
	}
	r, err := scan(tx.QueryRow(ctx,
		`INSERT INTO finance.budget_rules (user_id, expense_category_id, budget_id, effective_from)
		 VALUES ($1,$2,$3,$4) RETURNING `+cols, uid, expenseCategoryID, budgetID, effectiveFrom))
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return Rule{}, apperr.Conflict("此消費類型在同一天已有預算規則")
	}
	if err != nil {
		return Rule{}, err
	}
	return r, nil
}

// List 依消費類型與生效日列出使用者的所有規則。
func (s *Service) List(ctx context.Context, uid uuid.UUID) ([]Rule, error) {
	out := []Rule{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+cols+` FROM finance.budget_rules
			ORDER BY expense_category_id, effective_from, id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// Get 依 ID 取得規則；不存在或屬於其他使用者回 not_found。
func (s *Service) Get(ctx context.Context, uid, id uuid.UUID) (Rule, error) {
	var out Rule
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		r, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM finance.budget_rules WHERE id=$1`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("找不到此預算規則")
		}
		out = r
		return err
	})
	return out, err
}

// lookupSQL 找出解析後分類等於 $1、在 $2 當天已生效的最新規則。
// 規則上的分類也經過 resolve_category，因此合併前後設定的規則都能對應；
// 同一天有多筆時，直接設在該分類上的規則優先，其次是較新建立的。
const lookupSQL = `SELECT budget_id, id FROM finance.budget_rules
	WHERE finance.resolve_category(expense_category_id) = $1 AND effective_from <= $2::date
	ORDER BY effective_from DESC, (expense_category_id = $1) DESC, created_at DESC, id
	LIMIT 1`

// Lookup 找出支出分類在 on 當天適用的預算：先找分類本身（經合併解析）的規則，
// 找不到再找上層分類；都沒有時回傳 nil, nil, nil。tx 必須已設定 app.user_id。
func Lookup(ctx context.Context, tx pgx.Tx, expenseCategoryID uuid.UUID, on string) (budgetID, ruleID *uuid.UUID, err error) {
	// resolve_category 對不存在（或他人）的分類回傳 NULL。
	var c, parent *uuid.UUID
	err = tx.QueryRow(ctx,
		`SELECT r.id, c.parent_id FROM (SELECT finance.resolve_category($1) AS id) r
		 LEFT JOIN finance.categories c ON c.id = r.id`, expenseCategoryID).Scan(&c, &parent)
	if err != nil {
		return nil, nil, err
	}
	if c == nil {
		return nil, nil, nil
	}
	candidates := []uuid.UUID{*c}
	if parent != nil {
		var p uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT finance.resolve_category($1)`, *parent).Scan(&p); err != nil {
			return nil, nil, err
		}
		candidates = append(candidates, p)
	}
	for _, cat := range candidates {
		var b, r uuid.UUID
		err := tx.QueryRow(ctx, lookupSQL, cat, on).Scan(&b, &r)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		return &b, &r, nil
	}
	return nil, nil, nil
}
