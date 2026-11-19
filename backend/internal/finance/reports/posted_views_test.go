package reports_test

import (
	"testing"

	"github.com/jackc/pgx/v5"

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
