// Package db 提供連線池、migration 與帶 RLS 使用者身分的交易。
package db

import (
	"context"
	"errors"
	"fmt"
	neturl "net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	pgxdecimal "github.com/jackc/pgx-shopspring-decimal"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"keel/migrations"
)

// DefaultMaxConns 是連線字串未指定 pool_max_conns 時的連線池上限。
const DefaultMaxConns int32 = 8

// DefaultStatementTimeout 是連線字串未指定 statement_timeout 時，每條查詢的執行上限。
const DefaultStatementTimeout = 30 * time.Second

type options struct {
	maxConns         int32
	statementTimeout time.Duration
}

// Option 調整 Open 的預設值；連線字串明確指定的參數優先於 Option。
type Option func(*options)

// WithMaxConns 設定連線池上限（連線字串有 pool_max_conns 時不生效）。
func WithMaxConns(n int32) Option { return func(o *options) { o.maxConns = n } }

// WithStatementTimeout 設定查詢逾時（連線字串有 statement_timeout 時不生效）。
func WithStatementTimeout(d time.Duration) Option {
	return func(o *options) { o.statementTimeout = d }
}

// Open 建立連線池，並在每條連線註冊 decimal 型別。
// 連線字串未指定 pool_max_conns 與 statement_timeout 時，套用預設值或 Option 指定的值，
// 避免連線數或單一查詢無上限地占用資料庫。
func Open(ctx context.Context, url string, opts ...Option) (*pgxpool.Pool, error) {
	o := options{maxConns: DefaultMaxConns, statementTimeout: DefaultStatementTimeout}
	for _, opt := range opts {
		opt(&o)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	if !hasParam(url, "pool_max_conns") {
		cfg.MaxConns = o.maxConns
	}
	if _, ok := cfg.ConnConfig.RuntimeParams["statement_timeout"]; !ok {
		cfg.ConnConfig.RuntimeParams["statement_timeout"] = fmt.Sprintf("%dms", o.statementTimeout.Milliseconds())
	}
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		pgxdecimal.Register(c.TypeMap())
		return nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// hasParam 回報連線字串（URL 或 key=value 形式）是否指定了 key。
func hasParam(connString, key string) bool {
	if strings.HasPrefix(connString, "postgres://") || strings.HasPrefix(connString, "postgresql://") {
		u, err := neturl.Parse(connString)
		return err == nil && u.Query().Has(key)
	}
	for _, f := range strings.Fields(connString) {
		if strings.HasPrefix(f, key+"=") {
			return true
		}
	}
	return false
}

// Queryer 是 CheckAppRole 需要的查詢介面；*pgxpool.Pool 與 *pgx.Conn 皆符合。
type Queryer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// CheckAppRole 確認目前連線角色受 RLS 約束：superuser、具 BYPASSRLS，
// 或是 core schema 的擁有者（含其成員）都能略過或停用 RLS，回錯讓服務拒絕啟動。
func CheckAppRole(ctx context.Context, q Queryer) error {
	var (
		role                     string
		super, bypass, ownerRole bool
	)
	err := q.QueryRow(ctx, `SELECT r.rolname, r.rolsuper, r.rolbypassrls,
			pg_has_role(current_user, n.nspowner, 'USAGE')
		FROM pg_roles r, pg_namespace n
		WHERE r.rolname = current_user AND n.nspname = 'core'`).Scan(&role, &super, &bypass, &ownerRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("資料庫角色檢查失敗：找不到 core schema，請先執行 migration")
	}
	if err != nil {
		return fmt.Errorf("資料庫角色檢查失敗: %w", err)
	}
	const hint = "；請改用應用程式角色（例如 keel_app）連線"
	switch {
	case super:
		return fmt.Errorf("資料庫角色 %s 是 superuser，不受 RLS 約束%s", role, hint)
	case bypass:
		return fmt.Errorf("資料庫角色 %s 具 BYPASSRLS，不受 RLS 約束%s", role, hint)
	case ownerRole:
		return fmt.Errorf("資料庫角色 %s 是 core schema 擁有者或其成員，可停用 RLS%s", role, hint)
	}
	return nil
}

// Migrate 以 ownerURL 執行內嵌的 goose migration。
func Migrate(ctx context.Context, ownerURL string) error {
	cfg, err := pgx.ParseConfig(ownerURL)
	if err != nil {
		return err
	}
	sqlDB := stdlib.OpenDB(*cfg)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	if err != nil {
		return fmt.Errorf("goose provider: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("goose up: %w", err)
	}
	return nil
}

// WithUserTx 開始交易並設定 app.user_id（RLS 依此過濾）；fn 回傳錯誤時 rollback，否則 commit。
func WithUserTx(ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID, fn func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, userID.String()); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
