package tfda

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/diet/nutrient"
	"keel/internal/platform/testdb"
)

func nut(energy, protein, fat string) nutrient.Nutrients {
	return nutrient.Nutrients{
		Energy:  decimal.RequireFromString(energy),
		Protein: decimal.RequireFromString(protein),
		Fat:     decimal.RequireFromString(fat),
	}
}

func fixture() []Food {
	return []Food{
		{ExternalID: "A001", Name: "白飯", Aliases: "米飯", Category: "穀物類", Description: "煮熟", Nutrients: nut("183", "3.2", "0.3")},
		{ExternalID: "B002", Name: "豆腐", Category: "豆類", Nutrients: nut("88", "8.5", "5.1")},
	}
}

// runSync 在 keel_owner 的交易內同步並提交。
func runSync(t *testing.T, conn *pgx.Conn, foods []Food) SyncResult {
	t.Helper()
	ctx := context.Background()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Sync(ctx, tx, foods)
	if err != nil {
		tx.Rollback(ctx)
		t.Fatalf("Sync: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return res
}

func TestSyncInsertsAndIsIdempotent(t *testing.T) {
	pool := testdb.New(t)
	owner := testdb.Owner(t, pool)
	if got := runSync(t, owner, fixture()); got != (SyncResult{2, 0, 0}) {
		t.Fatalf("第一次 = %+v，預期 {2 0 0}", got)
	}
	if got := runSync(t, owner, fixture()); got != (SyncResult{0, 0, 0}) {
		t.Fatalf("第二次 = %+v，預期 {0 0 0}", got)
	}
	var base, unit, source, kind, status string
	var energy string
	err := owner.QueryRow(context.Background(),
		`SELECT base_amount::text, base_unit, source, kind, status, energy::text FROM diet.foods WHERE external_id = 'A001'`,
	).Scan(&base, &unit, &source, &kind, &status, &energy)
	if err != nil {
		t.Fatal(err)
	}
	if base != "100" || unit != "g" || source != "tfda" || kind != "food" || status != "active" || energy != "183" {
		t.Errorf("列內容 = %s %s %s %s %s %s", base, unit, source, kind, status, energy)
	}
}

func TestSyncUpdatesChanged(t *testing.T) {
	pool := testdb.New(t)
	owner := testdb.Owner(t, pool)
	runSync(t, owner, fixture())
	times := func() map[string]time.Time {
		m := map[string]time.Time{}
		rows, err := owner.Query(context.Background(), `SELECT external_id, updated_at FROM diet.foods WHERE user_id IS NULL`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var ts time.Time
			if err := rows.Scan(&id, &ts); err != nil {
				t.Fatal(err)
			}
			m[id] = ts
		}
		return m
	}
	before := times()
	changed := fixture()
	changed[1].Nutrients.Energy = decimal.NewFromInt(90)
	if got := runSync(t, owner, changed); got != (SyncResult{0, 1, 0}) {
		t.Fatalf("結果 = %+v，預期 {0 1 0}", got)
	}
	after := times()
	if !after["A001"].Equal(before["A001"]) {
		t.Error("未變動的列 updated_at 不該改變")
	}
	if !after["B002"].After(before["B002"]) {
		t.Error("變動的列 updated_at 應更新")
	}
	var energy string
	if err := owner.QueryRow(context.Background(), `SELECT energy::text FROM diet.foods WHERE external_id = 'B002'`).Scan(&energy); err != nil || energy != "90" {
		t.Errorf("energy = %s（%v），預期 90", energy, err)
	}
}

func TestSyncArchivesMissing(t *testing.T) {
	pool := testdb.New(t)
	owner := testdb.Owner(t, pool)
	runSync(t, owner, fixture())
	if got := runSync(t, owner, fixture()[:1]); got != (SyncResult{0, 0, 1}) {
		t.Fatalf("結果 = %+v，預期 {0 0 1}", got)
	}
	var status string
	if err := owner.QueryRow(context.Background(), `SELECT status FROM diet.foods WHERE external_id = 'B002'`).Scan(&status); err != nil || status != "archived" {
		t.Fatalf("status = %q（%v），預期 archived", status, err)
	}
	// 已停用的列不會每次重複計入。
	if got := runSync(t, owner, fixture()[:1]); got != (SyncResult{0, 0, 0}) {
		t.Errorf("再次同步 = %+v，預期 {0 0 0}", got)
	}
}

func TestSyncReactivates(t *testing.T) {
	pool := testdb.New(t)
	owner := testdb.Owner(t, pool)
	runSync(t, owner, fixture())
	runSync(t, owner, fixture()[:1])
	if got := runSync(t, owner, fixture()); got != (SyncResult{0, 1, 0}) {
		t.Fatalf("結果 = %+v，預期 {0 1 0}", got)
	}
	var status string
	if err := owner.QueryRow(context.Background(), `SELECT status FROM diet.foods WHERE external_id = 'B002'`).Scan(&status); err != nil || status != "active" {
		t.Errorf("status = %q（%v），預期 active", status, err)
	}
}

func TestSyncDoesNotTouchUserFoods(t *testing.T) {
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	su := testdb.Superuser(t, pool)
	ctx := context.Background()
	if _, err := su.Exec(ctx, `INSERT INTO diet.foods (user_id, kind, source, name, base_amount, base_unit, energy)
		VALUES ($1, 'food', 'user', '我的食品', 100, 'g', 50)`, uid); err != nil {
		t.Fatal(err)
	}
	owner := testdb.Owner(t, pool)
	runSync(t, owner, fixture())
	// 資料集清空也不能動到使用者的食品。
	if got := runSync(t, owner, nil); got != (SyncResult{0, 0, 2}) {
		t.Fatalf("結果 = %+v，預期 {0 0 2}", got)
	}
	var name, status, energy string
	if err := su.QueryRow(ctx, `SELECT name, status, energy::text FROM diet.foods WHERE user_id = $1`, uid).Scan(&name, &status, &energy); err != nil {
		t.Fatal(err)
	}
	if name != "我的食品" || status != "active" || energy != "50" {
		t.Errorf("使用者食品被改動：%s %s %s", name, status, energy)
	}
}

func TestSyncRejectsDuplicateExternalID(t *testing.T) {
	pool := testdb.New(t)
	owner := testdb.Owner(t, pool)
	ctx := context.Background()
	tx, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	f := fixture()
	f[1].ExternalID = "A001"
	_, err = Sync(ctx, tx, f)
	if err == nil || !strings.Contains(err.Error(), "整合編號重複：A001") {
		t.Errorf("err = %v，預期含「整合編號重複：A001」", err)
	}
}

func TestSyncRejectsEmptyExternalID(t *testing.T) {
	pool := testdb.New(t)
	owner := testdb.Owner(t, pool)
	ctx := context.Background()
	tx, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	f := fixture()
	f[1].ExternalID = ""
	_, err = Sync(ctx, tx, f)
	if err == nil || !strings.Contains(err.Error(), "食品「豆腐」的整合編號為空") {
		t.Errorf("err = %v，預期含「食品「豆腐」的整合編號為空」", err)
	}
}
