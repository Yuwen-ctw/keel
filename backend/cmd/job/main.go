// Command job 執行排程工作，例如：go run ./cmd/job -task=recurring [-today=2006-01-02]
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"time"

	"keel/internal/core/events"
	"keel/internal/core/recurring"
	"keel/internal/finance"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
)

func main() {
	task := flag.String("task", "", "要執行的工作：recurring")
	today := flag.String("today", clock.TodayTaipei(time.Now()), "以哪一天為今天（YYYY-MM-DD，預設為 Asia/Taipei 今天）")
	flag.Parse()

	if *task != "recurring" {
		log.Fatalf("未知的工作：-task 只能是 recurring")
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

	ev := &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}}
	svc := &recurring.Service{Pool: pool, Events: ev}
	res, err := svc.GenerateDue(ctx, *today)
	// 日誌只記錄筆數、範本 ID 與錯誤代碼，不記錄範本或草稿內容。
	log.Printf("recurring: today=%s created=%d failed=%d", *today, res.Created, res.Failed)
	for _, f := range res.Failures {
		log.Printf("recurring: failed template_id=%s code=%s", f.TemplateID, f.Code)
	}
	if err != nil {
		log.Printf("recurring: 執行失敗 code=%s", recurring.ErrorCode(err))
	}
	code := exitCode(res, err)
	pool.Close()
	os.Exit(code)
}

// exitCode 決定 job 的結束代碼：執行本身出錯，或有 invalid 以外的範本失敗 → 1。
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
