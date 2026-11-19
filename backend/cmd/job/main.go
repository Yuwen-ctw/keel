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
	// 日誌只記錄筆數，不記錄範本或草稿內容。
	log.Printf("recurring: today=%s created=%d failed=%d", *today, res.Created, res.Failed)
	if err != nil {
		log.Printf("recurring: 執行失敗")
		pool.Close()
		os.Exit(1)
	}
	if res.Failed > 0 {
		pool.Close()
		os.Exit(1)
	}
}
