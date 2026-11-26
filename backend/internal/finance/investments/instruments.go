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
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// Instrument 是投資標的。標的在第一次記到該代號的交易時自動建立（見 EnsureInstrument），
// 是否為目前的投資完全由交易紀錄決定。
type Instrument struct {
	ID         uuid.UUID `json:"id"`
	Symbol     string    `json:"symbol"`
	Market     string    `json:"market"`      // TW|US
	Currency   string    `json:"currency"`    // TWD|USD
	AssetClass string    `json:"asset_class"` // equity|bond
	Name       string    `json:"name"`
}

type Service struct{ Pool *pgxpool.Pool }

const instCols = `id, symbol, market, currency, asset_class, name`

var symbolRe = regexp.MustCompile(`^[A-Z0-9.-]{1,12}$`)

// marketCurrency 是各市場的計價幣別。
var marketCurrency = map[string]string{"TW": "TWD", "US": "USD"}

func scanInstrument(row pgx.Row) (Instrument, error) {
	var i Instrument
	err := row.Scan(&i.ID, &i.Symbol, &i.Market, &i.Currency, &i.AssetClass, &i.Name)
	return i, err
}

func validName(field, v string) (string, error) {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > 50 {
		return "", apperr.Invalid(field, "長度不得超過 50 字")
	}
	return v, nil
}

func validAssetClass(field, v string) error {
	if v != "equity" && v != "bond" {
		return apperr.Invalid(field, "asset_class 只能是 equity 或 bond")
	}
	return nil
}

func normalizeSymbol(field, v string) (string, error) {
	sym := strings.ToUpper(strings.TrimSpace(v))
	if !symbolRe.MatchString(sym) {
		return "", apperr.Invalid(field, "代號需為 1 到 12 個字元，只能是英數字、. 或 -")
	}
	return sym, nil
}

// MaxInstruments 是每位使用者標的總數的上限，避免自動建立讓標的無限增加。
const MaxInstruments = 200

// checkLimit 在新增標的前確認標的數未達上限；
// 以使用者為單位的 advisory lock 讓並行的新增依序檢查，不會一起越過上限。
func checkLimit(ctx context.Context, tx pgx.Tx, uid uuid.UUID, field string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('instruments:' || $1::text))`, uid); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM finance.instruments`).Scan(&n); err != nil {
		return err
	}
	if n >= MaxInstruments {
		return apperr.Invalid(field, fmt.Sprintf("投資標的最多 %d 個", MaxInstruments))
	}
	return nil
}

func findInstrument(ctx context.Context, tx pgx.Tx, market, symbol string) (uuid.UUID, bool, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM finance.instruments WHERE market=$1 AND symbol=$2`, market, symbol).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return id, false, nil
	}
	return id, err == nil, err
}

// EnsureInstrument 在 tx（已設定為 uid）中依市場與代號找到標的，沒有就建立。
// 已存在且有已入帳交易時直接回傳，不修改屬性；還沒有已入帳交易時（例如捨棄草稿後重記），
// 以有給的 assetClass、name 覆寫，讓使用者能在確認前改正。建立時 assetClass 必填。
// field 是錯誤欄位的前綴（例如 "trades[0]."），錯誤欄位為 field+"symbol"、field+"asset_class"、field+"name"。
func EnsureInstrument(ctx context.Context, tx pgx.Tx, uid uuid.UUID, market, symbol, assetClass, name, field string) (uuid.UUID, error) {
	cur, ok := marketCurrency[market]
	if !ok {
		return uuid.Nil, apperr.Invalid(field+"market", "market 只能是 TW 或 US")
	}
	sym, err := normalizeSymbol(field+"symbol", symbol)
	if err != nil {
		return uuid.Nil, err
	}
	if id, found, err := findInstrument(ctx, tx, market, sym); err != nil {
		return id, err
	} else if found {
		return id, refreshUnposted(ctx, tx, id, assetClass, name, field)
	}
	if err := validAssetClass(field+"asset_class", assetClass); err != nil {
		return uuid.Nil, err
	}
	n, err := validName(field+"name", name)
	if err != nil {
		return uuid.Nil, err
	}
	if err := checkLimit(ctx, tx, uid, field+"symbol"); err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = tx.QueryRow(ctx,
		`INSERT INTO finance.instruments (user_id, symbol, market, currency, asset_class, name) VALUES ($1,$2,$3,$4,$5,$6)
		 ON CONFLICT ON CONSTRAINT instruments_unique_symbol DO NOTHING RETURNING id`,
		uid, sym, market, cur, assetClass, n).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) { // 並行建立了同一個代號
		id, _, err = findInstrument(ctx, tx, market, sym)
	}
	return id, err
}

// Create 建立一個新標的；已有相同市場與代號時回 conflict。供測試與匯入使用，API 不提供新增。
func (s *Service) Create(ctx context.Context, uid uuid.UUID, in Instrument) (Instrument, error) {
	var out Instrument
	if _, err := normalizeSymbol("symbol", in.Symbol); err != nil {
		return out, err
	}
	want, ok := marketCurrency[in.Market]
	if !ok {
		return out, apperr.Invalid("market", "market 只能是 TW 或 US")
	}
	if in.Currency != want {
		return out, apperr.Invalid("currency", "幣別必須與市場一致（TW 為 TWD、US 為 USD）")
	}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		sym, _ := normalizeSymbol("symbol", in.Symbol)
		if _, found, err := findInstrument(ctx, tx, in.Market, sym); err != nil || found {
			if found {
				return apperr.Conflict("已有相同市場與代號的標的")
			}
			return err
		}
		id, err := EnsureInstrument(ctx, tx, uid, in.Market, sym, in.AssetClass, in.Name, "")
		if err != nil {
			return err
		}
		out, err = scanInstrument(tx.QueryRow(ctx, `SELECT `+instCols+` FROM finance.instruments WHERE id=$1`, id))
		return err
	})
	return out, err
}

// List 列出有未作廢、且事件未捨棄之交易的標的；捨棄草稿留下的標的不列出。
func (s *Service) List(ctx context.Context, uid uuid.UUID) ([]Instrument, error) {
	out := []Instrument{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+instCols+` FROM finance.instruments i
			WHERE EXISTS (SELECT 1 FROM finance.investment_trades t JOIN core.events e ON e.id = t.event_id
			              WHERE t.instrument_id = i.id AND t.voided_at IS NULL AND e.status <> 'discarded')
			ORDER BY market, symbol`)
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

// Update 只能修改名稱與資產類別；代號、市場、幣別建立後不可變更。
func (s *Service) Update(ctx context.Context, uid, id uuid.UUID, name, assetClass *string) (Instrument, error) {
	var out Instrument
	var n *string
	if name != nil {
		v, err := validName("name", *name)
		if err != nil {
			return out, err
		}
		n = &v
	}
	if assetClass != nil {
		if err := validAssetClass("asset_class", *assetClass); err != nil {
			return out, err
		}
	}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		i, err := scanInstrument(tx.QueryRow(ctx,
			`UPDATE finance.instruments SET name=COALESCE($2,name), asset_class=COALESCE($3,asset_class)
			 WHERE id=$1 RETURNING `+instCols, id, n, assetClass))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("找不到此標的")
		}
		out = i
		return err
	})
	return out, err
}

// refreshUnposted 在標的還沒有任何已入帳交易時，以有給的 assetClass、name 覆寫；已入帳過的標的一律不動。
func refreshUnposted(ctx context.Context, tx pgx.Tx, id uuid.UUID, assetClass, name, field string) error {
	if assetClass == "" && strings.TrimSpace(name) == "" {
		return nil
	}
	var posted bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM finance.posted_investment_trades WHERE instrument_id=$1)`, id).Scan(&posted)
	if err != nil || posted {
		return err
	}
	var ac, n *string
	if assetClass != "" {
		if err := validAssetClass(field+"asset_class", assetClass); err != nil {
			return err
		}
		ac = &assetClass
	}
	if strings.TrimSpace(name) != "" {
		v, err := validName(field+"name", name)
		if err != nil {
			return err
		}
		n = &v
	}
	_, err = tx.Exec(ctx, `UPDATE finance.instruments SET asset_class=COALESCE($2,asset_class), name=COALESCE($3,name) WHERE id=$1`, id, ac, n)
	return err
}
