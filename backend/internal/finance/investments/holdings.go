package investments

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/finance/prices"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// HoldingItem 是單一帳戶中單一標的的持股明細；金額以標的幣別計。
// 缺價格時 Price、MarketValue、Unrealized、ReturnRate 為 nil；股數 <= 0 時 AvgCost、Unrealized、ReturnRate 為 nil。
type HoldingItem struct {
	AccountID    uuid.UUID        `json:"account_id"`
	AccountName  string           `json:"account_name"`
	InstrumentID uuid.UUID        `json:"instrument_id"`
	Symbol       string           `json:"symbol"`
	Name         string           `json:"name"`
	Market       string           `json:"market"`
	Currency     string           `json:"currency"`
	Quantity     decimal.Decimal  `json:"quantity"`
	AvgCost      *decimal.Decimal `json:"avg_cost"`
	Cost         decimal.Decimal  `json:"cost"`
	Price        *decimal.Decimal `json:"price"`
	PriceDate    string           `json:"price_date"`
	PriceSource  string           `json:"price_source"`
	MarketValue  *decimal.Decimal `json:"market_value"`
	Unrealized   *decimal.Decimal `json:"unrealized"`
	ReturnRate   *decimal.Decimal `json:"return_rate"`
}

// HoldingsResult 是持股明細回應。
type HoldingsResult struct {
	AsOf  string        `json:"as_of"`
	Items []HoldingItem `json:"items"`
}

// Holdings 以平均成本法計算 asOf（含）以前已入帳交易的持股明細，依帳戶類型與自訂順序、代號排序；
// 股數為 0 的持股不列出。買進成本含手續費與交易稅；賣出按比例沖銷成本；股數歸零時成本歸零。
func (s *Service) Holdings(ctx context.Context, uid uuid.UUID, asOf string) (HoldingsResult, error) {
	return s.holdings(ctx, uid, asOf, false)
}

// HoldingsIncludingClosed 同 Holdings，但另列出股數為 0 的已出清持股（股數與成本為 0，無價格資料）。
func (s *Service) HoldingsIncludingClosed(ctx context.Context, uid uuid.UUID, asOf string) (HoldingsResult, error) {
	return s.holdings(ctx, uid, asOf, true)
}

func (s *Service) holdings(ctx context.Context, uid uuid.UUID, asOf string, includeClosed bool) (HoldingsResult, error) {
	out := HoldingsResult{AsOf: asOf, Items: []HoldingItem{}}
	if _, err := time.Parse(dateLayout, asOf); err != nil {
		return out, apperr.Invalid("as_of", "截止日期格式必須是 YYYY-MM-DD")
	}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		items, err := holdingsTx(ctx, tx, asOf, includeClosed, nil)
		if err == nil {
			out.Items = items
		}
		return err
	})
	return out, err
}

// holdingsTx 在呼叫端的 RLS 交易內計算持股明細，規則同 Holdings；accountIDs 非 nil 時只計算這些帳戶（避免替不需要的帳戶查價）。
func holdingsTx(ctx context.Context, tx pgx.Tx, asOf string, includeClosed bool, accountIDs []uuid.UUID) ([]HoldingItem, error) {
	out := []HoldingItem{}
	rows, err := tx.Query(ctx, `
SELECT t.account_id, a.name, i.id, i.symbol, i.name, i.market, i.currency, t.quantity, t.price, t.fee, t.tax
FROM finance.posted_investment_trades t
JOIN finance.accounts a ON a.id = t.account_id
JOIN finance.instruments i ON i.id = t.instrument_id
WHERE t.occurred_on <= $1 AND ($2::uuid[] IS NULL OR t.account_id = ANY($2))
ORDER BY `+accounts.OrderSQL("a")+`, i.symbol, i.market, i.id, t.occurred_on, t.confirmed_at, t.position, t.created_at`, asOf, accountIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []*HoldingItem
	var cur *HoldingItem
	for rows.Next() {
		var accID, instID uuid.UUID
		var accName, symbol, name, market, currency string
		var qty, price, fee, tax decimal.Decimal
		if err := rows.Scan(&accID, &accName, &instID, &symbol, &name, &market, &currency, &qty, &price, &fee, &tax); err != nil {
			return nil, err
		}
		if cur == nil || cur.AccountID != accID || cur.InstrumentID != instID {
			cur = &HoldingItem{AccountID: accID, AccountName: accName, InstrumentID: instID, Symbol: symbol,
				Name: name, Market: market, Currency: currency}
			items = append(items, cur)
		}
		if qty.IsPositive() {
			cur.Cost = cur.Cost.Add(qty.Mul(price)).Add(fee).Add(tax)
		} else if cur.Quantity.IsPositive() {
			// 賣出超過持有股數時，最多沖銷全部成本。
			sold := decimal.Min(qty.Abs(), cur.Quantity)
			cur.Cost = cur.Cost.Sub(cur.Cost.Mul(sold).DivRound(cur.Quantity, 10))
		} else {
			cur.Cost = decimal.Zero
		}
		cur.Quantity = cur.Quantity.Add(qty)
		if cur.Quantity.IsZero() {
			cur.Cost = decimal.Zero
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for _, h := range items {
		if h.Quantity.IsZero() {
			if includeClosed {
				out = append(out, *h)
			}
			continue
		}
		h.Cost = h.Cost.Round(4)
		if h.Quantity.IsPositive() {
			avg := h.Cost.DivRound(h.Quantity, 6)
			h.AvgCost = &avg
		}
		q, ok, err := prices.PriceAsOf(ctx, tx, h.Market, h.Symbol, asOf)
		if err != nil {
			return nil, err
		}
		if ok {
			mv := h.Quantity.Mul(q.Value)
			h.Price, h.PriceDate, h.PriceSource, h.MarketValue = &q.Value, q.Date, q.Source, &mv
			if h.Quantity.IsPositive() {
				un := mv.Sub(h.Cost)
				h.Unrealized = &un
				if h.Cost.IsPositive() {
					h.ReturnRate = round4(ratio(un, h.Cost))
				}
			}
		}
		out = append(out, *h)
	}
	return out, nil
}

// TradeItem 是單筆已入帳交易；Amount = 股數×價格＋手續費＋交易稅（賣出為負股數，故可能為負）。
type TradeItem struct {
	TradeID     uuid.UUID       `json:"trade_id"`
	EventID     uuid.UUID       `json:"event_id"`
	Date        string          `json:"date"`
	AccountName string          `json:"account_name"`
	Quantity    decimal.Decimal `json:"quantity"`
	Price       decimal.Decimal `json:"price"`
	Fee         decimal.Decimal `json:"fee"`
	Tax         decimal.Decimal `json:"tax"`
	Amount      decimal.Decimal `json:"amount"`
	Note        string          `json:"note"`
}

// Trades 列出某標的所有已入帳交易，日期由新到舊。
func (s *Service) Trades(ctx context.Context, uid, instrumentID uuid.UUID) ([]TradeItem, error) {
	items := []TradeItem{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
SELECT t.id, t.event_id, t.occurred_on, a.name, t.quantity, t.price, t.fee, t.tax, t.note
FROM finance.posted_investment_trades t
JOIN finance.accounts a ON a.id = t.account_id
WHERE t.instrument_id = $1
ORDER BY t.occurred_on DESC, t.confirmed_at DESC, t.position DESC, t.created_at DESC`, instrumentID)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (TradeItem, error) {
			var t TradeItem
			var on time.Time
			err := r.Scan(&t.TradeID, &t.EventID, &on, &t.AccountName, &t.Quantity, &t.Price, &t.Fee, &t.Tax, &t.Note)
			t.Date = on.Format(dateLayout)
			t.Amount = t.Quantity.Mul(t.Price).Add(t.Fee).Add(t.Tax)
			return t, err
		})
		return err
	})
	return items, err
}
