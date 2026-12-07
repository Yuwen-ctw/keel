package chat_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/chat"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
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

func TestRefNoBackfillAndAssign(t *testing.T) {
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
