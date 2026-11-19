package testdb_test

import (
	"context"
	"regexp"
	"testing"

	"keel/internal/platform/testdb"
)

// 範本名稱帶 migration 雜湊，且建立後確實存在、可供複製。
func TestTemplateVersioned(t *testing.T) {
	name, err := testdb.TemplateName()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^keel_template_[0-9a-f]{12}$`).MatchString(name) {
		t.Fatalf("template name = %q", name)
	}
	pool := testdb.New(t)
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_database WHERE datname=$1`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("template %s not found", name)
	}
}
