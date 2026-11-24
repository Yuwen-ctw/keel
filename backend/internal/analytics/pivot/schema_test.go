package pivot_test

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"keel/internal/finance/categories"
	"keel/internal/platform/testdb"
)

func TestSchema_MetricTablesInAnalytics(t *testing.T) {
	f := setup(t)
	var inAnalytics, inFinance bool
	err := f.pool.QueryRow(f.ctx, `
SELECT to_regclass('analytics.metric_definitions') IS NOT NULL
   AND to_regclass('analytics.metric_definition_changes') IS NOT NULL,
       to_regclass('finance.metric_definitions') IS NOT NULL`).Scan(&inAnalytics, &inFinance)
	testdb.Require(t, err == nil && inAnalytics && !inFinance, "analytics=%v finance=%v err=%v", inAnalytics, inFinance, err)
}

func TestSchema_DraftViewsExcludePostedAndVoided(t *testing.T) {
	f := setup(t)
	food := f.category(categories.KindExpense, "伙食", nil)
	draft := f.draft("2026-11-01", food, "10")
	f.spend("2026-11-02", food, "20")
	voided := f.draft("2026-11-03", food, "30")
	f.inTx(func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE finance.expense_lines SET voided_at = now() WHERE event_id = $1`, voided.ID)
		return err
	})
	var ids []string
	f.inTx(func(tx pgx.Tx) error {
		rows, err := tx.Query(f.ctx, `SELECT event_id::text FROM finance.draft_expense_lines`)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	testdb.Require(t, len(ids) == 1 && ids[0] == draft.ID.String(), "draft_expense_lines = %v", ids)
}
