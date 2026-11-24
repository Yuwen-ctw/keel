// Package networth 是分析層的淨值：單日淨值、淨值趨勢、期間變化與月底淨值快照。
//
// 某一天的淨值依同一條規則決定：那天有月底快照就讀快照；否則在淨值資料起點（最早一筆已入帳
// 餘額快照）之後就即時計算；否則沒有資料。即時計算透過財務模組的估值介面（Valuer）取得。
package networth

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/finance/reports"
	"keel/internal/market"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// Valuer 是財務模組公開的估值介面；呼叫端已在使用者的 RLS 交易內。
type Valuer interface {
	ComputeNetWorth(ctx context.Context, tx pgx.Tx, asOf string) (reports.NetWorth, error)
	ValuationStart(ctx context.Context, tx pgx.Tx) (string, error)
	InvestmentChange(ctx context.Context, tx pgx.Tx, from, to string, startFx, endFx *market.Quote) (decimal.Decimal, bool, error)
}

// Service 提供分析層的淨值查詢。
type Service struct {
	Pool   *pgxpool.Pool
	Valuer Valuer
}

// 快照來源為 import、computed；淨值點另有 live（即時計算）。
const (
	SourceImport   = "import"
	SourceComputed = "computed"
	SourceLive     = reports.SourceLive
)

const (
	dateLayout = "2006-01-02"
	// maxSeriesPoints 是每月淨值趨勢一次最多的點數；maxDailySeriesPoints 是每日或每週的上限。
	maxSeriesPoints      = 600
	maxDailySeriesPoints = 400
)

// Item 是快照的一個組成項目。
type Item struct {
	Label     string          `json:"label"`
	AccountID *uuid.UUID      `json:"account_id"`
	AmountTWD decimal.Decimal `json:"amount_twd"`
}

// Snapshot 是一筆月底淨值快照。
type Snapshot struct {
	Date     string          `json:"date"`
	Source   string          `json:"source"`
	NetWorth decimal.Decimal `json:"net_worth"`
	Items    []Item          `json:"items"`
}

// Excluded 是未計入的草稿筆數（只在即時計算時有意義）。
type Excluded struct {
	DraftCount int `json:"draft_count"`
}

// Value 是某一天的淨值：有快照時 Snapshot 非 nil；即時計算時 Live 非 nil；兩者皆 nil 代表沒有資料。
type Value struct {
	AsOf           string            `json:"as_of"`
	Available      bool              `json:"available"`
	Source         string            `json:"source"`
	NetWorth       decimal.Decimal   `json:"net_worth"`
	Incomplete     bool              `json:"incomplete"`
	Snapshot       *Snapshot         `json:"snapshot,omitempty"`
	Live           *reports.NetWorth `json:"live,omitempty"`
	ValuationStart string            `json:"valuation_start"`
	Excluded       Excluded          `json:"excluded"`
}

// Point 是淨值趨勢的一個點。
type Point struct {
	Date       string          `json:"date"`
	NetWorth   decimal.Decimal `json:"net_worth"`
	Source     string          `json:"source"`
	Incomplete bool            `json:"incomplete"`
}

// SeriesResult 是淨值趨勢；沒有資料的日期不輸出。Excluded 為 to 當天即時計算時未計入的草稿。
type SeriesResult struct {
	Points   []Point  `json:"points"`
	Excluded Excluded `json:"excluded"`
}

// Change 是期間淨值變化；兩端都是即時計算時才拆出投資市值變動（Split）。
// 某一端沒有資料（Available=false）時，該端與 Change、Other 為 nil，不以 0 代替。
type Change struct {
	From             string           `json:"from"`
	To               string           `json:"to"`
	StartAvailable   bool             `json:"start_available"`
	EndAvailable     bool             `json:"end_available"`
	Start            *decimal.Decimal `json:"start"`
	End              *decimal.Decimal `json:"end"`
	Change           *decimal.Decimal `json:"change"`
	InvestmentChange decimal.Decimal  `json:"investment_change"`
	Other            *decimal.Decimal `json:"other"`
	Split            bool             `json:"split"`
	// Incomplete 表示任一端沒有資料或不完整，或有籃子未計入投資市值變動。
	Incomplete bool     `json:"incomplete"`
	Excluded   Excluded `json:"excluded"`
}

func validDate(field, v string) (time.Time, error) {
	d, err := time.Parse(dateLayout, v)
	if err != nil {
		return d, apperr.Invalid(field, "日期格式必須是 YYYY-MM-DD")
	}
	return d, nil
}

// resolve 依規則決定 asOf 的淨值；snap 為該日的快照（沒有時為 nil），start 為淨值資料起點。
func (s *Service) resolve(ctx context.Context, tx pgx.Tx, asOf, start string, snap *Snapshot) (Value, error) {
	v := Value{AsOf: asOf, ValuationStart: start}
	if snap != nil {
		v.Available, v.Source, v.NetWorth, v.Snapshot = true, snap.Source, snap.NetWorth, snap
		return v, nil
	}
	if start == "" || asOf < start {
		return v, nil
	}
	nw, err := s.Valuer.ComputeNetWorth(ctx, tx, asOf)
	if err != nil {
		return v, err
	}
	v.Available, v.Source, v.NetWorth, v.Incomplete, v.Live = true, SourceLive, nw.NetWorth, nw.Incomplete, &nw
	v.Excluded.DraftCount = nw.Excluded.DraftCount
	return v, nil
}

// At 回傳 asOf 當天的淨值。
func (s *Service) At(ctx context.Context, uid uuid.UUID, asOf string) (Value, error) {
	if _, err := validDate("as_of", asOf); err != nil {
		return Value{}, err
	}
	var out Value
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		start, err := s.Valuer.ValuationStart(ctx, tx)
		if err != nil {
			return err
		}
		snap, err := snapshotAt(ctx, tx, asOf)
		if err != nil {
			return err
		}
		out, err = s.resolve(ctx, tx, asOf, start, snap)
		return err
	})
	return out, err
}

// Series 回傳淨值趨勢，最後一點為 to 當天（有資料時）。
// interval 為 month（預設）：from 所在月到 to 前一個月的每月最後一天，最多 600 點；省略 from 時，
// 從最早快照與淨值資料起點中較早者開始，兩者皆無時從 to 的一年前開始。
// week：from（含）到 to（不含）的每個週日；day：from 到 to 每日；兩者最多 400 點。
// 三種間隔都包含區間內的每個月底。
func (s *Service) Series(ctx context.Context, uid uuid.UUID, from, to, interval string) (SeriesResult, error) {
	out := SeriesResult{Points: []Point{}}
	t, err := validDate("to", to)
	if err != nil {
		return out, err
	}
	if interval != "" && interval != "month" && interval != "week" && interval != "day" {
		return out, apperr.Invalid("interval", "間隔必須是 day、week 或 month")
	}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		start, err := s.Valuer.ValuationStart(ctx, tx)
		if err != nil {
			return err
		}
		if from == "" && (interval == "" || interval == "month") {
			earliest, err := earliestSnapshot(ctx, tx)
			if err != nil {
				return err
			}
			from = defaultFrom(earliest, start, t)
		}
		if from == "" {
			return apperr.Invalid("from", "週、日間隔必須指定 from")
		}
		f, err := validDate("from", from)
		if err != nil {
			return err
		}
		if f.After(t) {
			return apperr.Invalid("from", "起始日期不得晚於結束日期")
		}
		grid, err := gridDates(f, t, interval)
		if err != nil {
			return err
		}
		snaps, err := snapshotsBetween(ctx, tx, grid[0], to)
		if err != nil {
			return err
		}
		toLive := false
		for _, d := range grid {
			v, err := s.resolve(ctx, tx, d, start, snaps[d])
			if err != nil {
				return err
			}
			if !v.Available {
				continue
			}
			out.Points = append(out.Points, Point{Date: d, NetWorth: v.NetWorth, Source: v.Source, Incomplete: v.Incomplete})
			if d == to && v.Source == SourceLive {
				out.Excluded, toLive = v.Excluded, true
			}
		}
		if !toLive {
			nw, err := s.Valuer.ComputeNetWorth(ctx, tx, to)
			if err != nil {
				return err
			}
			out.Excluded.DraftCount = nw.Excluded.DraftCount
		}
		return nil
	})
	return out, err
}

// defaultFrom 是 month 趨勢省略 from 時的起點。
func defaultFrom(earliest, start string, to time.Time) string {
	cands := []string{}
	for _, d := range []string{earliest, start} {
		if d != "" {
			cands = append(cands, d)
		}
	}
	if len(cands) == 0 {
		return to.AddDate(-1, 0, 0).Format(dateLayout)
	}
	return min(slices.Min(cands), to.Format(dateLayout))
}

// gridDates 產生趨勢的日期網格（已排序、不重複），最後一個為 to。
func gridDates(f, t time.Time, interval string) ([]string, error) {
	set := map[string]bool{t.Format(dateLayout): true}
	monthEnds := func() {
		for m := time.Date(f.Year(), f.Month(), 1, 0, 0, 0, 0, time.UTC); ; m = m.AddDate(0, 1, 0) {
			me := m.AddDate(0, 1, -1)
			if !me.Before(t) {
				return
			}
			if !me.Before(f) {
				set[me.Format(dateLayout)] = true
			}
		}
	}
	switch interval {
	case "", "month":
		if months := (t.Year()-f.Year())*12 + int(t.Month()) - int(f.Month()); months+1 > maxSeriesPoints {
			return nil, apperr.Invalid("from", "淨值趨勢最多 600 個點，請縮短日期範圍")
		}
		monthEnds()
	case "day":
		if days := int(t.Sub(f).Hours()/24) + 1; days > maxDailySeriesPoints {
			return nil, apperr.Invalid("from", "每日淨值趨勢最多 400 個點，請縮短日期範圍")
		}
		for d := f; d.Before(t); d = d.AddDate(0, 0, 1) {
			set[d.Format(dateLayout)] = true
		}
	case "week":
		first := f.AddDate(0, 0, (7-int(f.Weekday()))%7) // from 當天或之後的第一個週日
		for d := first; d.Before(t); d = d.AddDate(0, 0, 7) {
			set[d.Format(dateLayout)] = true
		}
		monthEnds()
		if len(set) > maxDailySeriesPoints {
			return nil, apperr.Invalid("from", "每週淨值趨勢最多 400 個點，請縮短日期範圍")
		}
	}
	out := make([]string, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	slices.Sort(out)
	return out, nil
}

// Change 計算 from 到 to 的淨值變化。
func (s *Service) Change(ctx context.Context, uid uuid.UUID, from, to string) (Change, error) {
	f, err := validDate("from", from)
	if err != nil {
		return Change{}, err
	}
	t, err := validDate("to", to)
	if err != nil {
		return Change{}, err
	}
	if f.After(t) {
		return Change{}, apperr.Invalid("from", "起始日期不得晚於結束日期")
	}
	out := Change{From: from, To: to}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		start, err := s.Valuer.ValuationStart(ctx, tx)
		if err != nil {
			return err
		}
		snaps, err := snapshotsBetween(ctx, tx, from, to)
		if err != nil {
			return err
		}
		a, err := s.resolve(ctx, tx, from, start, snaps[from])
		if err != nil {
			return err
		}
		b, err := s.resolve(ctx, tx, to, start, snaps[to])
		if err != nil {
			return err
		}
		out.StartAvailable, out.EndAvailable, out.Excluded = a.Available, b.Available, b.Excluded
		if a.Available {
			out.Start = &a.NetWorth
		}
		if b.Available {
			out.End = &b.NetWorth
		}
		out.Incomplete = !a.Available || !b.Available || a.Incomplete || b.Incomplete
		if !a.Available || !b.Available {
			return nil
		}
		ch := b.NetWorth.Sub(a.NetWorth)
		out.Change = &ch
		if a.Source != SourceLive || b.Source != SourceLive {
			out.Other = &ch
			return nil
		}
		inv, inc, err := s.Valuer.InvestmentChange(ctx, tx, from, to, a.Live.Fx, b.Live.Fx)
		if err != nil {
			return err
		}
		other := ch.Sub(inv)
		out.InvestmentChange, out.Split, out.Other = inv, true, &other
		out.Incomplete = out.Incomplete || inc
		return nil
	})
	return out, err
}
