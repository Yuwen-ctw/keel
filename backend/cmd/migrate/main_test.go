package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"keel/internal/platform/db"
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

// 0021 放寬 llm_usage 的 WITH CHECK：keel_app 可寫入 conversation_id 為 NULL 的用量（所屬對話已刪除），
// 仍拒絕別人的 conversation_id；Down 恢復 0019 的政策。
func TestMigration0021_UsagePolicyAllowsNullConversation(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	a, b := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	insert := func(uid uuid.UUID, conv *uuid.UUID) error {
		return db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx,
				`INSERT INTO chat.llm_usage (user_id, conversation_id, kind, model, prompt_tokens) VALUES ($1, $2, 'title', 'm', 1)`, uid, conv)
			return err
		})
	}
	var conv uuid.UUID
	err := db.WithUserTx(ctx, pool, a, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO chat.conversations (user_id, model) VALUES ($1, 'm') RETURNING id`, a).Scan(&conv)
	})
	testdb.Require(t, err == nil, "insert conversation: %v", err)

	err = insert(a, nil)
	testdb.Require(t, err == nil, "NULL conversation_id 應可寫入: %v", err)
	testdb.Require(t, insert(a, &conv) == nil, "自己的對話應可寫入")
	err = insert(b, &conv)
	var pgErr *pgconn.PgError
	testdb.Require(t, errors.As(err, &pgErr) && pgErr.Code == "42501", "別人的對話應被 WITH CHECK 拒絕: %v", err)

	cfg := pool.Config().ConnConfig
	ownerCfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database))
	testdb.Require(t, err == nil, "parse owner url: %v", err)
	sqlDB := stdlib.OpenDB(*ownerCfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	testdb.Require(t, err == nil, "provider: %v", err)
	_, err = provider.DownTo(ctx, 20)
	testdb.Require(t, err == nil, "down to 20: %v", err)
	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)
	var check string
	err = su.QueryRow(ctx, `SELECT with_check FROM pg_policies WHERE schemaname = 'chat' AND tablename = 'llm_usage' AND policyname = 'llm_usage_isolation'`).Scan(&check)
	testdb.Require(t, err == nil && !strings.Contains(check, "IS NULL") && strings.Contains(check, "EXISTS"), "Down 應恢復 0019 政策: %v %q", err, check)
	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up again: %v", err)
}

// 0029 刪除指標資料表；仍為草稿且含 metric_ 操作的設定變更改為已捨棄，其他事件不動。Down 重建空表。
func TestMigration0029_RemovesMetrics(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	cfg := pool.Config().ConnConfig
	ownerCfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database))
	testdb.Require(t, err == nil, "parse owner url: %v", err)
	sqlDB := stdlib.OpenDB(*ownerCfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	testdb.Require(t, err == nil, "provider: %v", err)
	_, err = provider.DownTo(ctx, 28)
	testdb.Require(t, err == nil, "down to 28: %v", err)

	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)
	uid := testdb.NewUser(t, pool)
	insert := func(status, content string) uuid.UUID {
		var id uuid.UUID
		confirmed := "NULL"
		if status == "confirmed" {
			confirmed = "now()"
		}
		err := su.QueryRow(ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on, confirmed_at, content)
			VALUES ($1, 'settings_change', $2, current_date, `+confirmed+`, $3::jsonb) RETURNING id`, uid, status, content).Scan(&id)
		testdb.Require(t, err == nil, "insert event: %v", err)
		return id
	}
	cContent := `{"ops":[{"op":"metric_create","definition":{"kind":"ratio","name":"儲蓄率"}}],"metrics":{}}`
	a := insert("draft", fmt.Sprintf(`{"ops":[{"op":"metric_archive","id":%q}]}`, uuid.New()))
	b := insert("draft", fmt.Sprintf(`{"ops":[{"op":"category_rename","id":%q,"name":"x"}]}`, uuid.New()))
	c := insert("confirmed", cContent)

	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up: %v", err)

	status := func(id uuid.UUID) string {
		var s string
		testdb.Require(t, su.QueryRow(ctx, `SELECT status FROM core.events WHERE id=$1`, id).Scan(&s) == nil, "read status")
		return s
	}
	testdb.Require(t, status(a) == "discarded", "A 應改為已捨棄，got %s", status(a))
	testdb.Require(t, status(b) == "draft", "B 應維持草稿，got %s", status(b))
	testdb.Require(t, status(c) == "confirmed", "C 應維持已確認，got %s", status(c))
	var same bool
	err = su.QueryRow(ctx, `SELECT content = $2::jsonb FROM core.events WHERE id=$1`, c, cContent).Scan(&same)
	testdb.Require(t, err == nil && same, "C 的 content 不應改變: %v", err)
	exists := func() (bool, bool) {
		var d, ch bool
		err := su.QueryRow(ctx, `SELECT to_regclass('analytics.metric_definitions') IS NOT NULL,
			to_regclass('analytics.metric_definition_changes') IS NOT NULL`).Scan(&d, &ch)
		testdb.Require(t, err == nil, "regclass: %v", err)
		return d, ch
	}
	d, ch := exists()
	testdb.Require(t, !d && !ch, "兩張指標表應已刪除")
	var forced bool
	testdb.Require(t, su.QueryRow(ctx, `SELECT relforcerowsecurity FROM pg_class WHERE oid='core.events'::regclass`).Scan(&forced) == nil && forced,
		"core.events 應恢復 FORCE RLS")

	_, err = provider.DownTo(ctx, 28)
	testdb.Require(t, err == nil, "down to 28 again: %v", err)
	d, ch = exists()
	testdb.Require(t, d && ch, "Down 應重建兩張表")
	var n int
	testdb.Require(t, su.QueryRow(ctx, `SELECT count(*) FROM analytics.metric_definitions`).Scan(&n) == nil && n == 0, "重建的表應為空")
	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up again: %v", err)
}

func TestMigration0030_RecurringDelete(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	cfg := pool.Config().ConnConfig
	ownerCfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database))
	testdb.Require(t, err == nil, "parse owner url: %v", err)
	sqlDB := stdlib.OpenDB(*ownerCfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	testdb.Require(t, err == nil, "provider: %v", err)
	_, err = provider.DownTo(ctx, 29)
	testdb.Require(t, err == nil, "down to 29: %v", err)

	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)
	uid := testdb.NewUser(t, pool)
	payload := fmt.Sprintf(`{"finance":{"expenses":[{"id":%q,"amount":"100","category_id":%q,"item":"房租"}],
		"amendments":[{"target":"expense_line","target_id":%q,"action":"void","current":{"amount":"1"}}]}}`,
		uuid.New(), uuid.New(), uuid.New())
	var tid uuid.UUID
	err = su.QueryRow(ctx, `INSERT INTO core.recurring_templates (user_id, name, event_kind, payload, every_months, day_of_month, next_on)
		VALUES ($1, '房租', 'general', $2::jsonb, 1, 5, current_date) RETURNING id`, uid, payload).Scan(&tid)
	testdb.Require(t, err == nil, "insert template: %v", err)

	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up: %v", err)

	var hasID, hasCurrent bool
	var amount, item string
	var targetOK bool
	err = su.QueryRow(ctx, `SELECT payload->'finance'->'expenses'->0 ? 'id',
			payload->'finance'->'amendments'->0 ? 'current',
			payload->'finance'->'expenses'->0->>'amount',
			payload->'finance'->'expenses'->0->>'item',
			payload->'finance'->'amendments'->0 ? 'target_id'
		FROM core.recurring_templates WHERE id=$1`, tid).Scan(&hasID, &hasCurrent, &amount, &item, &targetOK)
	testdb.Require(t, err == nil, "read payload: %v", err)
	testdb.Require(t, !hasID, "expenses[0] 不應再有 id")
	testdb.Require(t, !hasCurrent, "amendments[0] 不應再有 current")
	testdb.Require(t, amount == "100" && item == "房租", "amount、item 不應改變: %s %s", amount, item)
	testdb.Require(t, targetOK, "target_id 應保留")

	canDelete := func() bool {
		var ok bool
		testdb.Require(t, su.QueryRow(ctx, `SELECT has_table_privilege('keel_app', 'core.recurring_templates', 'DELETE')`).Scan(&ok) == nil, "privilege")
		return ok
	}
	testdb.Require(t, canDelete(), "keel_app 應有 DELETE 權限")
	var forced bool
	testdb.Require(t, su.QueryRow(ctx, `SELECT relforcerowsecurity FROM pg_class WHERE oid='core.recurring_templates'::regclass`).Scan(&forced) == nil && forced,
		"core.recurring_templates 應維持 FORCE RLS")

	_, err = provider.DownTo(ctx, 29)
	testdb.Require(t, err == nil, "down to 29 again: %v", err)
	testdb.Require(t, !canDelete(), "Down 後不應有 DELETE 權限")
	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up again: %v", err)
}

func TestMigration0031_CategoryUnarchive(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	cfg := pool.Config().ConnConfig
	ownerCfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database))
	testdb.Require(t, err == nil, "parse owner url: %v", err)
	sqlDB := stdlib.OpenDB(*ownerCfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	testdb.Require(t, err == nil, "provider: %v", err)

	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)
	uid := testdb.NewUser(t, pool)
	var cid uuid.UUID
	err = su.QueryRow(ctx, `INSERT INTO finance.categories (user_id, kind, name) VALUES ($1, 'expense', '餐飲') RETURNING id`, uid).Scan(&cid)
	testdb.Require(t, err == nil, "insert category: %v", err)
	_, err = su.Exec(ctx, `INSERT INTO finance.category_changes (user_id, category_id, action) VALUES ($1, $2, 'unarchive')`, uid, cid)
	testdb.Require(t, err == nil, "Up 後應接受 unarchive: %v", err)

	_, err = provider.DownTo(ctx, 30)
	testdb.Require(t, err == nil, "down to 30: %v", err)
	var n int
	testdb.Require(t, su.QueryRow(ctx, `SELECT count(*) FROM finance.category_changes WHERE action='unarchive'`).Scan(&n) == nil && n == 0, "Down 應移除 unarchive 紀錄")
	_, err = su.Exec(ctx, `INSERT INTO finance.category_changes (user_id, category_id, action) VALUES ($1, $2, 'unarchive')`, uid, cid)
	testdb.Require(t, err != nil, "Down 後不應接受 unarchive")
	var forced bool
	testdb.Require(t, su.QueryRow(ctx, `SELECT relforcerowsecurity FROM pg_class WHERE oid='finance.category_changes'::regclass`).Scan(&forced) == nil && forced,
		"finance.category_changes 應維持 FORCE RLS")

	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up again: %v", err)
}

func TestMigration0032_DeleteUnused(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	cfg := pool.Config().ConnConfig
	ownerCfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database))
	testdb.Require(t, err == nil, "parse owner url: %v", err)
	sqlDB := stdlib.OpenDB(*ownerCfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	testdb.Require(t, err == nil, "provider: %v", err)
	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)

	canDelete := func(table string) bool {
		var ok bool
		testdb.Require(t, su.QueryRow(ctx, `SELECT has_table_privilege('keel_app', $1, 'DELETE')`, table).Scan(&ok) == nil, "privilege")
		return ok
	}
	policies := func() int {
		var n int
		testdb.Require(t, su.QueryRow(ctx, `SELECT count(*) FROM pg_policies WHERE schemaname='finance' AND policyname LIKE '%_delete_unconfirmed_only'`).Scan(&n) == nil, "policies")
		return n
	}
	testdb.Require(t, canDelete("finance.categories") && canDelete("diet.foods"), "Up 後應有 DELETE 權限")
	testdb.Require(t, !canDelete("finance.category_changes"), "變更紀錄不應有 DELETE 權限")
	testdb.Require(t, policies() == 4, "應有 4 個放寬後的刪除政策")
	forced := func(table string) bool {
		var ok bool
		testdb.Require(t, su.QueryRow(ctx, `SELECT relforcerowsecurity FROM pg_class WHERE oid=$1::regclass`, table).Scan(&ok) == nil, "forced")
		return ok
	}
	testdb.Require(t, forced("finance.categories") && forced("finance.category_changes"), "Up 後應維持 FORCE RLS")

	_, err = provider.DownTo(ctx, 31)
	testdb.Require(t, err == nil, "down to 31: %v", err)
	testdb.Require(t, !canDelete("finance.categories") && !canDelete("diet.foods"), "Down 後不應有 DELETE 權限")
	testdb.Require(t, policies() == 0, "Down 後應還原刪除政策")
	testdb.Require(t, forced("finance.categories") && forced("finance.category_changes"), "Down 後應維持 FORCE RLS")
	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up again: %v", err)
}

// 0033 Down：刪除共用的衛福部食品前，先清掉掛在它們下面的換算單位與指向它們的組成；使用者的食品保留。
// Up 後換算單位與組成的寫入政策要求上層食品是自己的。
func TestMigration0033_DownRemovesSharedFoods(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	cfg := pool.Config().ConnConfig
	ownerCfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database))
	testdb.Require(t, err == nil, "parse owner url: %v", err)
	sqlDB := stdlib.OpenDB(*ownerCfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	testdb.Require(t, err == nil, "provider: %v", err)

	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)
	uid := testdb.NewUser(t, pool)
	var shared, recipe uuid.UUID
	err = su.QueryRow(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source, external_id)
		VALUES (NULL, 'food', '甘藍', 100, 'g', 'tfda', 'A001') RETURNING id`).Scan(&shared)
	testdb.Require(t, err == nil, "insert shared: %v", err)
	_, err = su.Exec(ctx, `INSERT INTO diet.food_units (food_id, user_id, name, amount) VALUES ($1, $2, '顆', 800)`, shared, uid)
	testdb.Require(t, err == nil, "insert unit: %v", err)
	err = su.QueryRow(ctx, `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source)
		VALUES ($1, 'recipe', '炒甘藍', 1, '盤', 'user') RETURNING id`, uid).Scan(&recipe)
	testdb.Require(t, err == nil, "insert recipe: %v", err)
	_, err = su.Exec(ctx, `INSERT INTO diet.recipe_ingredients (recipe_id, user_id, position, ingredient_id, quantity, unit)
		VALUES ($1, $2, 0, $3, 200, 'g')`, recipe, uid, shared)
	testdb.Require(t, err == nil, "insert ingredient: %v", err)

	_, err = provider.DownTo(ctx, 32)
	testdb.Require(t, err == nil, "down to 32: %v", err)
	count := func(sql string, args ...any) int {
		var n int
		testdb.Require(t, su.QueryRow(ctx, sql, args...).Scan(&n) == nil, "count %s", sql)
		return n
	}
	testdb.Require(t, count(`SELECT count(*) FROM diet.foods WHERE id = $1`, shared) == 0, "共用食品應刪除")
	testdb.Require(t, count(`SELECT count(*) FROM diet.food_units WHERE food_id = $1`, shared) == 0, "共用食品的換算單位應刪除")
	testdb.Require(t, count(`SELECT count(*) FROM diet.recipe_ingredients WHERE ingredient_id = $1 OR recipe_id = $1`, shared) == 0, "指向共用食品的組成應刪除")
	testdb.Require(t, count(`SELECT count(*) FROM diet.foods WHERE id = $1`, recipe) == 1, "使用者的組合應保留")
	policy := func(name string) string {
		var check string
		testdb.Require(t, su.QueryRow(ctx, `SELECT with_check FROM pg_policies WHERE schemaname = 'diet' AND policyname = $1`, name).Scan(&check) == nil, "policy %s", name)
		return check
	}
	for _, p := range []string{"food_units_isolation", "recipe_ingredients_isolation"} {
		testdb.Require(t, !strings.Contains(policy(p), "EXISTS"), "Down 應恢復 %s 原政策: %q", p, policy(p))
	}

	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up again: %v", err)
	for _, p := range []string{"food_units_isolation", "recipe_ingredients_isolation"} {
		testdb.Require(t, strings.Contains(policy(p), "EXISTS"), "Up 後 %s 應檢查上層食品: %q", p, policy(p))
	}
	var forced bool
	testdb.Require(t, su.QueryRow(ctx, `SELECT relforcerowsecurity FROM pg_class WHERE oid = 'diet.food_units'::regclass`).Scan(&forced) == nil && forced,
		"diet.food_units 應恢復 FORCE RLS")
}

// 0034：Up 後可寫入附件描述與 image_note 用量；Down 刪除 image_note 用量並移除描述欄位。
func TestMigration0034_UpDown(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	cfg := pool.Config().ConnConfig
	ownerCfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database))
	testdb.Require(t, err == nil, "parse owner url: %v", err)
	sqlDB := stdlib.OpenDB(*ownerCfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	testdb.Require(t, err == nil, "provider: %v", err)

	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)
	uid := testdb.NewUser(t, pool)
	_, err = su.Exec(ctx, `INSERT INTO chat.attachments (user_id, content_type, size_bytes, sha256, storage_key, description)
		VALUES ($1, 'image/png', 10, 'x', 'k-0034', '便當')`, uid)
	testdb.Require(t, err == nil, "Up 後應可寫描述: %v", err)
	_, err = su.Exec(ctx, `INSERT INTO chat.llm_usage (user_id, kind, model) VALUES ($1, 'image_note', 'm')`, uid)
	testdb.Require(t, err == nil, "Up 後應可寫 image_note 用量: %v", err)

	_, err = provider.DownTo(ctx, 33)
	testdb.Require(t, err == nil, "down to 33: %v", err)
	var n int
	testdb.Require(t, su.QueryRow(ctx, `SELECT count(*) FROM chat.llm_usage WHERE kind = 'image_note'`).Scan(&n) == nil && n == 0, "image_note 用量應刪除")
	testdb.Require(t, su.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'chat' AND table_name = 'attachments' AND column_name = 'description'`).Scan(&n) == nil && n == 0, "description 欄位應移除")
	var forced bool
	testdb.Require(t, su.QueryRow(ctx, `SELECT relforcerowsecurity FROM pg_class WHERE oid = 'chat.llm_usage'::regclass`).Scan(&forced) == nil && forced, "llm_usage 應恢復 FORCE RLS")

	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up again: %v", err)
}

// 0036：附件改為使用者資料夾，既有附件不保留：清空所有訊息的附件引用、刪除所有附件列（跨使用者），訊息內容保留，FORCE RLS 恢復。
func TestMigration0036_ClearsAttachments(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	cfg := pool.Config().ConnConfig
	ownerCfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database))
	testdb.Require(t, err == nil, "parse owner url: %v", err)
	sqlDB := stdlib.OpenDB(*ownerCfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	testdb.Require(t, err == nil, "provider: %v", err)
	_, err = provider.DownTo(ctx, 35)
	testdb.Require(t, err == nil, "down to 35: %v", err)

	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)
	for i, uid := range []uuid.UUID{testdb.NewUser(t, pool), testdb.NewUser(t, pool)} {
		var att, conv uuid.UUID
		err = su.QueryRow(ctx, `INSERT INTO chat.attachments (user_id, content_type, size_bytes, sha256, storage_key)
			VALUES ($1, 'image/png', 10, 'x', $2) RETURNING id`, uid, uuid.NewString()).Scan(&att)
		testdb.Require(t, err == nil, "attachment: %v", err)
		err = su.QueryRow(ctx, `INSERT INTO chat.conversations (user_id, model) VALUES ($1, 'm') RETURNING id`, uid).Scan(&conv)
		testdb.Require(t, err == nil, "conversation: %v", err)
		_, err = su.Exec(ctx, `INSERT INTO chat.messages (user_id, conversation_id, seq, role, content, attachment_ids)
			VALUES ($1, $2, 1, 'user', $3, $4)`, uid, conv, fmt.Sprintf("便當 %d", i), []uuid.UUID{att})
		testdb.Require(t, err == nil, "message: %v", err)
	}

	_, err = provider.UpTo(ctx, 36)
	testdb.Require(t, err == nil, "up to 36: %v", err)
	var n int
	testdb.Require(t, su.QueryRow(ctx, `SELECT count(*) FROM chat.attachments`).Scan(&n) == nil && n == 0, "attachments left: %d", n)
	testdb.Require(t, su.QueryRow(ctx, `SELECT count(*) FROM chat.messages WHERE attachment_ids <> '{}'`).Scan(&n) == nil && n == 0, "references left: %d", n)
	testdb.Require(t, su.QueryRow(ctx, `SELECT count(*) FROM chat.messages WHERE content LIKE '便當 %'`).Scan(&n) == nil && n == 2, "messages kept: %d", n)
	for _, tbl := range []string{"chat.messages", "chat.attachments"} {
		var forced bool
		testdb.Require(t, su.QueryRow(ctx, `SELECT relforcerowsecurity FROM pg_class WHERE oid = $1::regclass`, tbl).Scan(&forced) == nil && forced, "%s 應恢復 FORCE RLS", tbl)
	}

	_, err = provider.DownTo(ctx, 35)
	testdb.Require(t, err == nil, "down to 35: %v", err)
	_, err = provider.Up(ctx)
	testdb.Require(t, err == nil, "up again: %v", err)
}

// 0036 刪除大量附件時不能逐列觸發守門 trigger（每列一個 advisory lock，會耗盡共享鎖表）。
func TestMigration0036_ManyAttachments(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	cfg := pool.Config().ConnConfig
	ownerCfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://keel_owner:keel_owner@%s:%d/%s", cfg.Host, cfg.Port, cfg.Database))
	testdb.Require(t, err == nil, "parse owner url: %v", err)
	sqlDB := stdlib.OpenDB(*ownerCfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	testdb.Require(t, err == nil, "provider: %v", err)
	_, err = provider.DownTo(ctx, 35)
	testdb.Require(t, err == nil, "down to 35: %v", err)

	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)
	uid := testdb.NewUser(t, pool)
	_, err = su.Exec(ctx, `INSERT INTO chat.attachments (user_id, content_type, size_bytes, sha256, storage_key)
		SELECT $1, 'image/png', 10, 'x', gen_random_uuid()::text FROM generate_series(1, 100000)`, uid)
	testdb.Require(t, err == nil, "seed: %v", err)

	_, err = provider.UpTo(ctx, 36)
	testdb.Require(t, err == nil, "up to 36: %v", err)
	var n int
	testdb.Require(t, su.QueryRow(ctx, `SELECT count(*) FROM chat.attachments`).Scan(&n) == nil && n == 0, "attachments left: %d", n)
}
