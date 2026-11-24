// Command job 執行排程工作，例如：go run ./cmd/job -task=daily|market-tw|recurring|snapshot [-today=2006-01-02]
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/analytics/networth"
	"keel/internal/core/events"
	"keel/internal/core/recurring"
	"keel/internal/finance"
	"keel/internal/finance/reports"
	"keel/internal/market"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
)

func main() {
	task := flag.String("task", "", "要執行的工作：recurring、daily、market-tw、snapshot")
	today := flag.String("today", clock.TodayTaipei(time.Now()), "以哪一天為今天（YYYY-MM-DD，預設為 Asia/Taipei 今天）")
	flag.Parse()

	if *task != "recurring" && *task != "daily" && *task != "market-tw" && *task != "snapshot" {
		log.Fatalf("未知的工作：-task 只能是 recurring、daily、market-tw 或 snapshot")
	}
	if _, err := time.Parse(time.DateOnly, *today); err != nil {
		log.Fatalf("-today 格式須為 YYYY-MM-DD")
	}

	ctx := context.Background()
	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer pool.Close()

	mj := &market.Job{
		Pool:  pool,
		Store: &market.Store{Pool: pool},
		TW:    market.TWMulti{Sources: []market.TWSource{market.TWSE{}, market.TPEx{}}},
	}
	yahoo := market.Yahoo{}
	mj.US, mj.FX = yahoo, yahoo

	var code int
	switch *task {
	case "recurring":
		res, err := runRecurring(ctx, pool, *today)
		code = exitCode(res, err)
	case "daily":
		res, err := runRecurring(ctx, pool, *today)
		mres, merr := runMarket("market-us", func() (market.RunResult, error) { return mj.RunUS(ctx, *today) })
		code = dailyExitCode(res, err, mres, merr)
		// 價格更新後才補月底快照，避免因缺價格而延後。
		if sc := snapshotExitCode(runSnapshot(ctx, pool, *today)); sc != 0 {
			code = sc
		}
	case "snapshot":
		code = snapshotExitCode(runSnapshot(ctx, pool, *today))
	case "market-tw":
		mres, merr := runMarket("market-tw", func() (market.RunResult, error) { return mj.RunTW(ctx, *today) })
		code = marketExitCode(mres, merr)
	}
	pool.Close()
	os.Exit(code)
}

func runRecurring(ctx context.Context, pool *pgxpool.Pool, today string) (recurring.GenerateResult, error) {
	ev := &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}}
	svc := &recurring.Service{Pool: pool, Events: ev}
	res, err := svc.GenerateDue(ctx, today)
	// 日誌只記錄筆數、範本 ID 與錯誤代碼，不記錄範本或草稿內容。
	log.Printf("recurring: today=%s created=%d failed=%d", today, res.Created, res.Failed)
	for _, f := range res.Failures {
		log.Printf("recurring: failed template_id=%s code=%s", f.TemplateID, f.Code)
	}
	if err != nil {
		log.Printf("recurring: 執行失敗 code=%s", recurring.ErrorCode(err))
	}
	return res, err
}

// runSnapshot 補產生月底淨值快照；日誌只記錄筆數。
func runSnapshot(ctx context.Context, pool *pgxpool.Pool, today string) (networth.CaptureResult, error) {
	svc := &networth.Service{Pool: pool, Valuer: &reports.Service{Pool: pool}}
	res, err := svc.CaptureMonthEnds(ctx, today)
	log.Printf("snapshot: today=%s created=%d skipped=%d deferred=%d failed=%d", today, res.Created, res.Skipped, res.Deferred, res.Failed)
	if err != nil {
		log.Printf("snapshot: 執行失敗")
	}
	return res, err
}

// runMarket 執行價格工作並記錄；日誌只含工作名稱、寫入筆數，以及失敗的市場、代號與代碼。
func runMarket(name string, run func() (market.RunResult, error)) (market.RunResult, error) {
	res, err := run()
	log.Printf("%s: written=%d failed=%d", name, res.Written, len(res.Failures))
	for _, f := range res.Failures {
		log.Printf("%s: failed market=%s symbol=%s code=%s", name, f.Market, f.Symbol, f.Code)
	}
	if err != nil {
		log.Printf("%s: 執行失敗", name)
	}
	return res, err
}

// exitCode 決定週期性草稿的結束代碼：執行本身出錯，或有 invalid 以外的範本失敗 → 1。
// invalid（例如範本引用的分類已封存）是使用者資料的問題，只記錄、不讓每天的排程都變成失敗。
func exitCode(res recurring.GenerateResult, err error) int {
	if err != nil {
		return 1
	}
	for _, f := range res.Failures {
		if f.Code != "invalid" {
			return 1
		}
	}
	return 0
}

// marketExitCode：價格工作執行本身出錯，或任何代號失敗 → 1。
func marketExitCode(res market.RunResult, err error) int {
	if err != nil || len(res.Failures) > 0 {
		return 1
	}
	return 0
}

// snapshotExitCode：執行出錯或有使用者失敗 → 1；缺價格而延後不算失敗。
func snapshotExitCode(res networth.CaptureResult, err error) int {
	if err != nil || res.Failed > 0 {
		return 1
	}
	return 0
}

// dailyExitCode：週期性草稿與價格工作任一方要求失敗就是 1。
func dailyExitCode(rec recurring.GenerateResult, recErr error, mk market.RunResult, mkErr error) int {
	if exitCode(rec, recErr) != 0 || marketExitCode(mk, mkErr) != 0 {
		return 1
	}
	return 0
}
