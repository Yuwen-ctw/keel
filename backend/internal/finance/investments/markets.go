package investments

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// MarketItem 是市場內的一列：holding 為跨籃子依標的合併的持股，cash 為帳戶模式籃子的現金餘額。
// cash 列只有 AccountID、Name、MarketValue；Unrealized、ReturnRate 為 nil。
type MarketItem struct {
	Kind         string           `json:"kind"` // holding|cash
	InstrumentID *uuid.UUID       `json:"instrument_id,omitempty"`
	AccountID    *uuid.UUID       `json:"account_id,omitempty"`
	Symbol       string           `json:"symbol,omitempty"`
	Name         string           `json:"name"`
	Quantity     *decimal.Decimal `json:"quantity,omitempty"`
	AvgCost      *decimal.Decimal `json:"avg_cost,omitempty"`
	MarketValue  *decimal.Decimal `json:"market_value"`
	Unrealized   *decimal.Decimal `json:"unrealized"`
	ReturnRate   *decimal.Decimal `json:"return_rate"`
}

// ClosedItem 是市場內已出清（曾持有、目前合計股數為 0）的標的。
type ClosedItem struct {
	InstrumentID uuid.UUID `json:"instrument_id"`
	Symbol       string    `json:"symbol"`
}

// Market 是同一市場（TW 台幣、US 美元）所有籃子的合併；金額以市場幣別計。
// 任何籃子缺價格時 TotalValue、ReturnRate、XIRR 為 nil；US 缺匯率時 TotalValueTWD 為 nil。
type Market struct {
	Market        string           `json:"market"`   // TW|US
	Currency      string           `json:"currency"` // TWD|USD
	TotalValue    *decimal.Decimal `json:"total_value"`
	TotalValueTWD *decimal.Decimal `json:"total_value_twd"`
	ReturnRate    *decimal.Decimal `json:"return_rate"`
	XIRR          *decimal.Decimal `json:"xirr"`
	Items         []MarketItem     `json:"items"`
	Closed        []ClosedItem     `json:"closed"`
}

// SummaryWithMarkets 是 Summary 加上依市場分組的 markets，供投資頁使用；AI 工具仍用不含 markets 的 Summary。
type SummaryWithMarkets struct {
	Summary
	Markets []Market `json:"markets"`
}

// marketOfCurrency 依籃子幣別決定市場（標的的市場與幣別在資料庫為一對一）。
var marketOfCurrency = []struct{ market, currency string }{{"TW", "TWD"}, {"US", "USD"}}

// SummaryWithMarkets 在同一個 RLS 交易內計算 Summary 與各市場的合併結果；市場依序為 TW、US，只列有籃子的市場。
func (s *Service) SummaryWithMarkets(ctx context.Context, uid uuid.UUID, asOf string) (SummaryWithMarkets, error) {
	out := SummaryWithMarkets{
		Summary: Summary{AsOf: asOf, Baskets: []Basket{}, MissingPrices: []string{}},
		Markets: []Market{},
	}
	if _, err := time.Parse(dateLayout, asOf); err != nil {
		return out, apperr.Invalid("as_of", "截止日期格式必須是 YYYY-MM-DD")
	}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if err := s.summaryTx(ctx, tx, asOf, &out.Summary); err != nil {
			return err
		}
		// 持股模式與帳戶模式的籃子都要逐檔列出持股；含已出清的，供合併後判斷是否整體出清。
		ids := []uuid.UUID{}
		for _, b := range out.Baskets {
			ids = append(ids, b.AccountID)
		}
		items, err := holdingsTx(ctx, tx, asOf, true, ids)
		if err != nil {
			return err
		}
		out.Markets = buildMarkets(out.Summary, items)
		return nil
	})
	return out, err
}

func buildMarkets(sum Summary, held []HoldingItem) []Market {
	markets := []Market{}
	for _, mc := range marketOfCurrency {
		m := Market{Market: mc.market, Currency: mc.currency, Items: []MarketItem{}}
		total, totalOK := decimal.Zero, true
		inflow, outflow := decimal.Zero, decimal.Zero
		var flows []CashFlow
		basketIDs := map[uuid.UUID]bool{}
		var cashItems []MarketItem
		n := 0
		for _, b := range sum.Baskets {
			if b.Currency != mc.currency {
				continue
			}
			n++
			if b.TotalValue == nil {
				totalOK = false
			} else {
				total = total.Add(*b.TotalValue)
			}
			inflow, outflow = inflow.Add(b.Inflow), outflow.Add(b.Outflow)
			flows = append(flows, b.flows...)
			basketIDs[b.AccountID] = true
			if b.Mode == accounts.BasketAccount && b.Cash != nil && !b.Cash.IsZero() {
				id, cash := b.AccountID, *b.Cash
				cashItems = append(cashItems, MarketItem{Kind: "cash", AccountID: &id, Name: b.Name, MarketValue: &cash})
			}
		}
		if n == 0 {
			continue
		}
		if totalOK {
			tv := total
			m.TotalValue = &tv
			if mc.currency == "USD" {
				if sum.Fx != nil {
					v := total.Mul(sum.Fx.Value)
					m.TotalValueTWD = &v
				}
			} else {
				v := total
				m.TotalValueTWD = &v
			}
			if inflow.IsPositive() {
				m.ReturnRate = round4(ratio(total.Add(outflow).Sub(inflow), inflow))
			}
			slices.SortStableFunc(flows, func(a, b CashFlow) int { return strings.Compare(a.Date, b.Date) })
			m.XIRR = XIRR(append(flows, CashFlow{Date: sum.AsOf, Amount: total}))
		}
		items, closed := mergeHoldings(held, basketIDs)
		m.Items = append(items, cashItems...)
		m.Closed = closed
		markets = append(markets, m)
	}
	return markets
}

// mergeHoldings 把指定帳戶的持股以 instrument_id 合併後依代號排序。
// 任一帳戶股數 > 0 時只合併股數 > 0 的帳戶（股數、成本、市值），負股數帳戶不計入；
// 全部帳戶都 <= 0 且有負值時合併負股數（不輸出均價，損益與報酬率為 nil）。
// 所有帳戶股數都是 0 的標的回傳為已出清，依代號排序。
// 任一筆缺價格時市值、未實現損益、報酬率為 nil，成本為 0 時報酬率為 nil。
func mergeHoldings(held []HoldingItem, accountIDs map[uuid.UUID]bool) ([]MarketItem, []ClosedItem) {
	byInst := map[uuid.UUID][]HoldingItem{}
	var order []uuid.UUID
	for _, h := range held {
		if !accountIDs[h.AccountID] {
			continue
		}
		if _, seen := byInst[h.InstrumentID]; !seen {
			order = append(order, h.InstrumentID)
			byInst[h.InstrumentID] = nil
		}
		byInst[h.InstrumentID] = append(byInst[h.InstrumentID], h)
	}
	slices.SortStableFunc(order, func(a, b uuid.UUID) int { return strings.Compare(byInst[a][0].Symbol, byInst[b][0].Symbol) })
	items := make([]MarketItem, 0, len(order))
	closed := []ClosedItem{}
	for _, id := range order {
		all := byInst[id]
		var pos, neg []HoldingItem
		for _, h := range all {
			if h.Quantity.IsPositive() {
				pos = append(pos, h)
			} else if h.Quantity.IsNegative() {
				neg = append(neg, h)
			}
		}
		use := pos
		if len(use) == 0 {
			use = neg
		}
		if len(use) == 0 {
			closed = append(closed, ClosedItem{InstrumentID: id, Symbol: all[0].Symbol})
			continue
		}
		var qty, cost, mv decimal.Decimal
		ok := true
		for _, h := range use {
			qty, cost = qty.Add(h.Quantity), cost.Add(h.Cost)
			if h.MarketValue == nil {
				ok = false
			} else {
				mv = mv.Add(*h.MarketValue)
			}
		}
		id := id
		it := MarketItem{Kind: "holding", InstrumentID: &id, Symbol: all[0].Symbol, Name: all[0].Name, Quantity: &qty}
		if qty.IsPositive() {
			avg := cost.DivRound(qty, 6)
			it.AvgCost = &avg
		}
		if ok {
			it.MarketValue = &mv
			if qty.IsPositive() {
				un := mv.Sub(cost)
				it.Unrealized = &un
				if cost.IsPositive() {
					it.ReturnRate = round4(ratio(un, cost))
				}
			}
		}
		items = append(items, it)
	}
	return items, closed
}
