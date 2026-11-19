// Package testdb 為測試建立隔離的 PostgreSQL 資料庫。
//
// 第一次使用時會建立並 migrate 範本資料庫 ledger_template，之後每個測試以
// CREATE DATABASE ... TEMPLATE 複製一份。migration 有變更時，開發者必須手動執行
// DROP DATABASE ledger_template（範本不會自動更新）。
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ledger/internal/platform/db"
)

const (
	defaultAdminURL = "postgres://postgres:postgres@localhost:5433/postgres"
	templateName    = "ledger_template"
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

// New 回傳以 ledger_app 連到全新資料庫的連線池。
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	adminURL := os.Getenv("TEST_ADMIN_DATABASE_URL")
	if adminURL == "" {
		adminURL = defaultAdminURL
	}
	admin, err := pgx.Connect(ctx, adminURL)
	Require(t, err == nil, "connect admin: %v", err)
	defer admin.Close(ctx)

	_, err = admin.Exec(ctx, `SELECT pg_advisory_lock($1)`, lockID)
	Require(t, err == nil, "advisory lock: %v", err)
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			_, _ = admin.Exec(ctx, `SELECT pg_advisory_unlock($1)`, lockID)
		}
	}
	defer unlock()

	var exists bool
	err = admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname=$1)`, templateName).Scan(&exists)
	Require(t, err == nil, "check template: %v", err)
	if !exists {
		_, err = admin.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %s OWNER ledger_owner`, templateName))
		Require(t, err == nil, "create template: %v", err)
		err = db.Migrate(ctx, withCreds(adminURL, "ledger_owner", "ledger_owner", templateName))
		if err != nil {
			_, _ = admin.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, templateName))
		}
		Require(t, err == nil, "migrate template: %v", err)
	}

	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	name := "test_" + hex.EncodeToString(rnd[:])
	_, err = admin.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %s TEMPLATE %s OWNER ledger_owner`, name, templateName))
	Require(t, err == nil, "create test db: %v", err)
	unlock()

	t.Cleanup(func() {
		c, err := pgx.Connect(ctx, adminURL)
		if err != nil {
			return
		}
		defer c.Close(ctx)
		_, _ = c.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, name))
	})

	pool, err := db.Open(ctx, withCreds(adminURL, "ledger_app", "ledger_app", name))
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
