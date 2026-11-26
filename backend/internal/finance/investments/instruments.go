// Package investments 管理投資標的、交易與籃子報酬。
package investments

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

type Instrument struct {
	ID         uuid.UUID `json:"id"`
	Symbol     string    `json:"symbol"`
	Market     string    `json:"market"`      // TW|US
	Currency   string    `json:"currency"`    // TWD|USD
	AssetClass string    `json:"asset_class"` // equity|bond
	Name       string    `json:"name"`
	Status     string    `json:"status"` // active|archived
}

type Service struct{ Pool *pgxpool.Pool }

const instCols = `id, symbol, market, currency, asset_class, name, status`

var symbolRe = regexp.MustCompile(`^[A-Z0-9.-]{1,12}$`)

func scanInstrument(row pgx.Row) (Instrument, error) {
	var i Instrument
	err := row.Scan(&i.ID, &i.Symbol, &i.Market, &i.Currency, &i.AssetClass, &i.Name, &i.Status)
	return i, err
}

func validName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > 50 {
		return "", apperr.Invalid("name", "長度不得超過 50 字")
	}
	return v, nil
}

func validAssetClass(v string) error {
	if v != "equity" && v != "bond" {
		return apperr.Invalid("asset_class", "asset_class 只能是 equity 或 bond")
	}
	return nil
}

func mapInstrumentErr(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return apperr.Conflict("已有相同市場與代號的標的")
	}
	return err
}

// MaxActiveInstruments 是每位使用者 active 標的的上限；每日排程會為所有 active 標的逐一抓取行情。
const MaxActiveInstruments = 200

// checkActiveLimit 在新增或重新啟用標的前確認 active 標的數未達上限；
// 以使用者為單位的 advisory lock 讓並行的新增依序檢查，不會一起越過上限。
func checkActiveLimit(ctx context.Context, tx pgx.Tx, uid uuid.UUID, field string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('instruments:' || $1::text))`, uid); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM finance.instruments WHERE status='active'`).Scan(&n); err != nil {
		return err
	}
	if n >= MaxActiveInstruments {
		return apperr.Invalid(field, fmt.Sprintf("使用中的標的最多 %d 個，請先封存不再追蹤的標的", MaxActiveInstruments))
	}
	return nil
}

func (s *Service) Create(ctx context.Context, uid uuid.UUID, in Instrument) (Instrument, error) {
	var out Instrument
	sym := strings.ToUpper(strings.TrimSpace(in.Symbol))
	if !symbolRe.MatchString(sym) {
		return out, apperr.Invalid("symbol", "代號需為 1 到 12 個字元，只能是英數字、. 或 -")
	}
	if in.Market != "TW" && in.Market != "US" {
		return out, apperr.Invalid("market", "market 只能是 TW 或 US")
	}
	wantCur := map[string]string{"TW": "TWD", "US": "USD"}[in.Market]
	if in.Currency != wantCur {
		return out, apperr.Invalid("currency", "幣別必須與市場一致（TW 為 TWD、US 為 USD）")
	}
	if err := validAssetClass(in.AssetClass); err != nil {
		return out, err
	}
	name, err := validName(in.Name)
	if err != nil {
		return out, err
	}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if err := checkActiveLimit(ctx, tx, uid, "symbol"); err != nil {
			return err
		}
		i, err := scanInstrument(tx.QueryRow(ctx,
			`INSERT INTO finance.instruments (user_id, symbol, market, currency, asset_class, name) VALUES ($1,$2,$3,$4,$5,$6) RETURNING `+instCols,
			uid, sym, in.Market, in.Currency, in.AssetClass, name))
		if err != nil {
			return mapInstrumentErr(err)
		}
		out = i
		return nil
	})
	return out, err
}

func (s *Service) List(ctx context.Context, uid uuid.UUID) ([]Instrument, error) {
	out := []Instrument{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+instCols+` FROM finance.instruments ORDER BY market, symbol`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			i, err := scanInstrument(rows)
			if err != nil {
				return err
			}
			out = append(out, i)
		}
		return rows.Err()
	})
	return out, err
}

// Get 依 ID 取得標的；不存在或屬於其他使用者回 not_found。
func (s *Service) Get(ctx context.Context, uid, id uuid.UUID) (Instrument, error) {
	var out Instrument
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		i, err := scanInstrument(tx.QueryRow(ctx, `SELECT `+instCols+` FROM finance.instruments WHERE id=$1`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("找不到此標的")
		}
		out = i
		return err
	})
	return out, err
}

// Update 只能修改名稱、資產類別與狀態；代號、市場、幣別建立後不可變更。
func (s *Service) Update(ctx context.Context, uid, id uuid.UUID, name, assetClass, status *string) (Instrument, error) {
	var out Instrument
	var n *string
	if name != nil {
		v, err := validName(*name)
		if err != nil {
			return out, err
		}
		n = &v
	}
	if assetClass != nil {
		if err := validAssetClass(*assetClass); err != nil {
			return out, err
		}
	}
	if status != nil && *status != "active" && *status != "archived" {
		return out, apperr.Invalid("status", "status 只能是 active 或 archived")
	}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if status != nil && *status == "active" {
			var cur string
			err := tx.QueryRow(ctx, `SELECT status FROM finance.instruments WHERE id=$1`, id).Scan(&cur)
			if errors.Is(err, pgx.ErrNoRows) {
				return apperr.NotFound("找不到此標的")
			}
			if err != nil {
				return err
			}
			if cur != "active" {
				if err := checkActiveLimit(ctx, tx, uid, "status"); err != nil {
					return err
				}
			}
		}
		i, err := scanInstrument(tx.QueryRow(ctx,
			`UPDATE finance.instruments SET name=COALESCE($2,name), asset_class=COALESCE($3,asset_class), status=COALESCE($4,status)
			 WHERE id=$1 RETURNING `+instCols, id, n, assetClass, status))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("找不到此標的")
		}
		if err != nil {
			return mapInstrumentErr(err)
		}
		out = i
		return nil
	})
	return out, err
}
