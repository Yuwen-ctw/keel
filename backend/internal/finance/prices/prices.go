// Package prices 管理每位使用者自行輸入的價格與匯率，並提供與自動資料合併後的查詢。
package prices

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/market"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

const (
	fxSymbol = "USDTWD"
	maxNote  = 100
)

// 與 instruments 及 migration 0013 的規則相同。
var symbolRe = regexp.MustCompile(`^[A-Z0-9.-]{1,12}$`)

type Item struct {
	ID        uuid.UUID       `json:"id"`
	Kind      string          `json:"kind"`
	Market    *string         `json:"market"`
	Symbol    string          `json:"symbol"`
	Date      string          `json:"date"` // 2006-01-02
	Value     decimal.Decimal `json:"value"`
	Note      *string         `json:"note"`
	CreatedAt time.Time       `json:"created_at"`
}

type CreateInput struct {
	Kind   string  `json:"kind"`
	Market *string `json:"market"`
	Symbol string  `json:"symbol"`
	Date   string  `json:"date"`
	Value  string  `json:"value"`
	Note   *string `json:"note"`
}

type Service struct{ Pool *pgxpool.Pool }

const cols = `id, kind, market, symbol, to_char(date, 'YYYY-MM-DD'), value, note, created_at`

func scan(row pgx.Row) (Item, error) {
	var i Item
	err := row.Scan(&i.ID, &i.Kind, &i.Market, &i.Symbol, &i.Date, &i.Value, &i.Note, &i.CreatedAt)
	return i, err
}

func validate(in CreateInput) (decimal.Decimal, error) {
	var v decimal.Decimal
	switch in.Kind {
	case "price":
		if in.Market == nil || (*in.Market != "TW" && *in.Market != "US") {
			return v, apperr.Invalid("market", "市場必須是 TW 或 US")
		}
		if in.Symbol == "" {
			return v, apperr.Invalid("symbol", "請輸入標的代號")
		}
		if !symbolRe.MatchString(in.Symbol) {
			return v, apperr.Invalid("symbol", "代號需為 1 到 12 個字元，只能是英數字、. 或 -")
		}
	case "fx":
		if in.Market != nil {
			return v, apperr.Invalid("market", "匯率不需要市場")
		}
		if in.Symbol != fxSymbol {
			return v, apperr.Invalid("symbol", "匯率只支援 "+fxSymbol)
		}
	default:
		return v, apperr.Invalid("kind", "類型必須是 price 或 fx")
	}
	if in.Note != nil && utf8.RuneCountInString(*in.Note) > maxNote {
		return v, apperr.Invalid("note", "備註最多 100 字")
	}
	if _, err := time.Parse(time.DateOnly, in.Date); err != nil {
		return v, apperr.Invalid("date", "日期格式須為 YYYY-MM-DD")
	}
	v, err := decimal.NewFromString(in.Value)
	if err != nil || !v.IsPositive() {
		return v, apperr.Invalid("value", "價格必須是大於 0 的數字")
	}
	// numeric(18,6)：整數最多 12 位、小數最多 6 位。
	if v.Exponent() < -6 || v.Abs().GreaterThanOrEqual(decimal.New(1, 12)) {
		return v, apperr.Invalid("value", "價格最多 6 位小數、整數最多 12 位")
	}
	return v, nil
}

// Create 新增手動價格；同一鍵（類型、市場、標的、日期）已有一筆時回 conflict。
func (s *Service) Create(ctx context.Context, uid uuid.UUID, in CreateInput) (Item, error) {
	var out Item
	in.Symbol = strings.TrimSpace(in.Symbol)
	if in.Kind == "price" {
		in.Symbol = strings.ToUpper(in.Symbol)
	}
	if in.Note != nil {
		n := strings.TrimSpace(*in.Note)
		if n == "" {
			in.Note = nil
		} else {
			in.Note = &n
		}
	}
	v, err := validate(in)
	if err != nil {
		return out, err
	}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		i, err := scan(tx.QueryRow(ctx,
			`INSERT INTO finance.manual_prices (user_id, kind, market, symbol, date, value, note)
			 VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+cols,
			uid, in.Kind, in.Market, in.Symbol, in.Date, v, in.Note))
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return apperr.Conflict("同一標的在同一天已有手動價格")
		}
		out = i
		return err
	})
	return out, err
}

// List 依日期由新到舊列出使用者的手動價格。
func (s *Service) List(ctx context.Context, uid uuid.UUID) ([]Item, error) {
	out := []Item{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+cols+` FROM finance.manual_prices ORDER BY date DESC, kind, symbol, id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			i, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, i)
		}
		return rows.Err()
	})
	return out, err
}

// Delete 直接刪除手動價格（參考值，不是帳務紀錄）；不存在或屬於其他使用者回 not_found。
func (s *Service) Delete(ctx context.Context, uid, id uuid.UUID) error {
	return db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM finance.manual_prices WHERE id = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound("找不到此手動價格")
		}
		return nil
	})
}

// merge 取資料日期較晚者；日期相同時取寫入時間較晚者，完全相同時取手動。
func merge(auto market.Quote, autoOK bool, man market.Quote, manOK bool) (market.Quote, bool) {
	switch {
	case !manOK:
		return auto, autoOK
	case !autoOK || man.Date > auto.Date:
		return man, true
	case man.Date == auto.Date && !man.WrittenAt.Before(auto.WrittenAt):
		return man, true
	}
	return auto, true
}

func manualAsOf(ctx context.Context, tx pgx.Tx, sql string, args ...any) (market.Quote, bool, error) {
	var v decimal.Decimal
	var d time.Time
	var w time.Time
	err := tx.QueryRow(ctx, sql, args...).Scan(&v, &d, &w)
	if errors.Is(err, pgx.ErrNoRows) {
		return market.Quote{}, false, nil
	}
	if err != nil {
		return market.Quote{}, false, err
	}
	return market.Quote{Value: v, Date: d.Format(time.DateOnly), Source: "manual", WrittenAt: w}, true, nil
}

// PriceAsOf 合併自動收盤價與使用者的手動價格：各取 date 當天或之前最近一筆，資料日期較晚者勝出；同日則寫入時間較晚者勝出，完全相同取手動。
// tx 必須已設定 app.user_id（手動價格由 RLS 限定使用者）。
func PriceAsOf(ctx context.Context, tx pgx.Tx, mkt, symbol, date string) (market.Quote, bool, error) {
	auto, autoOK, err := market.PriceAsOf(ctx, tx, mkt, symbol, date)
	if err != nil {
		return market.Quote{}, false, err
	}
	man, manOK, err := manualAsOf(ctx, tx, `SELECT value, date, created_at FROM finance.manual_prices
WHERE kind = 'price' AND market = $1 AND symbol = $2 AND date <= $3 ORDER BY date DESC LIMIT 1`, mkt, symbol, date)
	if err != nil {
		return market.Quote{}, false, err
	}
	q, ok := merge(auto, autoOK, man, manOK)
	return q, ok, nil
}

// RateAsOf 合併自動匯率與使用者的手動匯率，規則同 PriceAsOf。
func RateAsOf(ctx context.Context, tx pgx.Tx, pair, date string) (market.Quote, bool, error) {
	auto, autoOK, err := market.RateAsOf(ctx, tx, pair, date)
	if err != nil {
		return market.Quote{}, false, err
	}
	man, manOK, err := manualAsOf(ctx, tx, `SELECT value, date, created_at FROM finance.manual_prices
WHERE kind = 'fx' AND symbol = $1 AND date <= $2 ORDER BY date DESC LIMIT 1`, pair, date)
	if err != nil {
		return market.Quote{}, false, err
	}
	q, ok := merge(auto, autoOK, man, manOK)
	return q, ok, nil
}
