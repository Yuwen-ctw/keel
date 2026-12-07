package chat_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/chat"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/migrations"
)

func addCategory(t *testing.T, pool *pgxpool.Pool, uid uuid.UUID, name string) (uuid.UUID, int) {
	t.Helper()
	var id uuid.UUID
	var no int
	err := db.WithUserTx(context.Background(), pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(),
			`INSERT INTO finance.categories (user_id, kind, name) VALUES ($1, 'expense', $2) RETURNING id, ref_no`,
			uid, name).Scan(&id, &no)
	})
	testdb.Require(t, err == nil, "insert category %s: %v", name, err)
	return id, no
}

func TestRefNoAssign(t *testing.T) {
	pool := testdb.New(t)
	uid, other := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	ctx := context.Background()

	_, n1 := addCategory(t, pool, uid, "甲")
	b, n2 := addCategory(t, pool, uid, "乙")
	_, n3 := addCategory(t, pool, uid, "丙")
	testdb.Require(t, n1 == 1 && n2 == 2 && n3 == 3, "got %d %d %d", n1, n2, n3)

	// 封存不影響配發：新增的是 4。
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE finance.categories SET status = 'archived' WHERE id = $1`, b)
		return err
	})
	testdb.Require(t, err == nil, "archive: %v", err)
	_, n4 := addCategory(t, pool, uid, "丁")
	testdb.Require(t, n4 == 4, "after archive got %d", n4)

	// 其他使用者各自從 1 起。
	_, o1 := addCategory(t, pool, other, "甲")
	testdb.Require(t, o1 == 1, "other user got %d", o1)

	// 帳戶、標的各有自己的流水號。
	err = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		var a, i int
		if err := tx.QueryRow(ctx, `INSERT INTO finance.accounts (user_id, name, type, currency) VALUES ($1, '現金', 'cash', 'TWD') RETURNING ref_no`, uid).Scan(&a); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO finance.instruments (user_id, symbol, market, currency, asset_class) VALUES ($1, '0050', 'TW', 'TWD', 'equity') RETURNING ref_no`, uid).Scan(&i); err != nil {
			return err
		}
		testdb.Require(t, a == 1 && i == 1, "account %d instrument %d", a, i)
		return nil
	})
	testdb.Require(t, err == nil, "account/instrument: %v", err)
}

func TestRefNoNotReusedAfterDelete(t *testing.T) {
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	ctx := context.Background()
	addCategory(t, pool, uid, "甲")
	last, n2 := addCategory(t, pool, uid, "乙")
	testdb.Require(t, n2 == 2, "got %d", n2)
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM finance.categories WHERE id = $1`, last)
		return err
	})
	testdb.Require(t, err == nil, "delete: %v", err)
	_, n3 := addCategory(t, pool, uid, "丙")
	testdb.Require(t, n3 == 3, "deleted max number reused: got %d", n3)
}

func insertRefs(t *testing.T, pool *pgxpool.Pool, uid, conv uuid.UUID) {
	t.Helper()
	err := db.WithUserTx(context.Background(), pool, uid, func(tx pgx.Tx) error {
		if _, err := tx.Exec(context.Background(),
			`INSERT INTO chat.ref_codes (conversation_id, user_id, code, kind, target, shown) VALUES ($1, $2, 'c1', 'c', $3, true)`,
			conv, uid, uuid.New()); err != nil {
			return err
		}
		_, err := tx.Exec(context.Background(),
			`INSERT INTO chat.ref_lists (conversation_id, user_id, code, kind, total) VALUES ($1, $2, 'L1', 'x', 5)`, conv, uid)
		return err
	})
	testdb.Require(t, err == nil, "insert refs: %v", err)
}

func countRefs(t *testing.T, pool *pgxpool.Pool, uid uuid.UUID) (codes, lists int) {
	t.Helper()
	err := db.WithUserTx(context.Background(), pool, uid, func(tx pgx.Tx) error {
		if err := tx.QueryRow(context.Background(), `SELECT count(*) FROM chat.ref_codes`).Scan(&codes); err != nil {
			return err
		}
		return tx.QueryRow(context.Background(), `SELECT count(*) FROM chat.ref_lists`).Scan(&lists)
	})
	testdb.Require(t, err == nil, "count refs: %v", err)
	return
}

func TestDeleteConversationRemovesRefs(t *testing.T) {
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	s := &chat.Service{Pool: pool}
	ctx := context.Background()
	conv, err := s.CreateConversation(ctx, uid, "test-model")
	testdb.Require(t, err == nil, "create: %v", err)
	insertRefs(t, pool, uid, conv.ID)
	c, l := countRefs(t, pool, uid)
	testdb.Require(t, c == 1 && l == 1, "before delete: %d %d", c, l)
	testdb.Require(t, s.DeleteConversation(ctx, uid, conv.ID) == nil, "delete conversation")
	c, l = countRefs(t, pool, uid)
	testdb.Require(t, c == 0 && l == 0, "after delete: %d %d", c, l)
}

func TestRefCodesRLS(t *testing.T) {
	pool := testdb.New(t)
	uid, other := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	s := &chat.Service{Pool: pool}
	conv, err := s.CreateConversation(context.Background(), uid, "test-model")
	testdb.Require(t, err == nil, "create: %v", err)
	insertRefs(t, pool, uid, conv.ID)
	c, l := countRefs(t, pool, other)
	testdb.Require(t, c == 0 && l == 0, "other user sees %d %d", c, l)
	// 他人也不能寫入別人的對話。
	err = db.WithUserTx(context.Background(), pool, other, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(),
			`INSERT INTO chat.ref_codes (conversation_id, user_id, code, kind, target) VALUES ($1, $2, 'c9', 'c', $3)`,
			conv.ID, other, uuid.New())
		return err
	})
	testdb.Require(t, err != nil, "insert into another user's conversation should fail")
}

func TestRefNoImmutable(t *testing.T) {
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	id, _ := addCategory(t, pool, uid, "甲")
	ctx := context.Background()
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE finance.categories SET ref_no = 99 WHERE id = $1`, id)
		return err
	})
	testdb.Require(t, err != nil && strings.Contains(err.Error(), "代號流水號不可修改"), "update ref_no should fail, got %v", err)
	// 不改 ref_no 的更新照常。
	err = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE finance.categories SET name = '乙' WHERE id = $1`, id)
		return err
	})
	testdb.Require(t, err == nil, "normal update: %v", err)
}

func TestRefKindChecks(t *testing.T) {
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	ctx := context.Background()
	conv, err := (&chat.Service{Pool: pool}).CreateConversation(ctx, uid, "test-model")
	testdb.Require(t, err == nil, "create: %v", err)
	exec := func(q string, args ...any) error {
		return db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, q, args...)
			return err
		})
	}
	codeSQL := `INSERT INTO chat.ref_codes (conversation_id, user_id, code, kind, target) VALUES ($1, $2, $3, $4, $5)`
	for _, k := range []string{"c", "a", "i", "e", "x", "m", "f", "p", "L", "r"} {
		testdb.Require(t, exec(codeSQL, conv.ID, uid, k+"1", k, uuid.New()) == nil, "ref_codes kind %s should be accepted", k)
	}
	testdb.Require(t, exec(codeSQL, conv.ID, uid, "q1", "q", uuid.New()) != nil, "ref_codes kind q should be rejected")
	listSQL := `INSERT INTO chat.ref_lists (conversation_id, user_id, code, kind) VALUES ($1, $2, $3, $4)`
	for _, k := range []string{"e", "x", "m", "f", "p", "r"} {
		testdb.Require(t, exec(listSQL, conv.ID, uid, "L"+k, k) == nil, "ref_lists kind %s should be accepted", k)
	}
	for _, k := range []string{"c", "a", "i", "L", "q"} {
		testdb.Require(t, exec(listSQL, conv.ID, uid, "Lbad"+k, k) != nil, "ref_lists kind %s should be rejected", k)
	}
}

// TestRefNoMigrationBackfill 在有資料的資料庫上重跑 0043 的 Down 與 Up，驗證既有資料的回填與計數表。
func TestRefNoMigrationBackfill(t *testing.T) {
	pool := testdb.New(t)
	u1, u2 := testdb.NewUser(t, pool), testdb.NewUser(t, pool)
	ctx := context.Background()
	raw, err := migrations.FS.ReadFile("0043_record_refs.sql")
	testdb.Require(t, err == nil, "read migration: %v", err)
	up, down, ok := strings.Cut(string(raw), "-- +goose Down")
	testdb.Require(t, ok, "no Down section")
	su := testdb.Superuser(t, pool)
	_, err = su.Exec(ctx, down)
	testdb.Require(t, err == nil, "run down: %v", err)

	// 回填前狀態：u1 三個分類（建立時間決定順序）與一個帳戶；u2 一個分類。
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ins := func(name string, uid uuid.UUID, at time.Time) uuid.UUID {
		var id uuid.UUID
		err := su.QueryRow(ctx, `INSERT INTO finance.categories (user_id, kind, name, created_at) VALUES ($1, 'expense', $2, $3) RETURNING id`, uid, name, at).Scan(&id)
		testdb.Require(t, err == nil, "insert %s: %v", name, err)
		return id
	}
	late := ins("晚", u1, base.Add(2*time.Hour))
	early := ins("早", u1, base)
	mid := ins("中", u1, base.Add(time.Hour))
	other := ins("他", u2, base.Add(5*time.Hour))
	_, err = su.Exec(ctx, `INSERT INTO finance.accounts (user_id, name, type, currency) VALUES ($1, '現金', 'cash', 'TWD')`, u1)
	testdb.Require(t, err == nil, "insert account: %v", err)

	_, err = su.Exec(ctx, up)
	testdb.Require(t, err == nil, "run up: %v", err)

	want := map[uuid.UUID]int{early: 1, mid: 2, late: 3, other: 1}
	for id, n := range want {
		var got int
		err := su.QueryRow(ctx, `SELECT ref_no FROM finance.categories WHERE id = $1`, id).Scan(&got)
		testdb.Require(t, err == nil && got == n, "category %s ref_no = %d (%v), want %d", id, got, err, n)
	}
	var cnt, acc, inst int
	testdb.Require(t, su.QueryRow(ctx, `SELECT last_no FROM finance.ref_counters WHERE user_id = $1 AND kind = 'c'`, u1).Scan(&cnt) == nil && cnt == 3, "counter c = %d", cnt)
	testdb.Require(t, su.QueryRow(ctx, `SELECT last_no FROM finance.ref_counters WHERE user_id = $1 AND kind = 'a'`, u1).Scan(&acc) == nil && acc == 1, "counter a = %d", acc)
	testdb.Require(t, su.QueryRow(ctx, `SELECT count(*) FROM finance.ref_counters WHERE kind = 'i'`).Scan(&inst) == nil && inst == 0, "unexpected instrument counters")
	// 回填後新增接續。
	_, next := addCategory(t, pool, u1, "新")
	testdb.Require(t, next == 4, "next after backfill = %d", next)
}
