package db_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

// withQuery 在連線字串後加上查詢參數。
func withQuery(url, q string) string {
	if strings.Contains(url, "?") {
		return url + "&" + q
	}
	return url + "?" + q
}

func showStatementTimeout(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var v string
	err := pool.QueryRow(context.Background(), `SHOW statement_timeout`).Scan(&v)
	testdb.Require(t, err == nil, "show statement_timeout: %v", err)
	return v
}

func openPool(t *testing.T, url string, opts ...db.Option) *pgxpool.Pool {
	t.Helper()
	pool, err := db.Open(context.Background(), url, opts...)
	testdb.Require(t, err == nil, "open: %v", err)
	t.Cleanup(pool.Close)
	return pool
}

func TestOpen_Defaults(t *testing.T) {
	url := testdb.New(t).Config().ConnString()
	pool := openPool(t, url)
	testdb.Require(t, pool.Config().MaxConns == db.DefaultMaxConns, "MaxConns = %d, want %d", pool.Config().MaxConns, db.DefaultMaxConns)
	testdb.Require(t, showStatementTimeout(t, pool) == "30s", "statement_timeout = %s, want 30s", showStatementTimeout(t, pool))
}

func TestOpen_Options(t *testing.T) {
	url := testdb.New(t).Config().ConnString()
	pool := openPool(t, url, db.WithMaxConns(3), db.WithStatementTimeout(5*time.Minute))
	testdb.Require(t, pool.Config().MaxConns == 3, "MaxConns = %d, want 3", pool.Config().MaxConns)
	testdb.Require(t, showStatementTimeout(t, pool) == "5min", "statement_timeout = %s, want 5min", showStatementTimeout(t, pool))
}

// 連線字串明確指定的值優先於預設值與選項。
func TestOpen_ConnStringWins(t *testing.T) {
	url := testdb.New(t).Config().ConnString()
	url = withQuery(url, "pool_max_conns=2&statement_timeout=7000")
	pool := openPool(t, url, db.WithMaxConns(5), db.WithStatementTimeout(time.Minute))
	testdb.Require(t, pool.Config().MaxConns == 2, "MaxConns = %d, want 2", pool.Config().MaxConns)
	testdb.Require(t, showStatementTimeout(t, pool) == "7s", "statement_timeout = %s, want 7s", showStatementTimeout(t, pool))
}

func TestCheckAppRole_AppRoleOK(t *testing.T) {
	pool := testdb.New(t)
	err := db.CheckAppRole(context.Background(), pool)
	testdb.Require(t, err == nil, "keel_app should pass: %v", err)
}

// connectAs 以指定帳密連到 pool 所在的測試資料庫。
func connectAs(t *testing.T, pool *pgxpool.Pool, user, pass string) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	cfg := pool.Config().ConnConfig.Copy()
	cfg.User, cfg.Password = user, pass
	c, err := pgx.ConnectConfig(ctx, cfg)
	testdb.Require(t, err == nil, "connect %s: %v", user, err)
	t.Cleanup(func() { c.Close(ctx) })
	return c
}

func TestCheckAppRole_RejectsOwner(t *testing.T) {
	pool := testdb.New(t)
	c := connectAs(t, pool, "keel_owner", "keel_owner")
	err := db.CheckAppRole(context.Background(), c)
	testdb.Require(t, err != nil, "keel_owner should be rejected")
}

func TestCheckAppRole_RejectsSuperuser(t *testing.T) {
	pool := testdb.New(t)
	err := db.CheckAppRole(context.Background(), testdb.Superuser(t, pool))
	testdb.Require(t, err != nil, "superuser should be rejected")
}

// tempRole 建立只供本測試使用的登入角色（attrs 為額外屬性），測試結束時刪除。
func tempRole(t *testing.T, pool *pgxpool.Pool, attrs string, grants ...string) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	admin := testdb.Superuser(t, pool)
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	name := "keel_test_role_" + hex.EncodeToString(rnd[:])
	_, err := admin.Exec(ctx, fmt.Sprintf(`CREATE ROLE %s LOGIN PASSWORD 'pw' %s`, name, attrs))
	testdb.Require(t, err == nil, "create role: %v", err)
	// 清理順序為後進先出：角色的連線先關閉，再刪角色，最後才關閉 admin 連線。
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, fmt.Sprintf(`DROP ROLE IF EXISTS %s`, name)); err != nil {
			t.Logf("drop role %s: %v", name, err)
		}
	})
	for _, g := range grants {
		_, err := admin.Exec(ctx, fmt.Sprintf(g, name))
		testdb.Require(t, err == nil, "grant: %v", err)
	}
	return connectAs(t, pool, name, "pw")
}

func TestCheckAppRole_RejectsBypassRLS(t *testing.T) {
	pool := testdb.New(t)
	c := tempRole(t, pool, "BYPASSRLS")
	err := db.CheckAppRole(context.Background(), c)
	testdb.Require(t, err != nil, "BYPASSRLS role should be rejected")
}

func TestCheckAppRole_RejectsOwnerMember(t *testing.T) {
	pool := testdb.New(t)
	c := tempRole(t, pool, "NOBYPASSRLS", `GRANT keel_owner TO %s`)
	err := db.CheckAppRole(context.Background(), c)
	testdb.Require(t, err != nil, "member of schema owner should be rejected")
}
