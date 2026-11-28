// Package testdb 為測試建立隔離的 PostgreSQL 資料庫。
//
// 範本資料庫名稱為 keel_template_<migration 雜湊>，雜湊涵蓋 migrations.FS 內所有檔名與內容；
// migration 一有變更就會自動建立新的範本。範本先在暫時名稱下 migrate，成功後才改名，
// 因此 migrate 到一半失敗的資料庫不會被當成有效範本。之後每個測試以
// CREATE DATABASE ... TEMPLATE 複製一份。
package testdb

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/platform/db"
	"keel/migrations"
)

const (
	defaultAdminURL = "postgres://postgres:postgres@localhost:5433/postgres"
	templatePrefix  = "keel_template_"
	lockID          = 727001
)

func withCreds(raw, user, pass, dbname string) string {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	u.User = url.UserPassword(user, pass)
	u.Path = "/" + dbname
	return u.String()
}

// TemplateName 回傳依目前 migration 檔名與內容計算的範本資料庫名稱。
func TemplateName() (string, error) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		b, err := fs.ReadFile(migrations.FS, n)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", n, len(b))
		h.Write(b)
	}
	return templatePrefix + hex.EncodeToString(h.Sum(nil))[:12], nil
}

func randHex() string {
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	return hex.EncodeToString(rnd[:])
}

// ensureTemplate 確保目前版本的範本存在；呼叫端必須持有 advisory lock。
func ensureTemplate(ctx context.Context, t *testing.T, admin *pgx.Conn, adminURL, templateName string) {
	t.Helper()
	var exists bool
	err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname=$1)`, templateName).Scan(&exists)
	Require(t, err == nil, "check template: %v", err)
	if exists {
		return
	}

	building := "keel_building_" + randHex()
	_, err = admin.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %s OWNER keel_owner`, building))
	Require(t, err == nil, "create template: %v", err)
	err = db.Migrate(ctx, withCreds(adminURL, "keel_owner", "keel_owner", building))
	if err == nil {
		_, err = admin.Exec(ctx, fmt.Sprintf(`ALTER DATABASE %s RENAME TO %s`, building, templateName))
	}
	if err != nil {
		if _, dropErr := admin.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, building)); dropErr != nil {
			t.Logf("drop failed template build %s: %v", building, dropErr)
		}
	}
	Require(t, err == nil, "build template: %v", err)

	// 清掉舊版範本與先前中斷遺留的暫存資料庫。
	rows, err := admin.Query(ctx, `SELECT datname FROM pg_database
		WHERE (datname LIKE 'keel\_template%' OR datname LIKE 'keel\_building\_%') AND datname <> $1`, templateName)
	if err != nil {
		t.Logf("list old templates: %v", err)
		return
	}
	old, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Logf("list old templates: %v", err)
		return
	}
	for _, name := range old {
		if _, err := admin.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %s`, pgx.Identifier{name}.Sanitize())); err != nil {
			t.Logf("drop old template %s: %v", name, err)
		}
	}
}

// New 回傳以 keel_app 連到全新資料庫的連線池。
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	adminURL := os.Getenv("TEST_ADMIN_DATABASE_URL")
	if adminURL == "" {
		adminURL = defaultAdminURL
	}
	templateName, err := TemplateName()
	Require(t, err == nil, "template name: %v", err)

	admin, err := pgx.Connect(ctx, adminURL)
	Require(t, err == nil, "connect admin: %v", err)
	defer admin.Close(ctx)

	_, err = admin.Exec(ctx, `SELECT pg_advisory_lock($1)`, lockID)
	Require(t, err == nil, "advisory lock: %v", err)
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			if _, err := admin.Exec(ctx, `SELECT pg_advisory_unlock($1)`, lockID); err != nil {
				t.Logf("advisory unlock: %v", err)
			}
		}
	}
	defer unlock()

	ensureTemplate(ctx, t, admin, adminURL, templateName)

	name := "test_" + randHex()
	_, err = admin.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %s TEMPLATE %s OWNER keel_owner`, name, templateName))
	Require(t, err == nil, "create test db: %v", err)
	unlock()

	t.Cleanup(func() {
		c, err := pgx.Connect(ctx, adminURL)
		if err != nil {
			t.Logf("cleanup connect admin: %v", err)
			return
		}
		defer c.Close(ctx)
		if _, err := c.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, name)); err != nil {
			t.Logf("cleanup drop %s: %v", name, err)
		}
	})

	pool, err := db.Open(ctx, withCreds(adminURL, "keel_app", "keel_app", name))
	Require(t, err == nil, "open app pool: %v", err)
	t.Cleanup(pool.Close)
	return pool
}

// NewUser 以隨機 subject 呼叫 core.ensure_user 並回傳使用者 id。
func NewUser(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(context.Background(), `SELECT core.ensure_user($1)`, "sub-"+uuid.NewString()).Scan(&id)
	Require(t, err == nil, "ensure_user: %v", err)
	return id
}

// Require 條件不成立時中止測試。
func Require(t *testing.T, cond bool, format string, args ...any) {
	t.Helper()
	if !cond {
		t.Fatalf(format, args...)
	}
}

// Owner 以 keel_owner 連到 pool 所在的測試資料庫；資料表是 FORCE ROW LEVEL SECURITY，連線仍受 RLS 約束，
// 供測試驗證只適用擁有者的政策（例如同步共用資料）。
func Owner(t *testing.T, pool *pgxpool.Pool) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	adminURL := os.Getenv("TEST_ADMIN_DATABASE_URL")
	if adminURL == "" {
		adminURL = defaultAdminURL
	}
	c, err := pgx.Connect(ctx, withCreds(adminURL, "keel_owner", "keel_owner", pool.Config().ConnConfig.Database))
	Require(t, err == nil, "connect owner: %v", err)
	t.Cleanup(func() { c.Close(ctx) })
	return c
}

// Superuser 以管理者（不受 RLS 限制）連到 pool 所在的測試資料庫，供測試調整資料（例如把建立時間改舊）。
func Superuser(t *testing.T, pool *pgxpool.Pool) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	adminURL := os.Getenv("TEST_ADMIN_DATABASE_URL")
	if adminURL == "" {
		adminURL = defaultAdminURL
	}
	cfg, err := pgx.ParseConfig(adminURL)
	Require(t, err == nil, "parse admin url: %v", err)
	cfg.Database = pool.Config().ConnConfig.Database
	c, err := pgx.ConnectConfig(ctx, cfg)
	Require(t, err == nil, "connect superuser: %v", err)
	t.Cleanup(func() { c.Close(ctx) })
	return c
}
