// Package prices 管理每位使用者自行輸入的價格與匯率，並提供與自動資料合併後的查詢。
package prices

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/market"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
)

const fxSymbol = "USDTWD"

// 與 instruments 及 migration 0013 的規則相同。
var symbolRe = regexp.MustCompile(`^[A-Z0-9.-]{1,12}$`)

type Service struct {
	Pool *pgxpool.Pool
	// Now 回傳目前時間，決定「今天」（Asia/Taipei）；nil 時使用 time.Now。
	Now func() time.Time
}

// Quote 是一個持有標的或匯率在今天的最新值（自動與手動合併後）。
type Quote struct {
	Kind   string           `json:"kind"`   // price 或 fx
	Market *string          `json:"market"` // fx 為 null
	Symbol string           `json:"symbol"`
	Name   string           `json:"name"`   // fx 為空字串
	Value  *decimal.Decimal `json:"value"`  // 無資料時為 null
	Date   string           `json:"date"`   // 無資料時為空字串
	Source string           `json:"source"` // 無資料時為空字串
}

type QuotesResult struct {
	Prices []Quote `json:"prices"` // 依市場、代號排序
	Fx     []Quote `json:"fx"`     // 固定一列 USDTWD
}

// SetInput 是手動修改的輸入；日期一律是今天，不由呼叫端指定。
type SetInput struct {
	Kind   string  `json:"kind"`
	Market *string `json:"market"`
	Symbol string  `json:"symbol"`
	Value  string  `json:"value"`
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func validate(in SetInput) (decimal.Decimal, error) {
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

// heldSQL 列出使用者目前持有（已入帳交易數量合計不為 0）的標的，同一標的跨帳戶只列一次。
const heldSQL = `SELECT i.market, i.symbol, min(i.name)
FROM finance.posted_investment_trades t
JOIN finance.instruments i ON i.id = t.instrument_id
GROUP BY i.market, i.symbol
HAVING sum(t.quantity) <> 0
ORDER BY i.market, i.symbol`

type held struct{ market, symbol, name string }

func heldInstruments(ctx context.Context, tx pgx.Tx) ([]held, error) {
	rows, err := tx.Query(ctx, heldSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []held
	for rows.Next() {
		var h held
		if err := rows.Scan(&h.market, &h.symbol, &h.name); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// toQuote 把合併結果轉成回應；無資料時值為 null、日期與來源為空字串。
func toQuote(kind string, mkt *string, symbol, name string, q market.Quote, ok bool) Quote {
	out := Quote{Kind: kind, Market: mkt, Symbol: symbol, Name: name}
	if ok {
		v := q.Value
		out.Value, out.Date, out.Source = &v, q.Date, q.Source
	}
	return out
}

func fxQuote(ctx context.Context, tx pgx.Tx, today string) (Quote, error) {
	q, ok, err := RateAsOf(ctx, tx, fxSymbol, today)
	return toQuote("fx", nil, fxSymbol, "", q, ok), err
}

// List 列出持有標的與 USDTWD 匯率在今天的最新值（自動與手動合併）。
func (s *Service) List(ctx context.Context, uid uuid.UUID) (QuotesResult, error) {
	out := QuotesResult{Prices: []Quote{}, Fx: []Quote{}}
	today := clock.TodayTaipei(s.now())
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		hs, err := heldInstruments(ctx, tx)
		if err != nil {
			return err
		}
		for _, h := range hs {
			q, ok, err := PriceAsOf(ctx, tx, h.market, h.symbol, today)
			if err != nil {
				return err
			}
			mkt := h.market
			out.Prices = append(out.Prices, toQuote("price", &mkt, h.symbol, h.name, q, ok))
		}
		x, err := fxQuote(ctx, tx, today)
		if err != nil {
			return err
		}
		out.Fx = append(out.Fx, x)
		return nil
	})
	return out, err
}

// Set 把手動值寫在今天；同一天已有一筆時覆寫，並更新寫入時間。價格只接受目前持有的標的。
// 回傳寫入後合併的最新值（同日若自動資料寫入時間較晚，仍以自動資料為準）。
func (s *Service) Set(ctx context.Context, uid uuid.UUID, in SetInput) (Quote, error) {
	var out Quote
	in.Symbol = strings.TrimSpace(in.Symbol)
	if in.Kind == "price" {
		in.Symbol = strings.ToUpper(in.Symbol)
	}
	v, err := validate(in)
	if err != nil {
		return out, err
	}
	today := clock.TodayTaipei(s.now())
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		name := ""
		if in.Kind == "price" {
			hs, err := heldInstruments(ctx, tx)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(hs, func(h held) bool { return h.market == *in.Market && h.symbol == in.Symbol })
			if i < 0 {
				return apperr.Invalid("symbol", "只能修改目前持有標的的價格")
			}
			name = hs[i].name
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO finance.manual_prices (user_id, kind, market, symbol, date, value)
			 VALUES ($1,$2,$3,$4,$5,$6)
			 ON CONFLICT ON CONSTRAINT manual_prices_unique
			 DO UPDATE SET value = EXCLUDED.value, created_at = now()`,
			uid, in.Kind, in.Market, in.Symbol, today, v); err != nil {
			return err
		}
		if in.Kind == "fx" {
			out, err = fxQuote(ctx, tx, today)
			return err
		}
		q, ok, err := PriceAsOf(ctx, tx, *in.Market, in.Symbol, today)
		out = toQuote("price", in.Market, in.Symbol, name, q, ok)
		return err
	})
	return out, err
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

// RateAsOf 查詢生效匯率 view（已合併自動與手動匯率）：date 當天或之前最近一筆，同日寫入較晚者勝出，完全相同取手動。
// tx 必須已設定 app.user_id（手動匯率由 RLS 限定使用者）。
func RateAsOf(ctx context.Context, tx pgx.Tx, pair, date string) (market.Quote, bool, error) {
	var v decimal.Decimal
	var d, w time.Time
	var src string
	err := tx.QueryRow(ctx, `SELECT rate, date, written_at, source FROM finance.fx_rates_effective
WHERE pair = $1 AND date <= $2 ORDER BY date DESC LIMIT 1`, pair, date).Scan(&v, &d, &w, &src)
	if errors.Is(err, pgx.ErrNoRows) {
		return market.Quote{}, false, nil
	}
	if err != nil {
		return market.Quote{}, false, err
	}
	return market.Quote{Value: v, Date: d.Format(time.DateOnly), Source: src, WrittenAt: w}, true, nil
}
