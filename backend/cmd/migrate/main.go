// Command migrate 以 MIGRATE_DATABASE_URL（資料表擁有者 keel_owner）執行內嵌的資料庫 migration 後結束。
// 只在部署時執行（Cloud Run 工作 keel-migrate、本機 scripts/dev-api.sh）；對外的 API 不持有擁有者的連線字串。
// 用法：MIGRATE_DATABASE_URL=postgres://keel_owner:...@host/keel go run ./cmd/migrate
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"keel/internal/diet/tfda"
	"keel/internal/platform/db"
)

// timeout 是整次 migration 的上限；須小於 Cloud Run 工作 keel-migrate 的逾時設定。
const timeout = 4 * time.Minute

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := run(ctx, os.Getenv); err != nil {
		log.Fatalf("migrate: %v", err)
	}
	log.Printf("migrate: 完成")
}

func run(ctx context.Context, getenv func(string) string) error {
	url := getenv("MIGRATE_DATABASE_URL")
	if url == "" {
		return errors.New("MIGRATE_DATABASE_URL 未設定")
	}
	if err := db.Migrate(ctx, url); err != nil {
		return err
	}
	return syncTFDA(ctx, url)
}

// syncTFDA 把嵌入的衛福部食品同步到資料庫（同一個交易，失敗整批不生效）。
func syncTFDA(ctx context.Context, url string) error {
	foods, err := tfda.Embedded()
	if err != nil {
		return err
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return fmt.Errorf("連線資料庫失敗：%w", err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	res, err := tfda.Sync(ctx, tx, foods)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	log.Printf("migrate: 衛福部食品 新增 %d、更新 %d、停用 %d", res.Added, res.Updated, res.Archived)
	return nil
}
