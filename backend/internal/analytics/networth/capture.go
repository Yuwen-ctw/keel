package networth

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/finance/accounts"
	"keel/internal/finance/reports"
	"keel/internal/platform/db"
)

// CaptureResult 是一次月底快照排程的結果。
type CaptureResult struct{ Created, Skipped, Deferred, Failed int }

// CaptureMonthEnds 為每位使用者補產生缺的月底淨值快照：範圍為淨值資料起點所在月的月底
// 到 today 上個月的月底（且不早於起點）。已有快照的月份跳過；即時計算不完整（缺價格或匯率）
// 時不寫入，留待下次執行。單一使用者失敗記為 Failed，不影響其他使用者。
func (s *Service) CaptureMonthEnds(ctx context.Context, today string) (CaptureResult, error) {
	var res CaptureResult
	t, err := validDate("today", today)
	if err != nil {
		return res, err
	}
	last := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	rows, err := s.Pool.Query(ctx, `SELECT * FROM analytics.snapshot_users()`)
	if err != nil {
		return res, err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return res, err
	}
	for _, uid := range users {
		var r CaptureResult
		err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
			r = CaptureResult{}
			return s.captureUser(ctx, tx, uid, last, &r)
		})
		if err != nil {
			log.Printf("snapshot: user_id=%s 失敗：%v", uid, err)
			res.Failed++
			continue
		}
		res.Created += r.Created
		res.Skipped += r.Skipped
		res.Deferred += r.Deferred
	}
	return res, nil
}

// itemsFromNetWorth 把即時計算的資產負債轉成快照的組成項目：各帳戶的台幣價值（負債為負數），
// 依名稱排序；缺金額的帳戶不列入。
func itemsFromNetWorth(nw reports.NetWorth) []Item {
	items := []Item{}
	for _, l := range slices.Concat(nw.Assets, nw.Liabilities) {
		if l.AmountTWD == nil {
			continue
		}
		amt := *l.AmountTWD
		if accounts.Type(l.Type).IsLiability() {
			amt = amt.Neg()
		}
		id := l.AccountID
		items = append(items, Item{Label: l.Name, AccountID: &id, AmountTWD: amt})
	}
	slices.SortStableFunc(items, func(a, b Item) int { return strings.Compare(a.Label, b.Label) })
	return items
}

func (s *Service) captureUser(ctx context.Context, tx pgx.Tx, uid uuid.UUID, last time.Time, r *CaptureResult) error {
	start, err := s.Valuer.ValuationStart(ctx, tx)
	if err != nil || start == "" {
		return err
	}
	st, err := time.Parse(dateLayout, start)
	if err != nil {
		return err
	}
	for m := time.Date(st.Year(), st.Month(), 1, 0, 0, 0, 0, time.UTC); ; m = m.AddDate(0, 1, 0) {
		me := m.AddDate(0, 1, -1)
		if me.After(last) {
			return nil
		}
		d := me.Format(dateLayout)
		snap, err := snapshotAt(ctx, tx, d)
		if err != nil {
			return err
		}
		if snap != nil {
			r.Skipped++
			continue
		}
		nw, err := s.Valuer.ComputeNetWorth(ctx, tx, d)
		if err != nil {
			return err
		}
		if nw.Incomplete {
			r.Deferred++
			continue
		}
		err = insertSnapshot(ctx, tx, uid, Snapshot{Date: d, Source: SourceComputed, NetWorth: nw.NetWorth, Items: itemsFromNetWorth(nw)}, "")
		if errors.Is(err, errSnapshotExists) {
			// 另一個同時執行的排程已先寫入：快照凍結，視為跳過。
			r.Skipped++
			continue
		}
		if err != nil {
			return err
		}
		r.Created++
	}
}
