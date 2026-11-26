package market_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/market"
	"keel/internal/platform/testdb"
)

type fakeUS struct {
	calls  map[string][2]string
	fail   map[string]error
	onCall func() // 每次呼叫時執行（例如模擬步驟逾時而取消 context）
}

func (f *fakeUS) DailyClose(_ context.Context, sym, from, to string) ([]market.Price, error) {
	if f.onCall != nil {
		f.onCall()
	}
	if f.calls == nil {
		f.calls = map[string][2]string{}
	}
	f.calls[sym] = [2]string{from, to}
	if err := f.fail[sym]; err != nil {
		return nil, err
	}
	return []market.Price{{Market: "US", Symbol: sym, Date: to, Close: d("100"), Source: "fake"}}, nil
}

type fakeFX struct{ from, to string }

func (f *fakeFX) FxDaily(_ context.Context, from, to string) ([]market.Rate, error) {
	f.from, f.to = from, to
	return []market.Rate{{Pair: "USDTWD", Date: to, Rate: d("31.5"), Source: "fake"}}, nil
}

type fakeTW struct {
	got     []string
	skip    map[string]bool // 模擬證交所回應中沒有的代號（如上櫃債券 ETF）
	noTrade map[string]bool // 模擬回應中有此代號、但收盤價為 "--"（當日無成交）
	err     error           // 模擬部分來源失敗：仍回傳價格，並帶錯誤
}

func (f *fakeTW) DailyClose(_ context.Context, syms []string) ([]market.Price, []string, error) {
	f.got = syms
	var out []market.Price
	var listed []string
	for _, s := range syms {
		if f.skip[s] {
			continue
		}
		listed = append(listed, s)
		if f.noTrade[s] {
			continue
		}
		out = append(out, market.Price{Market: "TW", Symbol: s, Date: "2026-11-18", Close: d("50"), Source: "fake"})
	}
	return out, listed, f.err
}

// addHolding 為新使用者建立證券帳戶與標的，並依序寫入已入帳的交易（股數為 qtys）。
func addHolding(t *testing.T, pool *pgxpool.Pool, mk, sym string, qtys ...string) {
	t.Helper()
	ctx := context.Background()
	uid := testdb.NewUser(t, pool)
	cur := map[string]string{"TW": "TWD", "US": "USD"}[mk]
	mode := map[string]string{"TW": "holdings", "US": "account"}[mk]
	tx, err := pool.Begin(ctx)
	testdb.Require(t, err == nil, "begin: %v", err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, uid.String())
	testdb.Require(t, err == nil, "set uid: %v", err)
	var acct, inst uuid.UUID
	err = tx.QueryRow(ctx, `INSERT INTO finance.accounts (user_id, name, type, currency, basket_mode)
VALUES ($1,'證券','brokerage',$2,$3) RETURNING id`, uid, cur, mode).Scan(&acct)
	testdb.Require(t, err == nil, "insert account: %v", err)
	err = tx.QueryRow(ctx, `INSERT INTO finance.instruments (user_id, symbol, market, currency, asset_class)
VALUES ($1,$2,$3,$4,'equity') RETURNING id`, uid, sym, mk, cur).Scan(&inst)
	testdb.Require(t, err == nil, "insert instrument: %v", err)
	for _, q := range qtys {
		var ev uuid.UUID
		err = tx.QueryRow(ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on, confirmed_at)
VALUES ($1,'general','confirmed','2026-11-01',now()) RETURNING id`, uid).Scan(&ev)
		testdb.Require(t, err == nil, "insert event: %v", err)
		_, err = tx.Exec(ctx, `INSERT INTO finance.investment_trades (user_id, event_id, account_id, instrument_id, quantity, price)
VALUES ($1,$2,$3,$4,$5::numeric,100)`, uid, ev, acct, inst, q)
		testdb.Require(t, err == nil, "insert trade: %v", err)
	}
	testdb.Require(t, tx.Commit(ctx) == nil, "commit")
}

func newJob(pool *pgxpool.Pool) (*market.Job, *fakeUS, *fakeFX, *fakeTW) {
	us, fx, tw := &fakeUS{}, &fakeFX{}, &fakeTW{}
	return &market.Job{Pool: pool, Store: &market.Store{Pool: pool}, US: us, FX: fx, TW: tw}, us, fx, tw
}

func TestRunUS_RefetchesLast7DaysFromLatest(t *testing.T) {
	pool := testdb.New(t)
	addHolding(t, pool, "US", "VT", "10")
	j, us, fx, _ := newJob(pool)
	_, err := j.Store.UpsertPrices(context.Background(), []market.Price{{Market: "US", Symbol: "VT", Date: "2026-11-14", Close: d("90"), Source: "x"}})
	testdb.Require(t, err == nil, "%v", err)
	_, err = j.Store.UpsertRates(context.Background(), []market.Rate{{Pair: "USDTWD", Date: "2026-11-16", Rate: d("31"), Source: "x"}})
	testdb.Require(t, err == nil, "%v", err)
	res, err := j.RunUS(context.Background(), "2026-11-18")
	testdb.Require(t, err == nil && len(res.Failures) == 0, "err=%v res=%+v", err, res)
	testdb.Require(t, us.calls["VT"] == [2]string{"2026-11-07", "2026-11-18"}, "calls=%v", us.calls)
	testdb.Require(t, fx.from == "2026-11-09" && fx.to == "2026-11-18", "fx=%+v", fx)
	testdb.Require(t, res.Written == 2, "written=%d", res.Written)
}

func TestRunUS_NoHistoryStarts30DaysBack(t *testing.T) {
	pool := testdb.New(t)
	addHolding(t, pool, "US", "VT", "10")
	j, us, fx, _ := newJob(pool)
	_, err := j.RunUS(context.Background(), "2026-11-18")
	testdb.Require(t, err == nil, "%v", err)
	testdb.Require(t, us.calls["VT"] == [2]string{"2026-10-19", "2026-11-18"}, "calls=%v", us.calls)
	testdb.Require(t, fx.from == "2026-10-19", "fx=%+v", fx)
}

func TestRunUS_UpToDateStillRefetchesAndOverwritesLastDay(t *testing.T) {
	pool := testdb.New(t)
	addHolding(t, pool, "US", "VT", "10")
	j, us, _, _ := newJob(pool)
	// 盤中存下的 11-18 價格 90，重跑後應被 fake 回傳的 100 覆蓋。
	_, err := j.Store.UpsertPrices(context.Background(), []market.Price{{Market: "US", Symbol: "VT", Date: "2026-11-18", Close: d("90"), Source: "x"}})
	testdb.Require(t, err == nil, "%v", err)
	_, err = j.RunUS(context.Background(), "2026-11-18")
	testdb.Require(t, err == nil, "%v", err)
	testdb.Require(t, us.calls["VT"] == [2]string{"2026-11-11", "2026-11-18"}, "calls=%v", us.calls)
	var got string
	err = pool.QueryRow(context.Background(), `SELECT close::text FROM market.prices WHERE symbol = 'VT' AND date = '2026-11-18'`).Scan(&got)
	testdb.Require(t, err == nil && d(got).Equal(d("100")), "close=%s err=%v", got, err)
}

func TestRunUS_OneSymbolFailsOthersWritten(t *testing.T) {
	pool := testdb.New(t)
	addHolding(t, pool, "US", "VT", "10")
	addHolding(t, pool, "US", "BWX", "10")
	j, us, _, _ := newJob(pool)
	us.fail = map[string]error{"VT": &market.HTTPError{Status: 500}}
	res, err := j.RunUS(context.Background(), "2026-11-18")
	testdb.Require(t, err == nil, "%v", err)
	testdb.Require(t, res.Written > 0, "written=%d", res.Written)
	want := []market.Failure{{Market: "US", Symbol: "VT", Code: "http_500"}}
	testdb.Require(t, slices.Equal(res.Failures, want), "failures=%+v", res.Failures)
	_, ok, _ := j.Store.LatestPriceDate(context.Background(), "US", "BWX")
	testdb.Require(t, ok, "BWX 應已寫入")
	_, ok, _ = j.Store.LatestPriceDate(context.Background(), "US", "VT")
	testdb.Require(t, !ok, "VT 不應寫入")
}

func TestRunUS_HTTPAndParseCodes(t *testing.T) {
	pool := testdb.New(t)
	addHolding(t, pool, "US", "VT", "10")
	addHolding(t, pool, "US", "BWX", "10")
	j, us, _, _ := newJob(pool)
	us.fail = map[string]error{"VT": &market.HTTPError{Status: 429}, "BWX": market.ErrParse}
	res, err := j.RunUS(context.Background(), "2026-11-18")
	testdb.Require(t, err == nil, "%v", err)
	want := []market.Failure{{Market: "US", Symbol: "BWX", Code: "parse"}, {Market: "US", Symbol: "VT", Code: "http_429"}}
	testdb.Require(t, slices.Equal(res.Failures, want), "failures=%+v", res.Failures)
}

func TestRunTW_WritesOnlyHeldSymbols(t *testing.T) {
	pool := testdb.New(t)
	addHolding(t, pool, "TW", "006208", "10")
	addHolding(t, pool, "TW", "2330", "10", "-10")
	addHolding(t, pool, "US", "VT", "10")
	j, _, _, tw := newJob(pool)
	res, err := j.RunTW(context.Background(), "2026-11-18")
	testdb.Require(t, err == nil && len(res.Failures) == 0, "err=%v res=%+v", err, res)
	testdb.Require(t, slices.Equal(tw.got, []string{"006208"}) && res.Written == 1, "got=%v written=%d", tw.got, res.Written)
	_, ok, _ := j.Store.LatestPriceDate(context.Background(), "TW", "2330")
	testdb.Require(t, !ok, "已出清的標的不應寫入")
}

// 證交所回應中沒有的代號（如上櫃的 00679B）不可默默略過：記為 missing，讓排程以失敗結束。
func TestRunTW_MissingSymbolsRecorded(t *testing.T) {
	pool := testdb.New(t)
	addHolding(t, pool, "TW", "006208", "10")
	addHolding(t, pool, "TW", "00679B", "10")
	addHolding(t, pool, "TW", "00687B", "10")
	j, _, _, tw := newJob(pool)
	tw.skip = map[string]bool{"00679B": true, "00687B": true}
	res, err := j.RunTW(context.Background(), "2026-11-18")
	testdb.Require(t, err == nil, "%v", err)
	testdb.Require(t, res.Written == 1, "written=%d", res.Written)
	want := []market.Failure{{Market: "TW", Symbol: "00679B", Code: "missing"}, {Market: "TW", Symbol: "00687B", Code: "missing"}}
	testdb.Require(t, slices.Equal(res.Failures, want), "failures=%+v", res.Failures)
}

// 回應中有此代號但當日無成交（收盤價 "--"）不是缺漏：沿用前一筆價格，不記失敗；完全不在回應中的才記 missing。
func TestRunTW_NoTradeIsNotMissing(t *testing.T) {
	pool := testdb.New(t)
	addHolding(t, pool, "TW", "006208", "10")
	addHolding(t, pool, "TW", "00692", "10")
	addHolding(t, pool, "TW", "00679B", "10")
	j, _, _, tw := newJob(pool)
	tw.noTrade = map[string]bool{"00692": true}
	tw.skip = map[string]bool{"00679B": true}
	res, err := j.RunTW(context.Background(), "2026-11-18")
	testdb.Require(t, err == nil, "%v", err)
	testdb.Require(t, res.Written == 1, "written=%d", res.Written)
	want := []market.Failure{{Market: "TW", Symbol: "00679B", Code: "missing"}}
	testdb.Require(t, slices.Equal(res.Failures, want), "failures=%+v", res.Failures)
}

// 部分台股來源失敗（如櫃買中心逾時）時，仍寫入其他來源的價格，並記一筆 "*" 失敗；不再逐一記 missing。
func TestRunTW_PartialSourceFailureWritesPricesAndRecordsFailure(t *testing.T) {
	pool := testdb.New(t)
	addHolding(t, pool, "TW", "006208", "10")
	addHolding(t, pool, "TW", "00679B", "10")
	j, _, _, tw := newJob(pool)
	tw.skip = map[string]bool{"00679B": true}
	tw.err = &market.HTTPError{Status: 503}
	res, err := j.RunTW(context.Background(), "2026-11-18")
	testdb.Require(t, err == nil, "%v", err)
	testdb.Require(t, res.Written == 1, "written=%d", res.Written)
	want := []market.Failure{{Market: "TW", Symbol: "*", Code: "http_503"}}
	testdb.Require(t, slices.Equal(res.Failures, want), "failures=%+v", res.Failures)
}

func TestRunUS_StaleHistoryOlderThan30DaysStartsFromLatestMinus7(t *testing.T) {
	pool := testdb.New(t)
	addHolding(t, pool, "US", "VT", "10")
	j, us, fx, _ := newJob(pool)
	// 最新資料比 today-30 還舊（停機 45 天）：不可留下缺口。
	_, err := j.Store.UpsertPrices(context.Background(), []market.Price{{Market: "US", Symbol: "VT", Date: "2026-10-04", Close: d("90"), Source: "x"}})
	testdb.Require(t, err == nil, "%v", err)
	_, err = j.Store.UpsertRates(context.Background(), []market.Rate{{Pair: "USDTWD", Date: "2026-10-04", Rate: d("31"), Source: "x"}})
	testdb.Require(t, err == nil, "%v", err)
	_, err = j.RunUS(context.Background(), "2026-11-18")
	testdb.Require(t, err == nil, "%v", err)
	testdb.Require(t, us.calls["VT"] == [2]string{"2026-09-27", "2026-11-18"}, "calls=%v", us.calls)
	testdb.Require(t, fx.from == "2026-09-27", "fx=%+v", fx)
}

// context 結束（排程步驟逾時）時不再抓下一個代號與匯率。
func TestRunUS_StopsBetweenSymbolsWhenContextDone(t *testing.T) {
	pool := testdb.New(t)
	addHolding(t, pool, "US", "AAA", "10")
	addHolding(t, pool, "US", "BBB", "10")
	j, us, fx, _ := newJob(pool)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	us.onCall = cancel
	res, err := j.RunUS(ctx, "2026-11-18")
	testdb.Require(t, errors.Is(err, context.Canceled), "err=%v", err)
	testdb.Require(t, len(us.calls) == 1, "calls=%v", us.calls)
	testdb.Require(t, fx.from == "", "fx should not be fetched: %+v", fx)
	testdb.Require(t, res.Remaining == 1, "remaining=%d", res.Remaining)
}
