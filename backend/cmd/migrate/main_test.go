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

// 0021 刪除已封存對話與其訊息：用量保留且三個 ID 清為 NULL，相關事件保留；archived 欄位移除，FORCE RLS 恢復。
func TestMigration0021_DeletesArchivedKeepsUsage(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	cfg := pool.Config().ConnConfig
	ownerCfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database))
	testdb.Require(t, err == nil, "parse owner url: %v", err)
	sqlDB := stdlib.OpenDB(*ownerCfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	testdb.Require(t, err == nil, "provider: %v", err)
	_, err = provider.DownTo(ctx, 20)
	testdb.Require(t, err == nil, "down to 20: %v", err)

	// 用管理者連線植入資料（不受 RLS 限制）。
	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)
	uid := testdb.NewUser(t, pool)
	newConv := func(archived bool) uuid.UUID {
		var id uuid.UUID
		err := su.QueryRow(ctx, `INSERT INTO chat.conversations (user_id, model, archived) VALUES ($1, 'm', $2) RETURNING id`, uid, archived).Scan(&id)
		testdb.Require(t, err == nil, "insert conversation: %v", err)
		return id
	}
	newMsg := func(conv uuid.UUID, seq int, role string) uuid.UUID {
		var id uuid.UUID
		err := su.QueryRow(ctx,
			`INSERT INTO chat.messages (user_id, conversation_id, seq, role, content) VALUES ($1, $2, $3, $4, 'x') RETURNING id`,
			uid, conv, seq, role).Scan(&id)
		testdb.Require(t, err == nil, "insert message: %v", err)
		return id
	}
	a, b := newConv(true), newConv(false)
	userMsg, asstMsg := newMsg(a, 1, "user"), newMsg(a, 2, "assistant")
	newMsg(b, 1, "user")
	var usageID, eventID uuid.UUID
	err = su.QueryRow(ctx,
		`INSERT INTO chat.llm_usage (user_id, conversation_id, user_message_id, assistant_message_id, kind, model, prompt_tokens)
		 VALUES ($1, $2, $3, $4, 'reply', 'm', 100) RETURNING id`, uid, a, userMsg, asstMsg).Scan(&usageID)
	testdb.Require(t, err == nil, "insert usage: %v", err)
	err = su.QueryRow(ctx,
		`INSERT INTO core.events (user_id, kind, status, occurred_on, source_type, source_ref)
		 VALUES ($1, 'general', 'draft', current_date, 'chat', $2) RETURNING id`, uid, userMsg.String()).Scan(&eventID)
	testdb.Require(t, err == nil, "insert event: %v", err)

	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up: %v", err)

	count := func(q string, args ...any) int {
		var n int
		err := su.QueryRow(ctx, q, args...).Scan(&n)
		testdb.Require(t, err == nil, "count %q: %v", q, err)
		return n
	}
	testdb.Require(t, count(`SELECT count(*) FROM chat.conversations WHERE id = $1`, a) == 0, "封存對話 A 應已刪除")
	testdb.Require(t, count(`SELECT count(*) FROM chat.messages WHERE conversation_id = $1`, a) == 0, "A 的訊息應已刪除")
	testdb.Require(t, count(`SELECT count(*) FROM chat.conversations WHERE id = $1`, b) == 1, "一般對話 B 應保留")
	testdb.Require(t, count(`SELECT count(*) FROM chat.messages WHERE conversation_id = $1`, b) == 1, "B 的訊息應保留")
	testdb.Require(t, count(`SELECT count(*) FROM chat.llm_usage WHERE id = $1
		AND conversation_id IS NULL AND user_message_id IS NULL AND assistant_message_id IS NULL AND prompt_tokens = 100`, usageID) == 1,
		"A 的用量應保留且三個 ID 為 NULL")
	testdb.Require(t, count(`SELECT count(*) FROM core.events WHERE id = $1 AND status = 'draft'`, eventID) == 1, "草稿事件應保留")
	testdb.Require(t, count(`SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'chat' AND table_name = 'conversations' AND column_name = 'archived'`) == 0, "archived 欄位應已移除")
	testdb.Require(t, count(`SELECT count(*) FROM pg_class
		WHERE oid IN ('chat.conversations'::regclass, 'chat.messages'::regclass, 'chat.llm_usage'::regclass)
		AND relforcerowsecurity`) == 3, "三表應恢復 FORCE RLS")

	// Down：已清為 NULL 的用量列刪除，archived 欄位加回；之後可再 Up。
	_, err = provider.DownTo(ctx, 20)
	testdb.Require(t, err == nil, "down to 20 again: %v", err)
	testdb.Require(t, count(`SELECT count(*) FROM chat.llm_usage WHERE id = $1`, usageID) == 0, "Down 應刪除 NULL 用量列")
	testdb.Require(t, count(`SELECT count(*) FROM chat.conversations WHERE id = $1 AND NOT archived`, b) == 1, "Down 應加回 archived")
	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up again: %v", err)
}
