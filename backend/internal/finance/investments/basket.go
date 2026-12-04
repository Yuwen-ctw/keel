package investments

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/finance/prices"
	"keel/internal/platform/apperr"
)

// Holding 是籃子內的一檔持股；從未有價格時 Price、MarketValue 為 nil、PriceDate 與 PriceSource 為空字串。
type Holding struct {
	InstrumentID uuid.UUID        `json:"instrument_id"`
	Symbol       string           `json:"symbol"`
	Market       string           `json:"market"`
	AssetClass   string           `json:"asset_class"`
	Quantity     decimal.Decimal  `json:"quantity"`
	Price        *decimal.Decimal `json:"price"`
	PriceDate    string           `json:"price_date"`   // 實際價格日期，可能早於 as_of
	PriceSource  string           `json:"price_source"` // manual 或自動來源
	MarketValue  *decimal.Decimal `json:"market_value"`
}

// Basket 是一個證券帳戶（籃子）在 as_of 當天的總值與報酬；金額以帳戶幣別計。
// 只有跨過籃子邊界的錢算流量：holdings 模式為買進扣款／賣出款項與配息，account 模式為轉入／轉出帳戶。
type Basket struct {
	AccountID uuid.UUID `json:"account_id"`
	Name      string    `json:"name"`
	Currency  string    `json:"currency"`
	Mode      string    `json:"mode"` // holdings|account
	Holdings  []Holding `json:"holdings"`
	// Cash 只用於 account 模式：as_of 當天或之前最新的已入帳餘額快照；沒有快照時為 nil（總值以 0 計）。
	Cash     *decimal.Decimal `json:"cash"`
	CashDate string           `json:"cash_date"`
	// TotalValue 在任何持股缺價格時為 nil，報酬相關欄位也一併為 nil。
	TotalValue *decimal.Decimal `json:"total_value"`
	Inflow     decimal.Decimal  `json:"inflow"`
	Outflow    decimal.Decimal  `json:"outflow"`
	ReturnRate *decimal.Decimal `json:"return_rate"`
	XIRR       *decimal.Decimal `json:"xirr"`
	// DividendReturn、PriceReturn 只用於 holdings 模式。
	DividendReturn *decimal.Decimal `json:"dividend_return"`
	PriceReturn    *decimal.Decimal `json:"price_return"`
	MissingPrices  []string         `json:"missing_prices"`
	// flows 為籃子的現金流（流入記負、流出記正，不含期末總值），供市場層級合併計算報酬與 XIRR；不序列化。
	flows []CashFlow
}

const (
	dateLayout  = "2006-01-02"
	divPlaces   = 10
	ratioPlaces = 4
)

func ratio(num, den decimal.Decimal) decimal.Decimal { return num.DivRound(den, divPlaces) }

func round4(d decimal.Decimal) *decimal.Decimal {
	r := d.Round(ratioPlaces)
	return &r
}

// Basket 在呼叫端的 RLS 交易內計算單一證券帳戶的籃子；只計入 occurred_on <= asOf 的已入帳資料。
// 帳戶不存在、看不到或不是證券帳戶時回 not_found。
func (s *Service) Basket(ctx context.Context, tx pgx.Tx, accountID uuid.UUID, asOf string) (Basket, error) {
	b, err := s.BasketValue(ctx, tx, accountID, asOf)
	if err != nil {
		return b, err
	}

	var flows []CashFlow
	dividends := decimal.Zero
	if b.Mode == accounts.BasketHoldings {
		flows, dividends, err = holdingsFlows(ctx, tx, accountID, asOf)
	} else {
		flows, err = accountFlows(ctx, tx, accountID, asOf)
	}
	if err != nil {
		return b, err
	}
	b.flows = flows
	for _, f := range flows {
		if f.Amount.IsNegative() {
			b.Inflow = b.Inflow.Sub(f.Amount)
		} else {
			b.Outflow = b.Outflow.Add(f.Amount)
		}
	}
	if b.TotalValue == nil {
		return b, nil
	}
	total := *b.TotalValue

	if b.Inflow.IsPositive() {
		rr := ratio(total.Add(b.Outflow).Sub(b.Inflow), b.Inflow)
		b.ReturnRate = round4(rr)
		if b.Mode == accounts.BasketHoldings {
			dr := ratio(dividends, b.Inflow)
			b.DividendReturn = round4(dr)
			b.PriceReturn = round4(rr.Sub(dr))
		}
	}
	b.XIRR = XIRR(append(flows, CashFlow{Date: asOf, Amount: total}))
	return b, nil
}

// BasketValue 只計算籃子在 asOf 的市值：持股、account 模式的現金與總值（缺價格時 TotalValue 為 nil）。
// 不讀取現金流、不計算報酬與 XIRR（Inflow、Outflow 為 0，報酬欄位為 nil），
// 供淨值等只需要市值、而且可能逐日重算的呼叫端使用。帳戶不存在、看不到或不是證券帳戶時回 not_found。
func (s *Service) BasketValue(ctx context.Context, tx pgx.Tx, accountID uuid.UUID, asOf string) (Basket, error) {
	b := Basket{AccountID: accountID, Holdings: []Holding{}, MissingPrices: []string{}}
	var mode *string
	err := tx.QueryRow(ctx, `SELECT name, currency, basket_mode FROM finance.accounts WHERE id = $1 AND type = $2`,
		accountID, string(accounts.TypeBrokerage)).Scan(&b.Name, &b.Currency, &mode)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && mode == nil) {
		return b, apperr.NotFound("找不到此證券帳戶")
	}
	if err != nil {
		return b, err
	}
	b.Mode = *mode

	if err := s.loadHoldings(ctx, tx, &b, asOf); err != nil {
		return b, err
	}
	total := decimal.Zero
	for _, h := range b.Holdings {
		if h.MarketValue != nil {
			total = total.Add(*h.MarketValue)
		}
	}
	if b.Mode == accounts.BasketAccount {
		var amt decimal.Decimal
		var on time.Time
		err := tx.QueryRow(ctx, `
SELECT amount, occurred_on FROM finance.posted_balance_snapshots
WHERE account_id = $1 AND occurred_on <= $2
ORDER BY occurred_on DESC, confirmed_at DESC, created_at DESC
LIMIT 1`, accountID, asOf).Scan(&amt, &on)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return b, err
		}
		if err == nil {
			b.Cash, b.CashDate = &amt, on.Format(dateLayout)
			total = total.Add(amt)
		}
	}
	if len(b.MissingPrices) > 0 {
		return b, nil
	}
	b.TotalValue = &total
	return b, nil
}

// loadHoldings 依已入帳交易加總持股數（為 0 者略過，依代號排序），並以 as_of 當天或之前最近的收盤價計價。
func (s *Service) loadHoldings(ctx context.Context, tx pgx.Tx, b *Basket, asOf string) error {
	rows, err := tx.Query(ctx, `
SELECT i.id, i.symbol, i.market, i.asset_class, sum(t.quantity)
FROM finance.posted_investment_trades t
JOIN finance.instruments i ON i.id = t.instrument_id
WHERE t.account_id = $1 AND t.occurred_on <= $2
GROUP BY i.id, i.symbol, i.market, i.asset_class
HAVING sum(t.quantity) <> 0
ORDER BY i.symbol, i.market`, b.AccountID, asOf)
	if err != nil {
		return err
	}
	hs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Holding, error) {
		var h Holding
		err := r.Scan(&h.InstrumentID, &h.Symbol, &h.Market, &h.AssetClass, &h.Quantity)
		return h, err
	})
	if err != nil {
		return err
	}
	for i := range hs {
		h := &hs[i]
		q, ok, err := prices.PriceAsOf(ctx, tx, h.Market, h.Symbol, asOf)
		if err != nil {
			return err
		}
		if !ok {
			b.MissingPrices = append(b.MissingPrices, h.Symbol)
			continue
		}
		mv := h.Quantity.Mul(q.Value)
		h.Price, h.PriceDate, h.PriceSource, h.MarketValue = &q.Value, q.Date, q.Source, &mv
	}
	b.Holdings = hs
	return nil
}

// holdingsFlows：買進扣款（數量×價格＋手續費＋交易稅）為流入、賣出款項（數量×價格−手續費−交易稅）
// 與標記此籃子的配息為流出。流入記負、流出記正。另回傳配息合計。
func holdingsFlows(ctx context.Context, tx pgx.Tx, accountID uuid.UUID, asOf string) ([]CashFlow, decimal.Decimal, error) {
	var flows []CashFlow
	dividends := decimal.Zero
	rows, err := tx.Query(ctx, `
SELECT occurred_on, quantity, price, fee, tax FROM finance.posted_investment_trades
WHERE account_id = $1 AND occurred_on <= $2
ORDER BY occurred_on`, accountID, asOf)
	if err != nil {
		return nil, dividends, err
	}
	for rows.Next() {
		var on time.Time
		var qty, price, fee, tax decimal.Decimal
		if err := rows.Scan(&on, &qty, &price, &fee, &tax); err != nil {
			rows.Close()
			return nil, dividends, err
		}
		gross := qty.Abs().Mul(price)
		amt := gross.Add(fee).Add(tax).Neg() // 買進：流入
		if qty.IsNegative() {
			amt = gross.Sub(fee).Sub(tax) // 賣出：流出
		}
		flows = append(flows, CashFlow{Date: on.Format(dateLayout), Amount: amt})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, dividends, err
	}

	rows, err = tx.Query(ctx, `
SELECT occurred_on, amount FROM finance.posted_income_lines
WHERE basket_account_id = $1 AND occurred_on <= $2
ORDER BY occurred_on`, accountID, asOf)
	if err != nil {
		return nil, dividends, err
	}
	defer rows.Close()
	for rows.Next() {
		var on time.Time
		var amt decimal.Decimal
		if err := rows.Scan(&on, &amt); err != nil {
			return nil, dividends, err
		}
		dividends = dividends.Add(amt)
		flows = append(flows, CashFlow{Date: on.Format(dateLayout), Amount: amt})
	}
	return flows, dividends, rows.Err()
}

// accountFlows：轉入此帳戶的 amount_to 為流入（記負）、自此帳戶轉出的 amount_from 為流出（記正）。
func accountFlows(ctx context.Context, tx pgx.Tx, accountID uuid.UUID, asOf string) ([]CashFlow, error) {
	rows, err := tx.Query(ctx, `
SELECT occurred_on, CASE WHEN to_account_id = $1 THEN -amount_to ELSE amount_from END
FROM finance.posted_transfers
WHERE (to_account_id = $1 OR from_account_id = $1) AND to_account_id <> from_account_id AND occurred_on <= $2
ORDER BY occurred_on`, accountID, asOf)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (CashFlow, error) {
		var on time.Time
		var f CashFlow
		err := r.Scan(&on, &f.Amount)
		f.Date = on.Format(dateLayout)
		return f, err
	})
}

// NetInflow 在呼叫端的 RLS 交易內計算證券帳戶在 from < occurred_on <= to 期間的淨流入（流入 − 流出），
// 以帳戶幣別計；流量分類與 Basket 相同。帳戶不存在、看不到或不是證券帳戶時回 not_found。
func (s *Service) NetInflow(ctx context.Context, tx pgx.Tx, accountID uuid.UUID, from, to string) (decimal.Decimal, error) {
	var mode *string
	err := tx.QueryRow(ctx, `SELECT basket_mode FROM finance.accounts WHERE id = $1 AND type = $2`,
		accountID, string(accounts.TypeBrokerage)).Scan(&mode)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && mode == nil) {
		return decimal.Zero, apperr.NotFound("找不到此證券帳戶")
	}
	if err != nil {
		return decimal.Zero, err
	}
	var flows []CashFlow
	if *mode == accounts.BasketHoldings {
		flows, _, err = holdingsFlows(ctx, tx, accountID, to)
	} else {
		flows, err = accountFlows(ctx, tx, accountID, to)
	}
	if err != nil {
		return decimal.Zero, err
	}
	net := decimal.Zero
	for _, f := range flows {
		if f.Date > from { // 皆為 YYYY-MM-DD，字串比較即日期比較
			net = net.Sub(f.Amount) // 流入記負、流出記正
		}
	}
	return net, nil
}
