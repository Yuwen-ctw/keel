package market

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type PriceSource interface {
	DailyClose(ctx context.Context, symbol, from, to string) ([]Price, error)
}

type FxSource interface {
	FxDaily(ctx context.Context, from, to string) ([]Rate, error)
}

// TWSource 回傳有收盤價的資料，以及請求代號中出現在回應裡的代號（含當日無成交者）。
type TWSource interface {
	DailyClose(ctx context.Context, symbols []string) (prices []Price, listed []string, err error)
}

// Failure 記錄單一代號的失敗；Code 為 http_<status>、parse、too_large、db、missing（回應中沒有此代號）或 error，不含任何回應內容。
type Failure struct{ Market, Symbol, Code string }

type RunResult struct {
	Written   int // 寫入（upsert）筆數，含重抓的近日
	Failures  []Failure
	Remaining int // context 結束（逾時或取消）時尚未抓取的代號數
}

type Job struct {
	Pool  *pgxpool.Pool
	Store *Store
	US    PriceSource
	FX    FxSource
	TW    TWSource
}

const backfillDays = 30

func errCode(err error) string {
	var he *HTTPError
	switch {
	case errors.As(err, &he):
		return fmt.Sprintf("http_%d", he.Status)
	case errors.Is(err, ErrParse):
		return "parse"
	case errors.Is(err, ErrTooLarge):
		return "too_large"
	default:
		return "error"
	}
}

func (j *Job) activeSymbols(ctx context.Context, mk string) ([]string, error) {
	rows, err := j.Pool.Query(ctx, `SELECT symbol FROM finance.active_symbols($1) ORDER BY symbol`, mk)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// refetchDays：Yahoo 日線在盤中會回傳當日未收盤的 bar，故每次從最新已存日期往前 7 天重抓，
// 由 ON CONFLICT DO UPDATE 修正先前存下的盤中價。
const refetchDays = 7

// fetchFrom 算出抓取起日：有資料時為最新已存日期往前 refetchDays 天（不設下限，停機再久也不會留下缺口）；
// 沒有資料時為 today 往前 30 天。
func fetchFrom(latest string, ok bool, today string) (string, error) {
	layout := dateFmt
	if ok {
		d, err := time.Parse(layout, latest)
		if err != nil {
			return "", err
		}
		return d.AddDate(0, 0, -refetchDays).Format(layout), nil
	}
	t, err := time.Parse(layout, today)
	if err != nil {
		return "", err
	}
	return t.AddDate(0, 0, -backfillDays).Format(layout), nil
}

// RunUS 抓美股（active_symbols('US')）與 USDTWD；單一項目失敗只記入 Failures。
// 每個代號之前檢查 ctx：ctx 結束（排程步驟逾時）時停止，回傳已寫入的結果、尚未抓取的代號數與 ctx 的錯誤，
// 匯率也不再抓取。
func (j *Job) RunUS(ctx context.Context, today string) (RunResult, error) {
	var res RunResult
	syms, err := j.activeSymbols(ctx, "US")
	if err != nil {
		return res, err
	}
	for i, sym := range syms {
		if err := ctx.Err(); err != nil {
			res.Remaining = len(syms) - i
			return res, err
		}
		from, skip, err := j.priceFrom(ctx, "US", sym, today)
		if err != nil {
			return res, err
		}
		if skip {
			continue
		}
		ps, err := j.US.DailyClose(ctx, sym, from, today)
		if err != nil {
			res.Failures = append(res.Failures, Failure{"US", sym, errCode(err)})
			continue
		}
		n, err := j.Store.UpsertPrices(ctx, ps)
		if err != nil {
			res.Failures = append(res.Failures, Failure{"US", sym, "db"})
			continue
		}
		res.Written += n
	}

	if err := ctx.Err(); err != nil {
		return res, err
	}
	latest, ok, err := j.Store.LatestRateDate(ctx, "USDTWD")
	if err != nil {
		return res, err
	}
	from, err := fetchFrom(latest, ok, today)
	if err != nil {
		return res, err
	}
	if from <= today {
		rs, err := j.FX.FxDaily(ctx, from, today)
		if err != nil {
			res.Failures = append(res.Failures, Failure{"FX", "USDTWD", errCode(err)})
			return res, nil
		}
		n, err := j.Store.UpsertRates(ctx, rs)
		if err != nil {
			res.Failures = append(res.Failures, Failure{"FX", "USDTWD", "db"})
			return res, nil
		}
		res.Written += n
	}
	return res, nil
}

func (j *Job) priceFrom(ctx context.Context, mk, sym, today string) (from string, skip bool, err error) {
	latest, ok, err := j.Store.LatestPriceDate(ctx, mk, sym)
	if err != nil {
		return "", false, err
	}
	from, err = fetchFrom(latest, ok, today)
	if err != nil {
		return "", false, err
	}
	return from, from > today, nil
}

// RunTW 抓台股（active_symbols('TW')）；證交所與櫃買中心端點一次回傳全市場最新交易日，故只呼叫一次。
func (j *Job) RunTW(ctx context.Context, today string) (RunResult, error) {
	var res RunResult
	syms, err := j.activeSymbols(ctx, "TW")
	if err != nil {
		return res, err
	}
	if len(syms) == 0 {
		return res, nil
	}
	// 部分來源失敗時仍會回傳其他來源的結果：先寫入，再記一筆 "*" 失敗，且不逐一記 missing（缺漏可能只是來源失敗）。
	ps, listed, srcErr := j.TW.DailyClose(ctx, syms)
	if srcErr != nil {
		res.Failures = append(res.Failures, Failure{"TW", "*", errCode(srcErr)})
	}
	n, err := j.Store.UpsertPrices(ctx, ps)
	if err != nil {
		res.Failures = append(res.Failures, Failure{"TW", "*", "db"})
		return res, nil
	}
	res.Written = n
	if srcErr != nil {
		return res, nil
	}
	// 完全不在任何來源回應中的代號記為 missing，不默默略過；
	// 在回應中但當日無成交的代號沿用前一筆價格，不算失敗。
	for _, sym := range syms {
		if !slices.Contains(listed, sym) {
			res.Failures = append(res.Failures, Failure{"TW", sym, "missing"})
		}
	}
	return res, nil
}
