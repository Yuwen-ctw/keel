package reports

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

const (
	sourceComputed = "computed"
	sourceSnapshot = "snapshot"
)

// SnapshotParts 是匯入的歷史淨值快照的日期與各組成項目；未提供的項目為 nil。
type SnapshotParts struct {
	Date               string           `json:"date"`
	Deposits           *decimal.Decimal `json:"deposits"`
	DomesticSecurities *decimal.Decimal `json:"domestic_securities"`
	ForeignSecurities  *decimal.Decimal `json:"foreign_securities"`
	Insurance          *decimal.Decimal `json:"insurance"`
	Loans              *decimal.Decimal `json:"loans"`
	StableAssets       *decimal.Decimal `json:"stable_assets"`
}

// snapshotBoundary 回傳使用者最新的快照日期；沒有快照時為空字串。
func snapshotBoundary(ctx context.Context, tx pgx.Tx) (string, error) {
	var b string
	err := tx.QueryRow(ctx, `SELECT coalesce(to_char(max(date), 'YYYY-MM-DD'), '') FROM finance.net_worth_snapshots`).Scan(&b)
	return b, err
}

// netWorthAt 在 asOf 不晚於快照分界日時讀取最近一筆快照，其餘情況即時計算。
func (s *Service) netWorthAt(ctx context.Context, tx pgx.Tx, asOf, boundary string) (NetWorth, error) {
	if boundary == "" || asOf > boundary {
		nw, _, err := s.netWorth(ctx, tx, asOf)
		nw.Source = sourceComputed
		return nw, err
	}
	out := NetWorth{AsOf: asOf, Assets: []AssetLine{}, Liabilities: []AssetLine{}, Missing: []string{}, Source: sourceSnapshot}
	var p SnapshotParts
	err := tx.QueryRow(ctx, `
SELECT to_char(date, 'YYYY-MM-DD'), net_worth, deposits, domestic_securities, foreign_securities, insurance, loans, stable_assets
FROM finance.net_worth_snapshots
WHERE date <= $1::date
ORDER BY date DESC
LIMIT 1`, asOf).Scan(&p.Date, &out.NetWorth, &p.Deposits, &p.DomesticSecurities, &p.ForeignSecurities, &p.Insurance, &p.Loans, &p.StableAssets)
	if errors.Is(err, pgx.ErrNoRows) {
		out.Incomplete = true
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Snapshot = &p
	out.Incomplete = p.Date[:7] != asOf[:7]
	return out, nil
}
