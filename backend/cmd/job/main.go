// Command job 執行每日排程：週期性草稿 → 美股與匯率 → 台股 → 月底淨值快照 → 附件清理。
// 每個步驟各有執行期限（見 stepTimeouts），前一步失敗或逾時不中斷後面的步驟；任一步驟失敗以 1 結束，
// 下一次執行即是重試。
// 用法：go run ./cmd/job [-today=2006-01-02]
package main

import (
	"context"
	"errors"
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
	today := flag.String("today", clock.TodayTaipei(time.Now()), "以哪一天為今天（YYYY-MM-DD，預設為 Asia/Taipei 今天）")
	flag.Parse()
	if _, err := time.Parse(time.DateOnly, *today); err != nil {
		log.Fatalf("-today 格式須為 YYYY-MM-DD")
	}

	ctx := context.Background()
	// 排程的批次查詢（例如月底快照估值）比 API 請求久，查詢逾時放寬為 5 分鐘。
	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"), db.WithStatementTimeout(5*time.Minute))
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	if err := db.CheckAppRole(ctx, pool); err != nil {
		log.Fatal(err)
	}

	mj := &market.Job{
		Pool:  pool,
		Store: &market.Store{Pool: pool},
		TW:    market.TWMulti{Sources: []market.TWSource{market.TWSE{}, market.TPEx{}}},
	}
	yahoo := market.Yahoo{}
	mj.US, mj.FX = yahoo, yahoo

	cleanupStep, closeBlob := newCleanupStep(ctx, pool, os.Getenv)
	// 價格更新後才補月底快照，避免因缺價格而延後。
	code := runSteps(ctx, []step{
		{"recurring", stepTimeouts["recurring"], func(ctx context.Context) bool {
			return recurringOK(runRecurring(ctx, pool, *today))
		}},
		{"market-us", stepTimeouts["market-us"], func(ctx context.Context) bool {
			return marketOK(runMarket("market-us", func() (market.RunResult, error) { return mj.RunUS(ctx, *today) }))
		}},
		{"market-tw", stepTimeouts["market-tw"], func(ctx context.Context) bool {
			return marketOK(runMarket("market-tw", func() (market.RunResult, error) { return mj.RunTW(ctx, *today) }))
		}},
		{"snapshot", stepTimeouts["snapshot"], func(ctx context.Context) bool {
			return snapshotOK(runSnapshot(ctx, pool, *today))
		}},
		cleanupStep,
	})
	if err := closeBlob(); err != nil {
		log.Printf("關閉附件儲存: %v", err)
	}
	pool.Close()
	os.Exit(code)
}

// stepTimeouts 是各步驟的執行期限，合計 14 分鐘，小於 Cloud Run 工作的 task-timeout（15 分鐘）：
// 任一步驟卡住（例如外部行情 API 很慢）只會讓該步驟逾時失敗，後面的步驟仍會執行。
var stepTimeouts = map[string]time.Duration{
	"recurring": 3 * time.Minute,
	"market-us": 4 * time.Minute,
	"market-tw": 2 * time.Minute,
	"snapshot":  3 * time.Minute,
	"cleanup":   2 * time.Minute,
}

// step 是排程工作的一個步驟；run 在 timeout 期限的 ctx 內執行，回傳該步驟是否成功（已依各自規則判定）。
type step struct {
	name    string
	timeout time.Duration
	run     func(ctx context.Context) bool
}

// runSteps 依序執行全部步驟，每個步驟各自以 context.WithTimeout 設定期限，不因失敗或逾時中斷；
// 任一失敗回 1，否則 0。每個步驟都可重複執行，失敗由下一次排程重試。
func runSteps(ctx context.Context, steps []step) int {
	code := 0
	for _, s := range steps {
		sctx, cancel := context.WithTimeout(ctx, s.timeout)
		ok := s.run(sctx)
		timedOut := errors.Is(sctx.Err(), context.DeadlineExceeded)
		cancel()
		if timedOut {
			log.Printf("%s: 步驟逾時（期限 %s）", s.name, s.timeout)
		}
		if !ok {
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
		return step{"cleanup", stepTimeouts["cleanup"], func(context.Context) bool { log.Printf("cleanup: %s", msg); return false }}, noop
	}
	if getenv("CLOUD_RUN_JOB") != "" && getenv("BLOB_BUCKET") == "" {
		return fail("Cloud Run 工作未設定 BLOB_BUCKET，略過清理")
	}
	store, desc, closeFn, err := blob.Open(ctx, getenv)
	if err != nil {
		return fail("附件儲存設定錯誤：" + err.Error())
	}
	log.Printf("附件儲存：%s", desc)
	return step{"cleanup", stepTimeouts["cleanup"], func(ctx context.Context) bool { return runCleanup(ctx, pool, store) }}, closeFn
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
	ev := &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}, networth.RevisionModule{Valuer: &reports.Service{Pool: pool}}}}
	svc := &recurring.Service{Pool: pool, Events: ev}
	res, err := svc.GenerateDue(ctx, today)
	// 日誌只記錄筆數、範本 ID 與錯誤代碼，不記錄範本或草稿內容。
	log.Printf("recurring: today=%s created=%d failed=%d remaining=%d", today, res.Created, res.Failed, res.Remaining)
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
	log.Printf("%s: written=%d failed=%d remaining=%d", name, res.Written, len(res.Failures), res.Remaining)
	for _, f := range res.Failures {
		log.Printf("%s: failed market=%s symbol=%s code=%s", name, f.Market, f.Symbol, f.Code)
	}
	if err != nil {
		log.Printf("%s: 執行失敗", name)
	}
	return res, err
}

// recurringOK：執行本身出錯，或有 invalid 以外的範本失敗即為失敗。
// invalid（例如範本引用的分類已封存）是使用者資料的問題，只記錄、不讓每天的排程都變成失敗。
func recurringOK(res recurring.GenerateResult, err error) bool {
	if err != nil {
		return false
	}
	for _, f := range res.Failures {
		if f.Code != "invalid" {
			return false
		}
	}
	return true
}

// marketOK：價格工作執行本身出錯，或任何代號失敗即為失敗。
func marketOK(res market.RunResult, err error) bool {
	return err == nil && len(res.Failures) == 0
}

// snapshotOK：執行出錯或有使用者失敗即為失敗；缺價格而延後不算失敗。
func snapshotOK(res networth.CaptureResult, err error) bool {
	return err == nil && res.Failed == 0
}
