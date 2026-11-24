package networth

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func TestSnapshotTables_AppRoleCannotUpdateOrDelete(t *testing.T) {
	f := setup(t)
	f.importSnap("2026-10-31", "100", item("存款", "100"))
	for _, sql := range []string{
		`UPDATE analytics.net_worth_snapshots SET net_worth = 1`,
		`DELETE FROM analytics.net_worth_snapshots`,
		`UPDATE analytics.net_worth_snapshot_items SET amount_twd = 1`,
		`DELETE FROM analytics.net_worth_snapshot_items`,
	} {
		err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
			_, err := tx.Exec(f.ctx, sql)
			return err
		})
		var pe *pgconn.PgError
		testdb.Require(t, errors.As(err, &pe) && pe.Code == "42501", "%s: %v", sql, err)
	}
}

func TestSnapshotTables_RLSIsolation(t *testing.T) {
	f := setup(t)
	f.importSnap("2026-10-31", "100", item("存款", "100"))
	other := testdb.NewUser(t, f.pool)
	var heads, items int
	err := db.WithUserTx(f.ctx, f.pool, other, func(tx pgx.Tx) error {
		return tx.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM analytics.net_worth_snapshots), (SELECT count(*) FROM analytics.net_worth_snapshot_items)`).Scan(&heads, &items)
	})
	testdb.Require(t, err == nil && heads == 0 && items == 0, "other user sees %d/%d %v", heads, items, err)
}

func TestInsertSnapshot_RoundTrip(t *testing.T) {
	f := setup(t)
	f.importSnap("2026-10-31", "1200", item("存款", "1500"), item("貸款", "-300"))
	var got *Snapshot
	f.inTx(func(tx pgx.Tx) error {
		var err error
		got, err = snapshotAt(f.ctx, tx, "2026-10-31")
		return err
	})
	testdb.Require(t, got != nil && got.Source == SourceImport && got.Date == "2026-10-31" && len(got.Items) == 2, "got %+v", got)
	deq(t, "net worth", got.NetWorth, "1200")
	testdb.Require(t, got.Items[0].Label == "存款" && got.Items[1].Label == "貸款" && got.Items[0].AccountID == nil, "items %+v", got.Items)
	deq(t, "loan", got.Items[1].AmountTWD, "-300")
}

func TestSnapshotItems_CannotAttachToOtherUsersSnapshot(t *testing.T) {
	f := setup(t)
	f.importSnap("2026-10-31", "100")
	var sid string
	f.inTx(func(tx pgx.Tx) error {
		return tx.QueryRow(f.ctx, `SELECT id::text FROM analytics.net_worth_snapshots`).Scan(&sid)
	})
	other := testdb.NewUser(t, f.pool)
	err := db.WithUserTx(f.ctx, f.pool, other, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `INSERT INTO analytics.net_worth_snapshot_items (snapshot_id, user_id, position, label, amount_twd)
VALUES ($1::uuid, $2, 0, 'x', 1)`, sid, other)
		return err
	})
	var pe *pgconn.PgError
	testdb.Require(t, errors.As(err, &pe) && pe.Code == "23503", "want foreign key violation, got %v", err)
}
