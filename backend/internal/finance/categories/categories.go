// Package categories 管理消費類型、預算、收入類型與標籤。
package categories

import (
	"context"
	"encoding/json"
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

type Kind string

const (
	KindExpense Kind = "expense"
	KindBudget  Kind = "budget"
	KindIncome  Kind = "income"
	KindTag     Kind = "tag"
)

func (k Kind) valid() bool {
	switch k {
	case KindExpense, KindBudget, KindIncome, KindTag:
		return true
	}
	return false
}

type Nature string

const (
	NatureConsumption  Nature = "consumption"
	NatureBusinessCost Nature = "business_cost"
)

func (n Nature) valid() bool { return n == NatureConsumption || n == NatureBusinessCost }

func validCurrency(c string) bool { return c == "TWD" || c == "USD" }

type Category struct {
	ID         uuid.UUID  `json:"id"`
	Kind       Kind       `json:"kind"`
	Name       string     `json:"name"`
	ParentID   *uuid.UUID `json:"parent_id"`
	Status     string     `json:"status"` // active|archived
	MergedInto *uuid.UUID `json:"merged_into"`
	Nature     *Nature    `json:"nature"`
	Currency   *string    `json:"currency"` // 只有預算有值：TWD|USD
}

type CreateInput struct {
	Kind     Kind
	Name     string
	ParentID *uuid.UUID
	Nature   *Nature
	Currency *string // 只有預算可給；未給時沿用上層，無上層則為 TWD
}

type Service struct{ Pool *pgxpool.Pool }

// maxMergeChain 需與 finance.resolve_category 的深度上限一致。
const maxMergeChain = 10

const cols = `id, kind, name, parent_id, status, merged_into, nature, currency`

func scan(row pgx.Row) (Category, error) {
	var c Category
	err := row.Scan(&c.ID, &c.Kind, &c.Name, &c.ParentID, &c.Status, &c.MergedInto, &c.Nature, &c.Currency)
	return c, err
}

func notFound() error { return apperr.NotFound("找不到此分類") }

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", apperr.Invalid("name", "名稱不得為空")
	}
	if utf8.RuneCountInString(name) > 50 {
		return "", apperr.Invalid("name", "名稱長度不得超過 50 字")
	}
	return name, nil
}

// mapErr 把唯一性違反轉成 conflict。
func mapErr(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return apperr.Conflict("同一層已有相同名稱的分類")
	}
	return err
}

func load(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (Category, error) {
	q := `SELECT ` + cols + ` FROM finance.categories WHERE id=$1`
	if lock {
		q += ` FOR UPDATE`
	}
	c, err := scan(tx.QueryRow(ctx, q, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, notFound()
	}
	return c, err
}

func logChange(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID, action string, before, after *Category) error {
	var b, a []byte
	if before != nil {
		b, _ = json.Marshal(before)
	}
	if after != nil {
		a, _ = json.Marshal(after)
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO finance.category_changes (user_id, category_id, action, before, after) VALUES ($1,$2,$3,$4,$5)`,
		uid, id, action, b, a)
	return err
}

func (s *Service) Create(ctx context.Context, uid uuid.UUID, in CreateInput) (Category, error) {
	var out Category
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		out, err = s.CreateTx(ctx, tx, uid, in)
		return err
	})
	return out, err
}

// CreateTx 在呼叫端的交易內新增分類；tx 須已設定 app.user_id。
func (s *Service) CreateTx(ctx context.Context, tx pgx.Tx, uid uuid.UUID, in CreateInput) (Category, error) {
	var out Category
	name, err := validName(in.Name)
	if err != nil {
		return out, err
	}
	if !in.Kind.valid() {
		return out, apperr.Invalid("kind", "分類類型不正確")
	}
	if in.Nature != nil {
		if in.Kind != KindExpense {
			return out, apperr.Invalid("nature", "只有消費類型可以設定資金性質")
		}
		if !in.Nature.valid() {
			return out, apperr.Invalid("nature", "資金性質不正確")
		}
	}
	if in.Kind == KindTag && in.ParentID != nil {
		return out, apperr.Invalid("parent_id", "標籤不可設定上層")
	}
	if in.Currency != nil {
		if in.Kind != KindBudget {
			return out, apperr.Invalid("currency", "只有預算可以設定幣別")
		}
		if !validCurrency(*in.Currency) {
			return out, apperr.Invalid("currency", "幣別必須是 TWD 或 USD")
		}
	}
	currency := in.Currency
	nature := in.Nature
	if in.ParentID != nil {
		p, err := load(ctx, tx, *in.ParentID, false)
		if err != nil {
			if ae, ok := err.(*apperr.Error); ok && ae.Code == "not_found" {
				return out, apperr.Invalid("parent_id", "上層分類不存在")
			}
			return out, err
		}
		if p.Kind != in.Kind {
			return out, apperr.Invalid("parent_id", "上層分類必須與本分類同類型")
		}
		if p.ParentID != nil {
			return out, apperr.Invalid("parent_id", "分類最多兩層")
		}
		if in.Kind == KindBudget {
			if currency == nil {
				currency = p.Currency
			} else if p.Currency == nil || *p.Currency != *currency {
				return out, apperr.Invalid("currency", "子預算的幣別必須與上層預算相同")
			}
		}
	} else if in.Kind == KindExpense && nature == nil {
		n := NatureConsumption
		nature = &n
	}
	// 預算必須有幣別，未給且無上層時預設新台幣；其他類型沒有幣別。
	if in.Kind == KindBudget && currency == nil {
		c := "TWD"
		currency = &c
	}
	c, err := scan(tx.QueryRow(ctx,
		`INSERT INTO finance.categories (user_id, kind, name, parent_id, nature, currency) VALUES ($1,$2,$3,$4,$5,$6) RETURNING `+cols,
		uid, in.Kind, name, in.ParentID, nature, currency))
	if err != nil {
		return out, mapErr(err)
	}
	if err := logChange(ctx, tx, uid, c.ID, "create", nil, &c); err != nil {
		return out, err
	}
	return c, nil
}

func (s *Service) List(ctx context.Context, uid uuid.UUID, kind Kind) ([]Category, error) {
	out := []Category{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+cols+` FROM finance.categories WHERE kind=$1 ORDER BY created_at, id`, kind)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			c, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Service) Get(ctx context.Context, uid, id uuid.UUID) (Category, error) {
	var out Category
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		out, err = load(ctx, tx, id, false)
		return err
	})
	return out, err
}

// mutate 在同一個交易中鎖定、修改並記錄變更。
func (s *Service) mutate(ctx context.Context, uid, id uuid.UUID, action string,
	apply func(tx pgx.Tx, cur Category) (Category, error)) (Category, error) {
	var out Category
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		out, err = mutateTx(ctx, tx, uid, id, action, apply)
		return err
	})
	return out, err
}

// LockMerges 取得使用者的合併鎖，以使用者為單位序列化合併，避免並行合併形成循環。
// 合併鎖必須在列鎖之前取得：呼叫端須在鎖定任何分類列（含 RenameTx、ArchiveTx 等）之前呼叫，
// 否則相反方向的並行合併會各持一列、互等合併鎖與外鍵檢查的 KEY SHARE 而死結。
// tx 須已設定 app.user_id。
func LockMerges(ctx context.Context, tx pgx.Tx, uid uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('category_merge:' || $1::text))`, uid)
	return err
}

// mutateTx 在呼叫端的交易內鎖定、修改並記錄變更。
func mutateTx(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID, action string,
	apply func(tx pgx.Tx, cur Category) (Category, error)) (Category, error) {
	cur, err := load(ctx, tx, id, true)
	if err != nil {
		return Category{}, err
	}
	next, err := apply(tx, cur)
	if err != nil {
		return Category{}, mapErr(err)
	}
	return next, logChange(ctx, tx, uid, id, action, &cur, &next)
}

func (s *Service) Rename(ctx context.Context, uid, id uuid.UUID, name string) (Category, error) {
	var out Category
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		out, err = s.RenameTx(ctx, tx, uid, id, name)
		return err
	})
	return out, err
}

// RenameTx 在呼叫端的交易內改名；tx 須已設定 app.user_id。
func (s *Service) RenameTx(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID, name string) (Category, error) {
	name, err := validName(name)
	if err != nil {
		return Category{}, err
	}
	return mutateTx(ctx, tx, uid, id, "rename", func(tx pgx.Tx, _ Category) (Category, error) {
		return scan(tx.QueryRow(ctx, `UPDATE finance.categories SET name=$2 WHERE id=$1 RETURNING `+cols, id, name))
	})
}

func (s *Service) SetNature(ctx context.Context, uid, id uuid.UUID, nature *Nature) (Category, error) {
	if nature != nil && !nature.valid() {
		return Category{}, apperr.Invalid("nature", "資金性質不正確")
	}
	return s.mutate(ctx, uid, id, "set_nature", func(tx pgx.Tx, cur Category) (Category, error) {
		if cur.Kind != KindExpense {
			return cur, apperr.Invalid("nature", "只有消費類型可以設定資金性質")
		}
		return scan(tx.QueryRow(ctx, `UPDATE finance.categories SET nature=$2 WHERE id=$1 RETURNING `+cols, id, nature))
	})
}

func (s *Service) Archive(ctx context.Context, uid, id uuid.UUID) (Category, error) {
	var out Category
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		out, err = s.ArchiveTx(ctx, tx, uid, id)
		return err
	})
	return out, err
}

// ArchiveTx 在呼叫端的交易內封存分類；tx 須已設定 app.user_id。
func (s *Service) ArchiveTx(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID) (Category, error) {
	return mutateTx(ctx, tx, uid, id, "archive", func(tx pgx.Tx, _ Category) (Category, error) {
		return scan(tx.QueryRow(ctx, `UPDATE finance.categories SET status='archived' WHERE id=$1 RETURNING `+cols, id))
	})
}

// Unarchive 解除封存；不檢查上層狀態（封存上層本來就不連帶封存子分類）。
func (s *Service) Unarchive(ctx context.Context, uid, id uuid.UUID) (Category, error) {
	return s.mutate(ctx, uid, id, "unarchive", func(tx pgx.Tx, cur Category) (Category, error) {
		if cur.Status != "archived" {
			return cur, apperr.Invalid("status", "此分類未封存")
		}
		return scan(tx.QueryRow(ctx, `UPDATE finance.categories SET status='active' WHERE id=$1 RETURNING `+cols, id))
	})
}

func (s *Service) Merge(ctx context.Context, uid, id, into uuid.UUID) (Category, error) {
	var out Category
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		if err := LockMerges(ctx, tx, uid); err != nil {
			return err
		}
		out, err = s.MergeTx(ctx, tx, uid, id, into)
		return err
	})
	return out, err
}

// MergeTx 在呼叫端的交易內合併分類；tx 須已設定 app.user_id。
// 不取合併鎖：呼叫端須先呼叫 LockMerges（且在鎖定任何分類列之前）。
func (s *Service) MergeTx(ctx context.Context, tx pgx.Tx, uid, id, into uuid.UUID) (Category, error) {
	return mutateTx(ctx, tx, uid, id, "merge", func(tx pgx.Tx, cur Category) (Category, error) {
		if into == id {
			return cur, apperr.Invalid("into", "不能合併到自己")
		}
		target, err := load(ctx, tx, into, false)
		if err != nil {
			if ae, ok := err.(*apperr.Error); ok && ae.Code == "not_found" {
				return cur, apperr.Invalid("into", "合併目標不存在")
			}
			return cur, err
		}
		if target.Kind != cur.Kind {
			return cur, apperr.Invalid("into", "合併目標必須是同一類型")
		}
		if cur.Kind == KindBudget && (cur.Currency == nil || target.Currency == nil || *cur.Currency != *target.Currency) {
			return cur, apperr.Invalid("into", "合併目標的幣別不同")
		}
		if target.Status == "archived" {
			return cur, apperr.Invalid("into", "合併目標不能是已封存的分類")
		}
		var resolved uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT finance.resolve_category($1)`, into).Scan(&resolved); err != nil {
			return cur, err
		}
		if resolved == id {
			return cur, apperr.Invalid("into", "合併會形成循環")
		}
		var up, down int
		var cycle bool
		err = tx.QueryRow(ctx, `
			WITH RECURSIVE u (id, depth) AS (
				SELECT id, 0 FROM finance.categories WHERE id = $2
				UNION ALL
				SELECT c.merged_into, u.depth + 1 FROM u JOIN finance.categories c ON c.id = u.id
				WHERE c.merged_into IS NOT NULL AND u.depth < 12
			), d (id, depth) AS (
				SELECT id, 0 FROM finance.categories WHERE id = $1
				UNION ALL
				SELECT c.id, d.depth + 1 FROM d JOIN finance.categories c ON c.merged_into = d.id
				WHERE d.depth < 12
			)
			SELECT (SELECT max(depth) FROM u), (SELECT max(depth) FROM d), EXISTS (SELECT 1 FROM u WHERE id = $1)`,
			id, into).Scan(&up, &down, &cycle)
		if err != nil {
			return cur, err
		}
		if cycle {
			return cur, apperr.Invalid("into", "合併會形成循環")
		}
		if up+1+down > maxMergeChain {
			return cur, apperr.Invalid("into", "合併鏈過長，最多 10 層")
		}
		return scan(tx.QueryRow(ctx, `UPDATE finance.categories SET merged_into=$2 WHERE id=$1 RETURNING `+cols, id, into))
	})
}

func (s *Service) Unmerge(ctx context.Context, uid, id uuid.UUID) (Category, error) {
	return s.mutate(ctx, uid, id, "unmerge", func(tx pgx.Tx, cur Category) (Category, error) {
		if cur.MergedInto == nil {
			return cur, apperr.Invalid("id", "此分類尚未被合併")
		}
		return scan(tx.QueryRow(ctx, `UPDATE finance.categories SET merged_into=NULL WHERE id=$1 RETURNING `+cols, id))
	})
}
