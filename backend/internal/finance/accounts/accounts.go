// Package accounts 管理帳戶（現金、證券、估值資產、貸款、信用卡）。
package accounts

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

type Type string

const (
	TypeCash        Type = "cash"
	TypeBrokerage   Type = "brokerage"
	TypeValuedAsset Type = "valued_asset"
	TypeLoan        Type = "loan"
	TypeCreditCard  Type = "credit_card"
)

func (t Type) valid() bool {
	switch t {
	case TypeCash, TypeBrokerage, TypeValuedAsset, TypeLoan, TypeCreditCard:
		return true
	}
	return false
}

// IsLiability 回傳此類型是否為負債。
func (t Type) IsLiability() bool { return t == TypeLoan || t == TypeCreditCard }

const (
	BasketHoldings = "holdings"
	BasketAccount  = "account"
)

type Account struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Institution string    `json:"institution"`
	Type        Type      `json:"type"`
	Currency    string    `json:"currency"`              // TWD|USD
	Status      string    `json:"status"`                // active|closed
	BasketMode  *string   `json:"basket_mode,omitempty"` // brokerage only: holdings|account
}

type Service struct{ Pool *pgxpool.Pool }

const cols = `id, name, institution, type, currency, status, basket_mode`

func scan(row pgx.Row) (Account, error) {
	var a Account
	err := row.Scan(&a.ID, &a.Name, &a.Institution, &a.Type, &a.Currency, &a.Status, &a.BasketMode)
	return a, err
}

func validText(field, v string, required bool) (string, error) {
	v = strings.TrimSpace(v)
	if required && v == "" {
		return "", apperr.Invalid(field, "名稱不得為空")
	}
	if utf8.RuneCountInString(v) > 50 {
		return "", apperr.Invalid(field, "長度不得超過 50 字")
	}
	return v, nil
}

func mapErr(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return apperr.Conflict("已有相同名稱的帳戶")
	}
	return err
}

func (s *Service) Create(ctx context.Context, uid uuid.UUID, in Account) (Account, error) {
	var out Account
	name, err := validText("name", in.Name, true)
	if err != nil {
		return out, err
	}
	inst, err := validText("institution", in.Institution, false)
	if err != nil {
		return out, err
	}
	if !in.Type.valid() {
		return out, apperr.Invalid("type", "帳戶類型不正確")
	}
	if in.Currency != "TWD" && in.Currency != "USD" {
		return out, apperr.Invalid("currency", "幣別只能是 TWD 或 USD")
	}
	if in.Type == TypeBrokerage {
		if in.BasketMode == nil || (*in.BasketMode != BasketHoldings && *in.BasketMode != BasketAccount) {
			return out, apperr.Invalid("basket_mode", "證券帳戶的 basket_mode 必須是 holdings 或 account")
		}
	} else if in.BasketMode != nil {
		return out, apperr.Invalid("basket_mode", "只有證券帳戶可以設定 basket_mode")
	}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		a, err := scan(tx.QueryRow(ctx,
			`INSERT INTO finance.accounts (user_id, name, institution, type, currency, basket_mode) VALUES ($1,$2,$3,$4,$5,$6) RETURNING `+cols,
			uid, name, inst, in.Type, in.Currency, in.BasketMode))
		if err != nil {
			return mapErr(err)
		}
		out = a
		return nil
	})
	return out, err
}

func (s *Service) List(ctx context.Context, uid uuid.UUID) ([]Account, error) {
	out := []Account{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+cols+` FROM finance.accounts ORDER BY `+OrderSQL("finance.accounts"))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

// Get 依 ID 取得帳戶；不存在或屬於其他使用者回 not_found。
func (s *Service) Get(ctx context.Context, uid, id uuid.UUID) (Account, error) {
	var out Account
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		a, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM finance.accounts WHERE id=$1`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("找不到此帳戶")
		}
		out = a
		return err
	})
	return out, err
}

// Update 只能修改名稱、機構與狀態；類型與幣別建立後不可變更。
func (s *Service) Update(ctx context.Context, uid, id uuid.UUID, name, institution *string, status *string) (Account, error) {
	var out Account
	var n, inst, st *string
	if name != nil {
		v, err := validText("name", *name, true)
		if err != nil {
			return out, err
		}
		n = &v
	}
	if institution != nil {
		v, err := validText("institution", *institution, false)
		if err != nil {
			return out, err
		}
		inst = &v
	}
	if status != nil {
		if *status != "active" && *status != "closed" {
			return out, apperr.Invalid("status", "status 只能是 active 或 closed")
		}
		st = status
	}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		a, err := scan(tx.QueryRow(ctx,
			`UPDATE finance.accounts SET name=COALESCE($2,name), institution=COALESCE($3,institution), status=COALESCE($4,status)
			 WHERE id=$1 RETURNING `+cols, id, n, inst, st))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("找不到此帳戶")
		}
		if err != nil {
			return mapErr(err)
		}
		out = a
		return nil
	})
	return out, err
}

// OrderSQL 回傳帳戶的標準排序片段（類型固定順序、再依自訂順序），alias 為資料表別名或名稱，供各查詢的 ORDER BY 共用。
func OrderSQL(alias string) string {
	return "array_position(ARRAY['cash','brokerage','valued_asset','loan','credit_card'], " + alias + ".type), " +
		alias + ".sort_order, " + alias + ".id"
}

// Reorder 依 ids 的順序重寫同類型帳戶（含已封存）的 sort_order。
// ids 必須恰好是該類型的全部帳戶（不多、不少、不重複），否則回 conflict（例如其他裝置剛新增了帳戶）。
// 只改非鍵欄位，用 FOR NO KEY UPDATE 並依 id 固定鎖定順序，不擋住外鍵檢查的 KEY SHARE。
func (s *Service) Reorder(ctx context.Context, uid uuid.UUID, typ Type, ids []uuid.UUID) error {
	if !typ.valid() {
		return apperr.Invalid("type", "帳戶類型不正確")
	}
	conflict := apperr.Conflict("帳戶已在其他地方變更，請重新整理")
	return db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM finance.accounts
			WHERE type = $1 ORDER BY id FOR NO KEY UPDATE`, typ)
		if err != nil {
			return err
		}
		current := map[uuid.UUID]bool{}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			current[id] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(ids) != len(current) {
			return conflict
		}
		seen := make(map[uuid.UUID]bool, len(ids))
		for _, id := range ids {
			if !current[id] || seen[id] {
				return conflict
			}
			seen[id] = true
		}
		_, err = tx.Exec(ctx, `UPDATE finance.accounts a SET sort_order = o.n
			FROM unnest($1::uuid[]) WITH ORDINALITY AS o(id, n)
			WHERE a.id = o.id`, ids)
		return err
	})
}
