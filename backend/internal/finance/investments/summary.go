package investments

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/finance/prices"
	"keel/internal/market"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// Summary 是投資總覽：所有有交易或轉移的啟用中證券帳戶籃子，加上台幣合計與股債比。
type Summary struct {
	AsOf    string   `json:"as_of"`
	Baskets []Basket `json:"baskets"`
	// TotalValueTWD 在任何籃子缺價格或缺匯率時為 nil。
	TotalValueTWD *decimal.Decimal `json:"total_value_twd"`
	// Fx 為 as_of 當天或之前最近的 USD/TWD 匯率；只在有美元籃子且查得到匯率時提供。
	Fx *market.Quote `json:"fx"`
	// EquityRatio、BondRatio 依有價格的持股市值（換算台幣）計算，不含現金；
	// 有美元持股但缺匯率、或持股總市值為 0 時為 nil。
	EquityRatio   *decimal.Decimal `json:"equity_ratio"`
	BondRatio     *decimal.Decimal `json:"bond_ratio"`
	Incomplete    bool             `json:"incomplete"`
	MissingPrices []string         `json:"missing_prices"`
	MissingFx     bool             `json:"missing_fx"`
	Excluded      struct {
		DraftCount int `json:"draft_count"` // as_of 以前、草稿中的投資交易筆數
	} `json:"excluded"`
}

const usdTWD = "USDTWD"

// Summary 計算 asOf（YYYY-MM-DD）當天的投資總覽；籃子依帳戶類型與自訂順序排序。
func (s *Service) Summary(ctx context.Context, uid uuid.UUID, asOf string) (Summary, error) {
	out := Summary{AsOf: asOf, Baskets: []Basket{}, MissingPrices: []string{}}
	if _, err := time.Parse(dateLayout, asOf); err != nil {
		return out, apperr.Invalid("as_of", "截止日期格式必須是 YYYY-MM-DD")
	}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return s.summaryTx(ctx, tx, asOf, &out)
	})
	return out, err
}

// summaryTx 在呼叫端的 RLS 交易內把投資總覽填入 out。
func (s *Service) summaryTx(ctx context.Context, tx pgx.Tx, asOf string, out *Summary) error {
	rows, err := tx.Query(ctx, `
SELECT a.id FROM finance.accounts a
WHERE a.type = 'brokerage' AND a.status = 'active'
  AND (EXISTS (SELECT 1 FROM finance.posted_investment_trades t WHERE t.account_id = a.id AND t.occurred_on <= $1)
    OR EXISTS (SELECT 1 FROM finance.posted_transfers x
               WHERE (x.from_account_id = a.id OR x.to_account_id = a.id) AND x.occurred_on <= $1))
ORDER BY `+accounts.OrderSQL("a"), asOf)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, id := range ids {
		b, err := s.Basket(ctx, tx, id, asOf)
		if err != nil {
			return err
		}
		out.Baskets = append(out.Baskets, b)
	}

	var fx *decimal.Decimal
	if slices.ContainsFunc(out.Baskets, func(b Basket) bool { return b.Currency == "USD" }) {
		q, ok, err := prices.RateAsOf(ctx, tx, usdTWD, asOf)
		if err != nil {
			return err
		}
		if ok {
			out.Fx, fx = &q, &q.Value
		} else {
			out.MissingFx = true
		}
	}
	aggregate(out, fx)

	return tx.QueryRow(ctx, `
SELECT count(*) FROM finance.investment_trades t JOIN core.events e ON e.id = t.event_id
WHERE t.voided_at IS NULL AND e.status = 'draft' AND e.occurred_on <= $1`, asOf).Scan(&out.Excluded.DraftCount)
}

// aggregate 以匯率 fx（USD 籃子才需要；nil 表示缺匯率）計算台幣合計與股債比，並彙整缺漏。
func aggregate(out *Summary, fx *decimal.Decimal) {
	toTWD := func(cur string, v decimal.Decimal) (decimal.Decimal, bool) {
		if cur != "USD" {
			return v, true
		}
		if fx == nil {
			return decimal.Zero, false
		}
		return v.Mul(*fx), true
	}

	total, totalOK := decimal.Zero, true
	equity, bond, ratioOK := decimal.Zero, decimal.Zero, true
	for _, b := range out.Baskets {
		for _, sym := range b.MissingPrices {
			if !slices.Contains(out.MissingPrices, sym) {
				out.MissingPrices = append(out.MissingPrices, sym)
			}
		}
		if b.TotalValue == nil {
			totalOK = false
		} else if v, ok := toTWD(b.Currency, *b.TotalValue); ok {
			total = total.Add(v)
		} else {
			totalOK = false
		}
		for _, h := range b.Holdings {
			if h.MarketValue == nil {
				continue
			}
			v, ok := toTWD(b.Currency, *h.MarketValue)
			if !ok {
				ratioOK = false
				continue
			}
			if h.AssetClass == "bond" {
				bond = bond.Add(v)
			} else {
				equity = equity.Add(v)
			}
		}
	}
	slices.Sort(out.MissingPrices)
	out.Incomplete = len(out.MissingPrices) > 0 || out.MissingFx
	if totalOK {
		out.TotalValueTWD = &total
	}
	if sum := equity.Add(bond); ratioOK && sum.IsPositive() {
		out.EquityRatio = round4(ratio(equity, sum))
		out.BondRatio = round4(ratio(bond, sum))
	}
}
