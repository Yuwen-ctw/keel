// Package market 儲存所有使用者共用的每日收盤價與 USD/TWD 匯率（公開參考資料，無 user_id、無 RLS）。
package market

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

type Price struct {
	Market, Symbol, Date string
	Close                decimal.Decimal
	Source               string
}

type Rate struct {
	Pair, Date string
	Rate       decimal.Decimal
	Source     string
}

// Quote 為查詢結果；Date 為實際資料日期，可能早於查詢日期。
type Quote struct {
	Value  decimal.Decimal `json:"value"`
	Date   string          `json:"date"`
	Source string          `json:"source"`
	// WrittenAt 為該筆資料的寫入時間（自動：fetched_at；手動：created_at），僅供合併時同日比較，不輸出。
	WrittenAt time.Time `json:"-"`
}

type Store struct{ Pool *pgxpool.Pool }

const dateFmt = "2006-01-02"

// UpsertPrices 在單一交易內寫入整批價格；任一列無效則整批不寫入。回傳寫入列數。
func (s *Store) UpsertPrices(ctx context.Context, ps []Price) (int, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	for _, p := range ps {
		if _, err := tx.Exec(ctx, `
INSERT INTO market.prices (market, symbol, date, close, source) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (market, symbol, date) DO UPDATE
SET close = EXCLUDED.close, source = EXCLUDED.source, fetched_at = now()`,
			p.Market, p.Symbol, p.Date, p.Close, p.Source); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(ps), nil
}

// UpsertRates 在單一交易內寫入整批匯率；任一列無效則整批不寫入。回傳寫入列數。
func (s *Store) UpsertRates(ctx context.Context, rs []Rate) (int, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	for _, r := range rs {
		if _, err := tx.Exec(ctx, `
INSERT INTO market.fx_rates (pair, date, rate, source) VALUES ($1, $2, $3, $4)
ON CONFLICT (pair, date) DO UPDATE
SET rate = EXCLUDED.rate, source = EXCLUDED.source, fetched_at = now()`,
			r.Pair, r.Date, r.Rate, r.Source); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(rs), nil
}

func latestDate(ctx context.Context, pool *pgxpool.Pool, sql string, args ...any) (string, bool, error) {
	var d *time.Time
	if err := pool.QueryRow(ctx, sql, args...).Scan(&d); err != nil {
		return "", false, err
	}
	if d == nil {
		return "", false, nil
	}
	return d.Format(dateFmt), true, nil
}

func (s *Store) LatestPriceDate(ctx context.Context, market, symbol string) (string, bool, error) {
	return latestDate(ctx, s.Pool, `SELECT max(date) FROM market.prices WHERE market = $1 AND symbol = $2`, market, symbol)
}

func (s *Store) LatestRateDate(ctx context.Context, pair string) (string, bool, error) {
	return latestDate(ctx, s.Pool, `SELECT max(date) FROM market.fx_rates WHERE pair = $1`, pair)
}

func asOf(ctx context.Context, q pgx.Tx, sql string, args ...any) (Quote, bool, error) {
	var v decimal.Decimal
	var d time.Time
	var src string
	var w time.Time
	err := q.QueryRow(ctx, sql, args...).Scan(&v, &d, &src, &w)
	if errors.Is(err, pgx.ErrNoRows) {
		return Quote{}, false, nil
	}
	if err != nil {
		return Quote{}, false, err
	}
	return Quote{Value: v, Date: d.Format(dateFmt), Source: src, WrittenAt: w}, true, nil
}

// PriceAsOf 回傳 date 當天或之前最近一筆收盤價；從未有價格時 ok=false。
func PriceAsOf(ctx context.Context, q pgx.Tx, market, symbol, date string) (Quote, bool, error) {
	return asOf(ctx, q, `SELECT close, date, source, fetched_at FROM market.prices
WHERE market = $1 AND symbol = $2 AND date <= $3 ORDER BY date DESC LIMIT 1`, market, symbol, date)
}

// RateAsOf 回傳 date 當天或之前最近一筆匯率；從未有匯率時 ok=false。
func RateAsOf(ctx context.Context, q pgx.Tx, pair, date string) (Quote, bool, error) {
	return asOf(ctx, q, `SELECT rate, date, source, fetched_at FROM market.fx_rates
WHERE pair = $1 AND date <= $2 ORDER BY date DESC LIMIT 1`, pair, date)
}
