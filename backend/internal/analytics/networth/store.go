package networth

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const snapshotHeadCols = `id, to_char(date, 'YYYY-MM-DD'), source, net_worth`

// snapshotAt 讀取 date 當天的月底淨值快照與組成項目；沒有時回傳 nil。
func snapshotAt(ctx context.Context, tx pgx.Tx, date string) (*Snapshot, error) {
	m, err := snapshotsBetween(ctx, tx, date, date)
	if err != nil {
		return nil, err
	}
	return m[date], nil
}

// snapshotsBetween 讀取 [from, to] 內所有快照，以日期為鍵。
func snapshotsBetween(ctx context.Context, tx pgx.Tx, from, to string) (map[string]*Snapshot, error) {
	rows, err := tx.Query(ctx, `SELECT `+snapshotHeadCols+` FROM analytics.net_worth_snapshots
WHERE date BETWEEN $1::date AND $2::date ORDER BY date`, from, to)
	if err != nil {
		return nil, err
	}
	out := map[string]*Snapshot{}
	byID := map[uuid.UUID]*Snapshot{}
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		s := &Snapshot{Items: []Item{}}
		if err := rows.Scan(&id, &s.Date, &s.Source, &s.NetWorth); err != nil {
			rows.Close()
			return nil, err
		}
		out[s.Date], byID[id] = s, s
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err = tx.Query(ctx, `SELECT snapshot_id, label, account_id, amount_twd FROM analytics.net_worth_snapshot_items
WHERE snapshot_id = ANY($1) ORDER BY snapshot_id, position`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sid uuid.UUID
		var it Item
		if err := rows.Scan(&sid, &it.Label, &it.AccountID, &it.AmountTWD); err != nil {
			return nil, err
		}
		byID[sid].Items = append(byID[sid].Items, it)
	}
	return out, rows.Err()
}

// earliestSnapshot 回傳最早的快照日期；沒有時為空字串。
func earliestSnapshot(ctx context.Context, tx pgx.Tx) (string, error) {
	var d string
	err := tx.QueryRow(ctx, `SELECT coalesce(to_char(min(date), 'YYYY-MM-DD'), '') FROM analytics.net_worth_snapshots`).Scan(&d)
	return d, err
}

// errSnapshotExists 表示該日已有快照；快照凍結，不覆寫。
var errSnapshotExists = errors.New("該日已有月底淨值快照")

// insertSnapshot 新增一筆快照與其組成項目（position 依 Items 順序）。
func insertSnapshot(ctx context.Context, tx pgx.Tx, uid uuid.UUID, s Snapshot, sourceRef string) error {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `INSERT INTO analytics.net_worth_snapshots (user_id, date, net_worth, source, source_ref)
VALUES ($1, $2::date, $3, $4, $5) ON CONFLICT (user_id, date) DO NOTHING RETURNING id`,
		uid, s.Date, s.NetWorth, s.Source, sourceRef).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errSnapshotExists
	}
	if err != nil {
		return err
	}
	for i, it := range s.Items {
		if _, err := tx.Exec(ctx, `INSERT INTO analytics.net_worth_snapshot_items (snapshot_id, user_id, position, label, account_id, amount_twd)
VALUES ($1, $2, $3, $4, $5, $6)`, id, uid, i, it.Label, it.AccountID, it.AmountTWD); err != nil {
			return err
		}
	}
	return nil
}
