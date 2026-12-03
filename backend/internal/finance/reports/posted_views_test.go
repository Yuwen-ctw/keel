package reports_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"keel/internal/finance/accounts"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func postedExpenses(f *fixture, uid [16]byte) (amounts []string, occurred []string) {
	f.t.Helper()
	err := db.WithUserTx(f.ctx, f.pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(f.ctx, `SELECT amount::text, occurred_on::text FROM finance.posted_expense_lines ORDER BY amount`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a, o string
			if err := rows.Scan(&a, &o); err != nil {
				return err
			}
			amounts = append(amounts, a)
			occurred = append(occurred, o)
		}
		return rows.Err()
	})
	testdb.Require(f.t, err == nil, "query posted_expense_lines: %v", err)
	return
}

func TestPostedViews_OnlyConfirmedLive(t *testing.T) {
	f := setup(t)
	f.spend("2026-03-01", f.food, "100")
	f.draft("2026-03-02", f.food, "200")
	f.spend("2026-03-03", f.food, "300")
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE finance.expense_lines SET voided_at = now() WHERE amount = 300`)
		return err
	})
	testdb.Require(t, err == nil, "void: %v", err)

	amounts, occurred := postedExpenses(f, f.uid)
	testdb.Require(t, len(amounts) == 1 && amounts[0] == "100.0000" && occurred[0] == "2026-03-01", "got %v %v", amounts, occurred)
}

func TestPostedViews_RespectRLS(t *testing.T) {
	f := setup(t)
	f.spend("2026-03-01", f.food, "100")
	other := testdb.NewUser(t, f.pool)
	amounts, _ := postedExpenses(f, other)
	testdb.Require(t, len(amounts) == 0, "other user sees %v", amounts)
}

func TestPostedViews_Currency(t *testing.T) {
	f := setup(t)
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		for _, v := range []string{"posted_expense_lines", "posted_income_lines", "draft_expense_lines", "draft_income_lines"} {
			rows, err := tx.Query(f.ctx, `SELECT currency FROM finance.`+v)
			if err != nil {
				return err
			}
			rows.Close()
		}
		return nil
	})
	testdb.Require(t, err == nil, "view 應有 currency 欄位：%v", err)
}

func TestCategories_CurrencyCheck(t *testing.T) {
	f := setup(t)
	insert := func(kind string, currency any) error {
		return db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
			_, err := tx.Exec(f.ctx, `INSERT INTO finance.categories (user_id, kind, name, currency) VALUES ($1, $2, 'x', $3)`, f.uid, kind, currency)
			return err
		})
	}
	testdb.Require(t, insert("expense", "USD") != nil, "非預算分類帶幣別應被擋")
	testdb.Require(t, insert("budget", nil) != nil, "預算分類無幣別應被擋")
	testdb.Require(t, insert("budget", "JPY") != nil, "不支援的幣別應被擋")
	testdb.Require(t, insert("budget", "USD") == nil, "預算分類帶 USD 應可建立")
}

func TestPostedBalanceSnapshots_BalanceOnOverridesEventDate(t *testing.T) {
	f := setup(t)
	acct := f.account("銀行", accounts.TypeCash)
	f.snapshot("2026-11-01", acct, "100")
	f.snapshot("2026-11-01", acct, "200")
	su := testdb.Superuser(t, f.pool)
	tag, err := su.Exec(f.ctx, `UPDATE finance.balance_snapshots SET delta = -1, balance_on = '2026-11-20'
		WHERE id = (SELECT id FROM finance.balance_snapshots WHERE amount = 100)`)
	testdb.Require(t, err == nil && tag.RowsAffected() == 1, "update: %v", err)

	got := map[string]string{}
	err = db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(f.ctx, `SELECT amount::text, occurred_on::text FROM finance.posted_balance_snapshots`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a, o string
			if err := rows.Scan(&a, &o); err != nil {
				return err
			}
			got[a] = o
		}
		return rows.Err()
	})
	testdb.Require(t, err == nil, "query: %v", err)
	testdb.Require(t, got["100.0000"] == "2026-11-20" && got["200.0000"] == "2026-11-01", "got %v", got)
}

func TestBalanceSnapshots_Checks(t *testing.T) {
	f := setup(t)
	acct := f.account("銀行", accounts.TypeCash)
	f.snapshot("2026-11-01", acct, "100")
	su := testdb.Superuser(t, f.pool)
	_, err := su.Exec(f.ctx, `UPDATE finance.balance_snapshots SET delta = 0`)
	wantCheck(t, err, "balance_snapshots_delta_nonzero")
	_, err = su.Exec(f.ctx, `UPDATE finance.balance_snapshots SET balance_on = '2026-11-20'`)
	wantCheck(t, err, "balance_snapshots_balance_on_needs_delta")
	_, err = su.Exec(f.ctx, `UPDATE finance.balance_snapshots SET delta = -1, balance_on = '2026-11-20'`)
	testdb.Require(t, err == nil, "合法組合: %v", err)
}

// wantCheck 要求 err 是指定名稱的 CHECK 違反（23514）。
func wantCheck(t *testing.T, err error, constraint string) {
	t.Helper()
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "23514" && pe.ConstraintName == constraint,
		"want CHECK %s, got %v", constraint, err)
}
