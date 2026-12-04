package reports

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/finance/investments"
	"keel/internal/finance/prices"
	"keel/internal/market"
)

// SourceLive 標示即時計算的淨值。
const SourceLive = "live"

// ComputeNetWorth 在呼叫端的 RLS 交易內即時計算 asOf 當天的資產負債；asOf 需已驗證。
// 這是財務模組公開給分析層的估值介面。
func (s *Service) ComputeNetWorth(ctx context.Context, tx pgx.Tx, asOf string) (NetWorth, error) {
	nw, _, err := s.netWorth(ctx, tx, asOf)
	nw.Source = SourceLive
	return nw, err
}

// ValuationStart 回傳最早一筆已入帳餘額快照的日期；沒有時為空字串。
func (s *Service) ValuationStart(ctx context.Context, tx pgx.Tx) (string, error) {
	var d string
	err := tx.QueryRow(ctx, `SELECT coalesce(to_char(min(occurred_on), 'YYYY-MM-DD'), '') FROM finance.posted_balance_snapshots`).Scan(&d)
	return d, err
}

// InvestmentChange 回傳 from～to 各籃子的投資市值變動合計（台幣）：
// Σ 籃子（期末總值 × endFx − 期初總值 × startFx − 期間淨流入 × endFx）；台幣籃子匯率為 1。
// 籃子缺價格、美元籃子缺 endFx，或期初總值不為 0 而缺 startFx 時，該籃子不計入並回傳 incomplete。
func (s *Service) InvestmentChange(ctx context.Context, tx pgx.Tx, from, to string, startFx, endFx *market.Quote) (decimal.Decimal, bool, error) {
	var total decimal.Decimal
	incomplete := false
	rows, err := tx.Query(ctx, `SELECT id FROM finance.accounts WHERE type = $1 ORDER BY id`, string(accounts.TypeBrokerage))
	if err != nil {
		return total, false, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return total, false, err
	}
	inv := investments.Service{Pool: s.Pool}
	for _, id := range ids {
		b0, err := inv.BasketValue(ctx, tx, id, from)
		if err != nil {
			return total, false, err
		}
		b1, err := inv.BasketValue(ctx, tx, id, to)
		if err != nil {
			return total, false, err
		}
		if b0.TotalValue == nil || b1.TotalValue == nil {
			incomplete = true
			continue
		}
		net, err := inv.NetInflow(ctx, tx, id, from, to)
		if err != nil {
			return total, false, err
		}
		d := b1.TotalValue.Sub(*b0.TotalValue).Sub(net)
		if b1.Currency == "USD" {
			// 期初總值以 from 的匯率、期末總值與期間流量以 to 的匯率換算，與期初、期末淨值一致。
			if endFx == nil || (!b0.TotalValue.IsZero() && startFx == nil) {
				incomplete = true
				continue
			}
			d = b1.TotalValue.Sub(net).Mul(endFx.Value)
			if !b0.TotalValue.IsZero() {
				d = d.Sub(b0.TotalValue.Mul(startFx.Value))
			}
		}
		total = total.Add(d)
	}
	return total, incomplete, nil
}

// netWorth 在呼叫端的 RLS 交易內計算淨值；另回傳因缺價格或缺匯率而無法計算的帳戶。
// 所有帳戶（含已關閉）都計入；asOf 需已驗證。證券帳戶只算市值（BasketValue），
// 不讀取現金流、不計算 XIRR，淨值趨勢逐點呼叫時成本只與持股數有關。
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
ORDER BY `+accounts.OrderSQL("a"), asOf)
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
			b, err := inv.BasketValue(ctx, tx, l.AccountID, asOf)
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
