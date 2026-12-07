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

// lookupManySQL 一次為多組（支出分類, 日期）找出適用的規則，回傳有對應的組（i 為輸入順序，從 1 起）：
// 先找分類本身經合併解析後的規則，找不到再找解析後分類的上層分類（同樣經合併解析）。
// 規則上的分類也經過 resolve_category，因此合併前後設定的規則都能對應；
// 同一天有多筆時，直接設在該分類上的規則優先，其次是較新建立的。
// resolve_category 對不存在（或他人）的分類回傳 NULL，此時沒有對應。
const lookupManySQL = `WITH rules AS MATERIALIZED (
		SELECT id, budget_id, expense_category_id, effective_from, created_at,
		       finance.resolve_category(expense_category_id) AS resolved
		FROM finance.budget_rules)
	SELECT k.i, m.budget_id, m.id
	FROM unnest($1::uuid[], $2::text[]::date[]) WITH ORDINALITY AS k(cat, on_date, i)
	CROSS JOIN LATERAL (SELECT finance.resolve_category(k.cat) AS c) r
	LEFT JOIN finance.categories cc ON cc.id = r.c
	CROSS JOIN LATERAL (
		SELECT x.budget_id, x.id
		FROM (VALUES (1, r.c), (2, finance.resolve_category(cc.parent_id))) AS cand(lvl, cid)
		CROSS JOIN LATERAL (
			SELECT rr.budget_id, rr.id FROM rules rr
			WHERE rr.resolved = cand.cid AND rr.effective_from <= k.on_date
			ORDER BY rr.effective_from DESC, (rr.expense_category_id = cand.cid) DESC, rr.created_at DESC, rr.id
			LIMIT 1) x
		ORDER BY cand.lvl
		LIMIT 1) m`

// Key 是一組要查詢的支出分類與日期（YYYY-MM-DD）。
type Key struct {
	CategoryID uuid.UUID
	On         string
}

// Match 是查到的預算與規則。
type Match struct {
	BudgetID, RuleID uuid.UUID
}

// LookupMany 以一次查詢為每一組 Key 找出當天適用的預算（規則同 Lookup），回傳與 keys 等長、依序對應的結果；
// 沒有對應預算的位置為 nil。tx 必須已設定 app.user_id。
func LookupMany(ctx context.Context, tx pgx.Tx, keys []Key) ([]*Match, error) {
	out := make([]*Match, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	cats := make([]uuid.UUID, len(keys))
	days := make([]string, len(keys))
	for i, k := range keys {
		cats[i], days[i] = k.CategoryID, k.On
	}
	rows, err := tx.Query(ctx, lookupManySQL, cats, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i int64
		var m Match
		if err := rows.Scan(&i, &m.BudgetID, &m.RuleID); err != nil {
			return nil, err
		}
		out[i-1] = &m
	}
	return out, rows.Err()
}

// Lookup 找出支出分類在 on 當天適用的預算：先找分類本身（經合併解析）的規則，
// 找不到再找上層分類；都沒有時回傳 nil, nil, nil。tx 必須已設定 app.user_id。
func Lookup(ctx context.Context, tx pgx.Tx, expenseCategoryID uuid.UUID, on string) (budgetID, ruleID *uuid.UUID, err error) {
	ms, err := LookupMany(ctx, tx, []Key{{expenseCategoryID, on}})
	if err != nil || ms[0] == nil {
		return nil, nil, err
	}
	return &ms[0].BudgetID, &ms[0].RuleID, nil
}
