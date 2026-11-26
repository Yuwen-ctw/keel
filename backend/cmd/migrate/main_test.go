package main

import (
	"context"
	"fmt"
	"testing"

	"keel/internal/platform/testdb"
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
