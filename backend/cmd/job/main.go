// Command job 執行排程工作，例如：go run ./cmd/job -task=daily|recurring|market-tw|snapshot|cleanup [-today=2006-01-02]
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/analytics/networth"
	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/core/recurring"
	"keel/internal/finance"
	"keel/internal/finance/reports"
	"keel/internal/market"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
)

func main() {
	task := flag.String("task", "", "要執行的工作：daily、recurring、market-tw、snapshot、cleanup")
	today := flag.String("today", clock.TodayTaipei(time.Now()), "以哪一天為今天（YYYY-MM-DD，預設為 Asia/Taipei 今天）")
	flag.Parse()

	switch *task {
	case "daily", "recurring", "market-tw", "snapshot", "cleanup":
	default:
		log.Fatalf("未知的工作：-task 只能是 daily、recurring、market-tw、snapshot 或 cleanup")
	}
	if _, err := time.Parse(time.DateOnly, *today); err != nil {
		log.Fatalf("-today 格式須為 YYYY-MM-DD")
	}

	ctx := context.Background()
	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("open db: %v", err)
	}

	mj := &market.Job{
		Pool:  pool,
		Store: &market.Store{Pool: pool},
		TW:    market.TWMulti{Sources: []market.TWSource{market.TWSE{}, market.TPEx{}}},
	}
	yahoo := market.Yahoo{}
	mj.US, mj.FX = yahoo, yahoo

	recurringStep := step{"recurring", func() bool { return exitCode(runRecurring(ctx, pool, *today)) == 0 }}
	usStep := step{"market-us", func() bool {
		return marketExitCode(runMarket("market-us", func() (market.RunResult, error) { return mj.RunUS(ctx, *today) })) == 0
	}}
	twStep := step{"market-tw", func() bool {
		return marketExitCode(runMarket("market-tw", func() (market.RunResult, error) { return mj.RunTW(ctx, *today) })) == 0
	}}
	snapshotStep := step{"snapshot", func() bool { return snapshotExitCode(runSnapshot(ctx, pool, *today)) == 0 }}

	var steps []step
	closeBlob := func() error { return nil }
	if *task == "daily" || *task == "cleanup" {
		var cleanupStep step
		cleanupStep, closeBlob = newCleanupStep(ctx, pool, os.Getenv)
		if *task == "cleanup" {
			steps = []step{cleanupStep}
		} else {
			// 價格更新後才補月底快照，避免因缺價格而延後。
			steps = []step{recurringStep, usStep, twStep, snapshotStep, cleanupStep}
		}
	} else {
		steps = []step{map[string]step{"recurring": recurringStep, "market-tw": twStep, "snapshot": snapshotStep}[*task]}
	}

	code := runSteps(steps)
	if err := closeBlob(); err != nil {
		log.Printf("關閉附件儲存: %v", err)
	}
	pool.Close()
	os.Exit(code)
}

// step 是排程工作的一個步驟；run 回傳該步驟是否成功（已依各自規則判定）。
type step struct {
	name string
	run  func() bool
}

// runSteps 依序執行全部步驟，不因失敗中斷；任一失敗回 1，否則 0。
// 每個步驟都可重複執行，失敗由下一次排程重試。
func runSteps(steps []step) int {
	code := 0
	for _, s := range steps {
		if !s.run() {
			log.Printf("%s: 步驟失敗", s.name)
			code = 1
		}
	}
	return code
}

// newCleanupStep 建立附件清理步驟。附件儲存設定有誤時只讓這個步驟失敗，不影響其他步驟：
//   - blob.Open 失敗（例如 BLOB_BUCKET 帶 gs://）
//   - 在 Cloud Run 工作中（有 CLOUD_RUN_JOB）卻沒設 BLOB_BUCKET：此時會清到容器內的空目錄，
//     資料列刪了、值區的檔案卻留著，必須回報失敗而不是默默成功。
func newCleanupStep(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string) (step, func() error) {
	noop := func() error { return nil }
	fail := func(msg string) (step, func() error) {
		return step{"cleanup", func() bool { log.Printf("cleanup: %s", msg); return false }}, noop
	}
	if getenv("CLOUD_RUN_JOB") != "" && getenv("BLOB_BUCKET") == "" {
		return fail("Cloud Run 工作未設定 BLOB_BUCKET，略過清理")
	}
	store, desc, closeFn, err := blob.Open(ctx, getenv)
	if err != nil {
		return fail("附件儲存設定錯誤：" + err.Error())
	}
	log.Printf("附件儲存：%s", desc)
	return step{"cleanup", func() bool { return runCleanup(ctx, pool, store) }}, closeFn
}

// runCleanup 對帳附件；查詢或列舉出錯、歸屬不一致或有檔案刪除失敗都視為失敗。
func runCleanup(ctx context.Context, pool *pgxpool.Pool, store blob.Store) bool {
	res, err := (&chat.Cleaner{Pool: pool, Blob: store}).Run(ctx, time.Now())
	if err != nil {
		log.Printf("cleanup: 執行失敗")
		return false
	}
	return res.OK()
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
