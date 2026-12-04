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

// MarketItem 是市場內的一列：holding 為跨籃子依標的合併的持股，account 為帳戶模式的整個籃子。
type MarketItem struct {
	Kind         string           `json:"kind"` // holding|account
	InstrumentID *uuid.UUID       `json:"instrument_id,omitempty"`
	AccountID    *uuid.UUID       `json:"account_id,omitempty"`
	Symbol       string           `json:"symbol,omitempty"`
	Name         string           `json:"name"`
	MarketValue  *decimal.Decimal `json:"market_value"`
	ReturnRate   *decimal.Decimal `json:"return_rate"`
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
		// 只有持股模式的籃子需要持股列；帳戶模式以籃子總值為一列。
		ids := []uuid.UUID{}
		for _, b := range out.Baskets {
			if b.Mode == accounts.BasketHoldings {
				ids = append(ids, b.AccountID)
			}
		}
		items, err := holdingsTx(ctx, tx, asOf, false, ids)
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
		holdingAccounts := map[uuid.UUID]bool{}
		var accountItems []MarketItem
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
			if b.Mode == accounts.BasketHoldings {
				holdingAccounts[b.AccountID] = true
			} else {
				id := b.AccountID
				accountItems = append(accountItems, MarketItem{Kind: "account", AccountID: &id, Name: b.Name,
					MarketValue: b.TotalValue, ReturnRate: b.ReturnRate})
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
		m.Items = append(mergeHoldings(held, holdingAccounts), accountItems...)
		markets = append(markets, m)
	}
	return markets
}

// mergeHoldings 把指定帳戶的持股以 instrument_id 合併（成本、市值相加）後依代號排序；
// 任一筆缺價格時市值與報酬率為 nil，成本為 0 時報酬率為 nil。
func mergeHoldings(held []HoldingItem, accountIDs map[uuid.UUID]bool) []MarketItem {
	type agg struct {
		h    HoldingItem
		cost decimal.Decimal
		mv   decimal.Decimal
		ok   bool
	}
	byInst := map[uuid.UUID]*agg{}
	var order []*agg
	for _, h := range held {
		if !accountIDs[h.AccountID] {
			continue
		}
		a := byInst[h.InstrumentID]
		if a == nil {
			a = &agg{h: h, ok: true}
			byInst[h.InstrumentID] = a
			order = append(order, a)
		}
		a.cost = a.cost.Add(h.Cost)
		if h.MarketValue == nil {
			a.ok = false
		} else {
			a.mv = a.mv.Add(*h.MarketValue)
		}
	}
	slices.SortStableFunc(order, func(a, b *agg) int { return strings.Compare(a.h.Symbol, b.h.Symbol) })
	items := make([]MarketItem, 0, len(order))
	for _, a := range order {
		id := a.h.InstrumentID
		it := MarketItem{Kind: "holding", InstrumentID: &id, Symbol: a.h.Symbol, Name: a.h.Name}
		if a.ok {
			mv := a.mv
			it.MarketValue = &mv
			if a.cost.IsPositive() {
				it.ReturnRate = round4(ratio(mv.Sub(a.cost), a.cost))
			}
		}
		items = append(items, it)
	}
	return items
}
