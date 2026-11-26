package main

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"keel/internal/platform/testdb"
	"keel/migrations"
)

func TestRun_RequiresURL(t *testing.T) {
	err := run(context.Background(), func(string) string { return "" })
	testdb.Require(t, err != nil, "missing MIGRATE_DATABASE_URL should fail")
}

// 在已套用全部 migration 的測試資料庫上以 keel_owner 再跑一次，應成功且不做任何變更。
func TestRun_MigratesAsOwner(t *testing.T) {
	cfg := testdb.New(t).Config().ConnConfig
	url := fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database)
	err := run(context.Background(), func(k string) string {
		if k == "MIGRATE_DATABASE_URL" {
			return url
		}
		return ""
	})
	testdb.Require(t, err == nil, "migrate: %v", err)
}

// 0020 加上 chat.conversations.model：既有對話以最新一筆回覆用量的模型回填，沒有回覆用量的用預設模型。
func TestMigration0020_BackfillsConversationModel(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	cfg := pool.Config().ConnConfig
	ownerCfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database))
	testdb.Require(t, err == nil, "parse owner url: %v", err)
	sqlDB := stdlib.OpenDB(*ownerCfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	testdb.Require(t, err == nil, "provider: %v", err)
	_, err = provider.DownTo(ctx, 19)
	testdb.Require(t, err == nil, "down to 19: %v", err)

	// 用管理者連線植入資料（不受 RLS 限制）。
	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)
	uid := testdb.NewUser(t, pool)
	newConv := func() uuid.UUID {
		var id uuid.UUID
		err := su.QueryRow(ctx, `INSERT INTO chat.conversations (user_id) VALUES ($1) RETURNING id`, uid).Scan(&id)
		testdb.Require(t, err == nil, "insert conversation: %v", err)
		return id
	}
	usage := func(conv uuid.UUID, kind, model string, ago int) {
		_, err := su.Exec(ctx,
			`INSERT INTO chat.llm_usage (user_id, conversation_id, kind, model, created_at)
			 VALUES ($1, $2, $3, $4, now() - make_interval(secs => $5))`, uid, conv, kind, model, ago)
		testdb.Require(t, err == nil, "insert usage: %v", err)
	}
	a, b, c := newConv(), newConv(), newConv()
	usage(a, "reply", "x", 30)
	usage(a, "reply", "y", 20)
	usage(a, "title", "z", 10)
	usage(b, "title", "z", 10)

	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up: %v", err)

	model := func(id uuid.UUID) string {
		var m string
		err := su.QueryRow(ctx, `SELECT model FROM chat.conversations WHERE id = $1`, id).Scan(&m)
		testdb.Require(t, err == nil, "read model: %v", err)
		return m
	}
	testdb.Require(t, model(a) == "y", "A 應取最新回覆模型 y，got %q", model(a))
	testdb.Require(t, model(b) == "gemini-3.5-flash-lite", "B got %q", model(b))
	testdb.Require(t, model(c) == "gemini-3.5-flash-lite", "C got %q", model(c))

	var nullable string
	err = su.QueryRow(ctx,
		`SELECT is_nullable FROM information_schema.columns WHERE table_schema = 'chat' AND table_name = 'conversations' AND column_name = 'model'`).Scan(&nullable)
	testdb.Require(t, err == nil && nullable == "NO", "model 應為 NOT NULL: %v %q", err, nullable)
	_, err = su.Exec(ctx, `INSERT INTO chat.conversations (user_id, model) VALUES ($1, '')`, uid)
	var pgErr *pgconn.PgError
	testdb.Require(t, errors.As(err, &pgErr) && pgErr.Code == "23514", "空字串應違反 CHECK: %v", err)
}
