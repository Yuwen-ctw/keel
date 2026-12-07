package diet_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/platform/testdb"
	"keel/migrations"
)

// upSection 取出 migration 檔案的 Up 區段（goose 標記之間的 SQL）。
func upSection(t *testing.T, name string) string {
	t.Helper()
	b, err := migrations.FS.ReadFile(name)
	testdb.Require(t, err == nil, "read %s: %v", name, err)
	s := string(b)
	i, j := strings.Index(s, "-- +goose Up"), strings.Index(s, "-- +goose Down")
	testdb.Require(t, i >= 0 && j > i, "goose sections in %s", name)
	return s[i:j]
}

// 0042：JSON 裡的舊來源改為 web 並刪除 source_urls，涵蓋草稿食品定義、設定變更內容（含已確認）、修改提案的 set 與 before。
func TestLegacySourceRewrite(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	su := testdb.Superuser(t, pool)
	defer su.Close(ctx)
	uid := testdb.NewUser(t, pool)

	event := func(status, content string) uuid.UUID {
		var id uuid.UUID
		confirmed := "NULL"
		if status == "confirmed" {
			confirmed = "now()"
		}
		var c any
		if content != "" {
			c = content
		}
		err := su.QueryRow(ctx, `INSERT INTO core.events (user_id, kind, status, occurred_on, confirmed_at, content)
			VALUES ($1, 'settings_change', $2, current_date, `+confirmed+`, $3::jsonb) RETURNING id`, uid, status, c).Scan(&id)
		testdb.Require(t, err == nil, "event: %v", err)
		return id
	}
	food := func(src string) string {
		return `{"kind":"food","name":"拿鐵","source":"` + src + `","source_urls":["https://example.com/"]}`
	}
	draftEv := event("draft", `{"ops":[{"op":"food_create","ref":"a","food":`+food("official")+`},{"op":"category_rename","id":"x","name":"y"},{"op":"food_update","id":"f","food":`+food("database")+`},{"op":"food_create","ref":"b","food":`+food("label")+`}]}`)
	confirmedEv := event("confirmed", `{"ops":[{"op":"food_create","ref":"a","food":`+food("official")+`}],"applied":true}`)
	// 已捨棄：先建草稿再改狀態。
	discardedEv := event("draft", `{"ops":[{"op":"food_update","id":"f","food":`+food("database")+`}]}`)
	_, err := su.Exec(ctx, `UPDATE core.events SET status='discarded' WHERE id=$1`, discardedEv)
	testdb.Require(t, err == nil, "discard: %v", err)

	_, err = su.Exec(ctx, `INSERT INTO diet.draft_foods (event_id, user_id, ref, save, definition) VALUES ($1,$2,'f0',true,$3::jsonb)`,
		draftEv, uid, food("official"))
	testdb.Require(t, err == nil, "draft_foods: %v", err)

	_, err = su.Exec(ctx, `INSERT INTO diet.meal_amendments (user_id, event_id, position, target_id, set, before) VALUES ($1,$2,0,$3,$4::jsonb,$5::jsonb)`,
		uid, draftEv, uuid.New(),
		`{"name":"x","source":"database","source_urls":[],"components":[{"name":"c","source":"official"},{"name":"d","source":"estimate"}]}`,
		`{"before":{"name":"a","source":"official","components":[{"name":"c","source":"database"}]},"after":{"name":"b","source":"web","components":[]}}`)
	testdb.Require(t, err == nil, "amendments: %v", err)

	owner := testdb.Owner(t, pool)
	_, err = owner.Exec(ctx, upSection(t, "0042_legacy_food_source_json.sql"))
	testdb.Require(t, err == nil, "run up: %v", err)

	count := func(sql string, args ...any) int {
		var n int
		testdb.Require(t, su.QueryRow(ctx, sql, args...).Scan(&n) == nil, "count %s", sql)
		return n
	}
	for _, id := range []uuid.UUID{draftEv, confirmedEv, discardedEv} {
		testdb.Require(t, count(`SELECT count(*) FROM core.events WHERE id=$1 AND content::text ~ '(official|database|source_urls)'`, id) == 0, "event %s still legacy", id)
		testdb.Require(t, count(`SELECT count(*) FROM core.events WHERE id=$1 AND content::text LIKE '%"source": "web"%'`, id) == 1, "event %s lacks web", id)
	}
	testdb.Require(t, count(`SELECT count(*) FROM core.events WHERE id=$1 AND content->'ops'->3->'food'->>'source' = 'label' AND content->'ops'->1->>'op' = 'category_rename' AND jsonb_array_length(content->'ops') = 4`, draftEv) == 1, "其他 op 與來源不應改變")
	testdb.Require(t, count(`SELECT count(*) FROM core.events WHERE id=$1 AND status='confirmed' AND content->>'applied'='true'`, confirmedEv) == 1, "已確認事件的狀態與其他內容保持")
	testdb.Require(t, count(`SELECT count(*) FROM diet.draft_foods WHERE definition->>'source'='web' AND NOT definition ? 'source_urls'`) == 1, "draft_foods")
	testdb.Require(t, count(`SELECT count(*) FROM diet.meal_amendments WHERE set::text !~ '(official|database|source_urls)' AND before::text !~ '(official|database|source_urls)'
		AND set->>'source'='web' AND set->'components'->0->>'source'='web' AND set->'components'->1->>'source'='estimate'
		AND before->'before'->>'source'='web' AND before->'before'->'components'->0->>'source'='web' AND before->'after'->>'source'='web'`) == 1, "meal_amendments")
	for _, tbl := range []string{"core.events", "diet.draft_foods", "diet.meal_amendments"} {
		testdb.Require(t, count(`SELECT count(*) FROM pg_class WHERE oid=$1::regclass AND relforcerowsecurity`, tbl) == 1, "%s 應恢復 FORCE RLS", tbl)
	}
	testdb.Require(t, count(`SELECT count(*) FROM pg_trigger WHERE tgname='events_guard_update' AND tgenabled='O'`) == 1, "狀態保護 trigger 應恢復啟用")
}

// 食品 API 不再接受舊來源與已停用的 source_urls，錯誤指出欄位。
func TestFoodSourceOfficialRejected(t *testing.T) {
	do := foodsTagHandler(t)
	body := func(extra string) string {
		return `{"kind":"food","name":"拿鐵","base_amount":"1","base_unit":"杯","nutrients":{"energy":"100"}` + extra + `}`
	}
	for _, c := range []struct{ extra, field string }{
		{`,"source":"official"`, `"source"`},
		{`,"source":"database"`, `"source"`},
		{`,"source":"web","source_urls":["https://example.com/"]`, `"source_urls"`},
	} {
		rec := do("POST", "/v1/diet/foods", body(c.extra))
		testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), c.field), "%s = %d %s", c.extra, rec.Code, rec.Body)
	}
}
