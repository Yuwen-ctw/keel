package reports

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/finance/investments"
	"keel/internal/finance/prices"
	"keel/internal/market"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

const (
	dateLayout = "2006-01-02"
	usdTWD     = "USDTWD"
)

// AssetLine 是淨值中的一個帳戶項目。
type AssetLine struct {
	AccountID uuid.UUID `json:"account_id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Currency  string    `json:"currency"`
	// Amount 為帳戶幣別金額；從未更新或缺價格時為 nil。AmountTWD 另在缺匯率時為 nil。
	Amount    *decimal.Decimal `json:"amount"`
	AmountTWD *decimal.Decimal `json:"amount_twd"`
	// AsOfDate 為餘額快照或價格的日期；從未更新為空字串。
	AsOfDate string `json:"as_of_date"`
}

// NetWorth 是 as_of 當天即時計算的資產負債；合計只加總可計算的項目。
type NetWorth struct {
	AsOf             string          `json:"as_of"`
	Assets           []AssetLine     `json:"assets"`
	Liabilities      []AssetLine     `json:"liabilities"`
	TotalAssets      decimal.Decimal `json:"total_assets"`
	TotalLiabilities decimal.Decimal `json:"total_liabilities"`
	NetWorth         decimal.Decimal `json:"net_worth"`
	// Incomplete 表示有項目因缺價格或缺匯率而未計入；Missing 列出缺價格的代號與缺匯率時的 "USDTWD"。
	Incomplete bool          `json:"incomplete"`
	Missing    []string      `json:"missing"`
	Fx         *market.Quote `json:"fx"`
	Excluded   struct {
		DraftCount int `json:"draft_count"` // as_of 以前的草稿餘額快照與草稿投資交易筆數
	} `json:"excluded"`
	// Source 為 "computed"（即時計算）或 "snapshot"（匯入的歷史快照，此時沒有資產負債明細）。
	Source   string         `json:"source"`
	Snapshot *SnapshotParts `json:"snapshot,omitempty"`
}

// NetWorthChange 是期間淨值變化，拆成投資市值變動與其餘變化；金額皆為台幣。
type NetWorthChange struct {
	From   string          `json:"from"`
	To     string          `json:"to"`
	Start  decimal.Decimal `json:"start"`  // from 當天的淨值
	End    decimal.Decimal `json:"end"`    // to 當天的淨值
	Change decimal.Decimal `json:"change"` // End − Start
	// InvestmentChange = Σ 籃子（期末總值 × To 匯率 − 期初總值 × From 匯率 − 期間淨流入 × To 匯率）；
	// 台幣籃子匯率為 1，期間流量一律以 To 的匯率換算。美元籃子缺 To 匯率，或期初總值不為 0 而缺 From 匯率時不計入並標記 incomplete。
	InvestmentChange decimal.Decimal `json:"investment_change"`
	Other            decimal.Decimal `json:"other"` // Change − InvestmentChange
	// Incomplete 表示期初或期末淨值不完整，或有籃子因缺價格或缺匯率而未計入投資市值變動。
	Incomplete bool `json:"incomplete"`
	Excluded   struct {
		DraftCount int `json:"draft_count"` // to 以前的草稿餘額快照與草稿投資交易筆數
	} `json:"excluded"`
}

// NetWorthPoint 是淨值趨勢的一個點。
type NetWorthPoint struct {
	Date       string          `json:"date"`
	NetWorth   decimal.Decimal `json:"net_worth"`
	Incomplete bool            `json:"incomplete"`
	Source     string          `json:"source"`
}

// maxSeriesPoints 是淨值趨勢一次最多計算的點數。
const maxSeriesPoints = 600

// maxDailySeriesPoints 是每日或每週淨值趨勢一次最多計算的點數。
const maxDailySeriesPoints = 400

// NetWorthSeriesResult 是淨值趨勢；Excluded 為 to 以前未計入的草稿筆數。
type NetWorthSeriesResult struct {
	Points []NetWorthPoint `json:"points"`
	// SnapshotBoundary 為最新快照日期；此日（含）以前讀快照，之後即時計算；沒有快照時為空字串。
	SnapshotBoundary string `json:"snapshot_boundary"`
	// SnapshotStart 為最早快照日期；沒有快照時為空字串。
	SnapshotStart string `json:"snapshot_start"`
	Excluded      struct {
		DraftCount int `json:"draft_count"`
	} `json:"excluded"`
}

// Unallocated 是未分配的錢：現金存款台幣合計 − 信用卡未繳合計 − 預算餘額合計。
type Unallocated struct {
	AsOf          string          `json:"as_of"`
	CashTWD       decimal.Decimal `json:"cash_twd"`
	CreditCardTWD decimal.Decimal `json:"credit_card_twd"`
	BudgetTotal   decimal.Decimal `json:"budget_total"`
	Amount        decimal.Decimal `json:"amount"`
	Accounts      []AssetLine     `json:"accounts"` // 現金與信用卡帳戶，含最後更新日期
	Incomplete    bool            `json:"incomplete"`
	Excluded      struct {
		DraftCount int `json:"draft_count"` // as_of 以前淨值與預算餘額未計入的草稿筆數合計
	} `json:"excluded"`
}

func validDate(field, v string) (time.Time, error) {
	d, err := time.Parse(dateLayout, v)
	if err != nil {
		return d, apperr.Invalid(field, "日期格式必須是 YYYY-MM-DD")
	}
	return d, nil
}

// NetWorth 以 asOf 當天或之前最新的已入帳餘額快照、籃子市值與匯率即時計算淨值，不儲存結果。
func (s *Service) NetWorth(ctx context.Context, uid uuid.UUID, asOf string) (NetWorth, error) {
	if _, err := validDate("as_of", asOf); err != nil {
		return NetWorth{}, err
	}
	var out NetWorth
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		boundary, err := snapshotBoundary(ctx, tx)
		if err != nil {
			return err
		}
		out, err = s.netWorthAt(ctx, tx, asOf, boundary)
		return err
	})
	return out, err
}

// NetWorthSeries 回傳淨值趨勢，最後一點一律為 to 當天。
// interval 為 month（預設）：from 所在月份到 to 前一個月的每月最後一天，最多 600 點；
// month 的 from 可省略：從最早快照日期開始，沒有快照時從 to 的一年前開始。
// week：from（含）到 to（不含）之間的每個週日，最多 400 點；day：from 到 to 每日，最多 400 點。
func (s *Service) NetWorthSeries(ctx context.Context, uid uuid.UUID, from, to, interval string) (NetWorthSeriesResult, error) {
	out := NetWorthSeriesResult{Points: []NetWorthPoint{}}
	t, err := validDate("to", to)
	if err != nil {
		return out, err
	}
	var snapStart, boundary string
	if err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT coalesce(to_char(min(date), 'YYYY-MM-DD'), '') FROM finance.net_worth_snapshots`).Scan(&snapStart); err != nil {
			return err
		}
		var err error
		boundary, err = snapshotBoundary(ctx, tx)
		return err
	}); err != nil {
		return out, err
	}
	out.SnapshotStart = snapStart
	if from == "" && (interval == "" || interval == "month") {
		switch {
		case snapStart == "":
			from = t.AddDate(-1, 0, 0).Format(dateLayout)
		case snapStart > to:
			from = to
		default:
			from = snapStart
		}
	}
	f, err := validDate("from", from)
	if err != nil {
		return out, err
	}
	if f.After(t) {
		return out, apperr.Invalid("from", "起始日期不得晚於結束日期")
	}
	var dates []string
	switch interval {
	case "", "month":
		if months := (t.Year()-f.Year())*12 + int(t.Month()) - int(f.Month()); months+1 > maxSeriesPoints {
			return out, apperr.Invalid("from", "淨值趨勢最多 600 個點，請縮短日期範圍")
		}
		for m := time.Date(f.Year(), f.Month(), 1, 0, 0, 0, 0, time.UTC); m.Year() < t.Year() || (m.Year() == t.Year() && m.Month() < t.Month()); m = m.AddDate(0, 1, 0) {
			dates = append(dates, m.AddDate(0, 1, -1).Format(dateLayout))
		}
	case "day":
		if days := int(t.Sub(f).Hours()/24) + 1; days > maxDailySeriesPoints {
			return out, apperr.Invalid("from", "每日淨值趨勢最多 400 個點，請縮短日期範圍")
		}
		var start time.Time
		dates, start = snapshotDates(f, t, boundary)
		for d := start; d.Before(t); d = d.AddDate(0, 0, 1) {
			dates = append(dates, d.Format(dateLayout))
		}
	case "week":
		var start time.Time
		dates, start = snapshotDates(f, t, boundary)
		first := start.AddDate(0, 0, (7-int(start.Weekday()))%7) // 起點當天或之後的第一個週日
		for d := first; d.Before(t); d = d.AddDate(0, 0, 7) {
			dates = append(dates, d.Format(dateLayout))
		}
		if len(dates)+1 > maxDailySeriesPoints {
			return out, apperr.Invalid("from", "每週淨值趨勢最多 400 個點，請縮短日期範圍")
		}
	default:
		return out, apperr.Invalid("interval", "間隔必須是 day、week 或 month")
	}
	dates = append(dates, to)

	out.Points = make([]NetWorthPoint, 0, len(dates))
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		boundary, err := snapshotBoundary(ctx, tx)
		if err != nil {
			return err
		}
		out.SnapshotBoundary = boundary
		for _, d := range dates {
			nw, err := s.netWorthAt(ctx, tx, d, boundary)
			if err != nil {
				return err
			}
			out.Points = append(out.Points, NetWorthPoint{Date: d, NetWorth: nw.NetWorth, Incomplete: nw.Incomplete, Source: nw.Source})
			out.Excluded.DraftCount = nw.Excluded.DraftCount // 最後一點為 to
		}
		return nil
	})
	return out, err
}

// snapshotDates 回傳 day/week 趨勢在快照區間內的點，以及其後每日／每週點的起算日。
// from 不晚於快照分界日時，分界日（含）以前只取 [from, 分界日] 內的每月最後一天（快照點）與分界日本身，
// 並從分界日隔天起算；否則不產生快照點，從 from 起算。to 本身由呼叫端加入，故不在此重複。
func snapshotDates(f, t time.Time, boundary string) ([]string, time.Time) {
	var dates []string
	if boundary == "" {
		return dates, f
	}
	b, err := time.Parse(dateLayout, boundary)
	if err != nil || f.After(b) {
		return dates, f
	}
	for m := time.Date(f.Year(), f.Month(), 1, 0, 0, 0, 0, time.UTC); ; m = m.AddDate(0, 1, 0) {
		me := m.AddDate(0, 1, -1)
		if me.After(b) || !me.Before(t) {
			break
		}
		if !me.Before(f) {
			dates = append(dates, me.Format(dateLayout))
		}
	}
	if b.Before(t) && !slices.Contains(dates, boundary) {
		dates = append(dates, boundary)
	}
	return dates, b.AddDate(0, 0, 1)
}

// NetWorthChange 計算 from 到 to 的淨值變化；期間淨流入只計 from < occurred_on <= to 的籃子流量。
func (s *Service) NetWorthChange(ctx context.Context, uid uuid.UUID, from, to string) (NetWorthChange, error) {
	f, err := validDate("from", from)
	if err != nil {
		return NetWorthChange{}, err
	}
	t, err := validDate("to", to)
	if err != nil {
		return NetWorthChange{}, err
	}
	if f.After(t) {
		return NetWorthChange{}, apperr.Invalid("from", "起始日期不得晚於結束日期")
	}
	out := NetWorthChange{From: from, To: to}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		boundary, err := snapshotBoundary(ctx, tx)
		if err != nil {
			return err
		}
		start, err := s.netWorthAt(ctx, tx, from, boundary)
		if err != nil {
			return err
		}
		end, err := s.netWorthAt(ctx, tx, to, boundary)
		if err != nil {
			return err
		}
		out.Start, out.End = start.NetWorth, end.NetWorth
		out.Incomplete = start.Incomplete || end.Incomplete
		out.Excluded.DraftCount = end.Excluded.DraftCount
		if start.Source == sourceSnapshot || end.Source == sourceSnapshot {
			// 快照沒有籃子明細，無法拆分投資市值變動。
			out.Incomplete = true
			return nil
		}

		rows, err := tx.Query(ctx, `SELECT id FROM finance.accounts WHERE type = $1 ORDER BY id`, string(accounts.TypeBrokerage))
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		inv := investments.Service{Pool: s.Pool}
		for _, id := range ids {
			b0, err := inv.Basket(ctx, tx, id, from)
			if err != nil {
				return err
			}
			b1, err := inv.Basket(ctx, tx, id, to)
			if err != nil {
				return err
			}
			if b0.TotalValue == nil || b1.TotalValue == nil {
				out.Incomplete = true
				continue
			}
			net, err := inv.NetInflow(ctx, tx, id, from, to)
			if err != nil {
				return err
			}
			d := b1.TotalValue.Sub(*b0.TotalValue).Sub(net)
			if b1.Currency == "USD" {
				// 期初總值以 from 的匯率、期末總值與期間流量以 to 的匯率換算，與期初、期末淨值一致。
				if end.Fx == nil || (!b0.TotalValue.IsZero() && start.Fx == nil) {
					out.Incomplete = true
					continue
				}
				d = b1.TotalValue.Sub(net).Mul(end.Fx.Value)
				if !b0.TotalValue.IsZero() {
					d = d.Sub(b0.TotalValue.Mul(start.Fx.Value))
				}
			}
			out.InvestmentChange = out.InvestmentChange.Add(d)
		}
		return nil
	})
	out.Change = out.End.Sub(out.Start)
	out.Other = out.Change.Sub(out.InvestmentChange)
	return out, err
}

// Unallocated 計算 asOf 當天未分配的錢；現金或信用卡缺匯率時標記 incomplete，該項不計入。
func (s *Service) Unallocated(ctx context.Context, uid uuid.UUID, asOf string) (Unallocated, error) {
	if _, err := validDate("as_of", asOf); err != nil {
		return Unallocated{}, err
	}
	out := Unallocated{AsOf: asOf, Accounts: []AssetLine{}}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		nw, broken, err := s.netWorth(ctx, tx, asOf)
		if err != nil {
			return err
		}
		for _, l := range slices.Concat(nw.Assets, nw.Liabilities) {
			if l.Type != string(accounts.TypeCash) && l.Type != string(accounts.TypeCreditCard) {
				continue
			}
			out.Accounts = append(out.Accounts, l)
			if broken[l.AccountID] {
				out.Incomplete = true
			}
			if l.AmountTWD == nil {
				continue
			}
			if l.Type == string(accounts.TypeCash) {
				out.CashTWD = out.CashTWD.Add(*l.AmountTWD)
			} else {
				out.CreditCardTWD = out.CreditCardTWD.Add(*l.AmountTWD)
			}
		}
		mFrom, mTo, err := monthRange(asOf, "")
		if err != nil {
			return err
		}
		bb, err := budgetBalances(ctx, tx, asOf, mFrom, mTo)
		if err != nil {
			return err
		}
		for _, b := range bb.Budgets {
			out.BudgetTotal = out.BudgetTotal.Add(b.Balance)
		}
		out.Excluded.DraftCount = nw.Excluded.DraftCount + bb.Excluded.DraftCount
		return nil
	})
	out.Amount = out.CashTWD.Sub(out.CreditCardTWD).Sub(out.BudgetTotal)
	return out, err
}

// netWorth 在呼叫端的 RLS 交易內計算淨值；另回傳因缺價格或缺匯率而無法計算的帳戶。
// 所有帳戶（含已關閉）都計入；asOf 需已驗證。
func (s *Service) netWorth(ctx context.Context, tx pgx.Tx, asOf string) (NetWorth, map[uuid.UUID]bool, error) {
	out := NetWorth{AsOf: asOf, Assets: []AssetLine{}, Liabilities: []AssetLine{}, Missing: []string{}}
	broken := map[uuid.UUID]bool{}
	rows, err := tx.Query(ctx, `
SELECT a.id, a.name, a.type, a.currency, l.amount, coalesce(to_char(l.occurred_on, 'YYYY-MM-DD'), '')
FROM finance.accounts a
LEFT JOIN LATERAL (
    SELECT bs.amount, bs.occurred_on
    FROM finance.posted_balance_snapshots bs
    WHERE bs.account_id = a.id AND bs.occurred_on <= $1::date
    ORDER BY bs.occurred_on DESC, bs.confirmed_at DESC, bs.created_at DESC
    LIMIT 1
) l ON a.type <> 'brokerage'
ORDER BY a.name, a.id`, asOf)
	if err != nil {
		return out, nil, err
	}
	lines, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (AssetLine, error) {
		var l AssetLine
		err := r.Scan(&l.AccountID, &l.Name, &l.Type, &l.Currency, &l.Amount, &l.AsOfDate)
		return l, err
	})
	if err != nil {
		return out, nil, err
	}

	inv := investments.Service{Pool: s.Pool}
	var fx *decimal.Decimal
	fxLooked := false
	missing := func(sym string) {
		if !slices.Contains(out.Missing, sym) {
			out.Missing = append(out.Missing, sym)
		}
	}
	for i := range lines {
		l := &lines[i]
		if l.Type == string(accounts.TypeBrokerage) {
			b, err := inv.Basket(ctx, tx, l.AccountID, asOf)
			if err != nil {
				return out, nil, err
			}
			l.Amount = b.TotalValue
			for _, h := range b.Holdings {
				l.AsOfDate = max(l.AsOfDate, h.PriceDate)
			}
			l.AsOfDate = max(l.AsOfDate, b.CashDate)
			for _, sym := range b.MissingPrices {
				missing(sym)
			}
			if b.TotalValue == nil {
				broken[l.AccountID] = true
			}
		}
		if l.Amount == nil {
			continue
		}
		if l.Currency != "USD" {
			v := *l.Amount
			l.AmountTWD = &v
			continue
		}
		if !fxLooked {
			fxLooked = true
			q, ok, err := prices.RateAsOf(ctx, tx, usdTWD, asOf)
			if err != nil {
				return out, nil, err
			}
			if ok {
				out.Fx, fx = &q, &q.Value
			}
		}
		if fx == nil {
			missing(usdTWD)
			broken[l.AccountID] = true
			continue
		}
		v := l.Amount.Mul(*fx)
		l.AmountTWD = &v
	}

	for _, l := range lines {
		liability := accounts.Type(l.Type).IsLiability()
		if liability {
			out.Liabilities = append(out.Liabilities, l)
		} else {
			out.Assets = append(out.Assets, l)
		}
		if l.AmountTWD == nil {
			continue
		}
		if liability {
			out.TotalLiabilities = out.TotalLiabilities.Add(*l.AmountTWD)
		} else {
			out.TotalAssets = out.TotalAssets.Add(*l.AmountTWD)
		}
	}
	out.NetWorth = out.TotalAssets.Sub(out.TotalLiabilities)
	out.Incomplete = len(broken) > 0
	slices.Sort(out.Missing)

	err = tx.QueryRow(ctx, `
SELECT
  (SELECT count(*) FROM finance.balance_snapshots bs JOIN core.events e ON e.id = bs.event_id
   WHERE bs.voided_at IS NULL AND e.status = 'draft' AND e.occurred_on <= $1::date)
+ (SELECT count(*) FROM finance.investment_trades t JOIN core.events e ON e.id = t.event_id
   WHERE t.voided_at IS NULL AND e.status = 'draft' AND e.occurred_on <= $1::date)`, asOf).Scan(&out.Excluded.DraftCount)
	return out, broken, err
}
