package reports

import (
	"context"
	"slices"
	"strings"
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
	// Source 一律為 "live"（即時計算）。
	Source string `json:"source"`
}

// UnallocatedCurrency 是單一幣別的未分配：現金 − 信用卡 − 預算餘額合計，皆為該幣別原幣金額。
type UnallocatedCurrency struct {
	Currency    string          `json:"currency"`
	Cash        decimal.Decimal `json:"cash"`
	CreditCard  decimal.Decimal `json:"credit_card"`
	BudgetTotal decimal.Decimal `json:"budget_total"`
	Amount      decimal.Decimal `json:"amount"`
}

// Unallocated 是未分配的錢，依幣別分列；TotalTWD 為各幣別以 as_of 匯率換算後的台幣合計。
type Unallocated struct {
	AsOf       string                `json:"as_of"`
	ByCurrency []UnallocatedCurrency `json:"by_currency"` // TWD 在前，其餘依代號排序
	TotalTWD   decimal.Decimal       `json:"total_twd"`
	Fx         *market.Quote         `json:"fx"`       // 用於換算的 USDTWD；沒有外幣時為 nil
	Accounts   []AssetLine           `json:"accounts"` // 現金與信用卡帳戶，含最後更新日期
	Incomplete bool                  `json:"incomplete"`
	MissingFx  bool                  `json:"missing_fx"` // 有外幣因缺匯率而沒有換算成台幣
	Excluded   struct {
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

// Unallocated 計算 asOf 當天未分配的錢；外幣缺匯率時該幣別照算，但不計入 TotalTWD 並標記 incomplete。
// 現金或信用卡帳戶沒有餘額時，該幣別仍列出（以有餘額的帳戶計算）並標記 incomplete；已關閉且沒有餘額的帳戶略過。
func (s *Service) Unallocated(ctx context.Context, uid uuid.UUID, asOf string) (Unallocated, error) {
	if _, err := validDate("as_of", asOf); err != nil {
		return Unallocated{}, err
	}
	out := Unallocated{AsOf: asOf, Accounts: []AssetLine{}, ByCurrency: []UnallocatedCurrency{}}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		nw, broken, err := s.netWorth(ctx, tx, asOf)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id FROM finance.accounts WHERE status <> 'active'`)
		if err != nil {
			return err
		}
		closedIDs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		byCur := map[string]*UnallocatedCurrency{}
		get := func(cur string) *UnallocatedCurrency {
			if byCur[cur] == nil {
				byCur[cur] = &UnallocatedCurrency{Currency: cur}
			}
			return byCur[cur]
		}
		for _, l := range slices.Concat(nw.Assets, nw.Liabilities) {
			if l.Type != string(accounts.TypeCash) && l.Type != string(accounts.TypeCreditCard) {
				continue
			}
			if l.Amount == nil && slices.Contains(closedIDs, l.AccountID) {
				continue // 已關閉且沒有餘額的帳戶不會再更新，不影響未分配
			}
			out.Accounts = append(out.Accounts, l)
			if broken[l.AccountID] {
				out.Incomplete = true
			}
			u := get(l.Currency) // 沒有餘額快照的帳戶，幣別照樣列出
			if l.Amount == nil {
				out.Incomplete = true
				continue
			}
			if l.Type == string(accounts.TypeCash) {
				u.Cash = u.Cash.Add(*l.Amount)
			} else {
				u.CreditCard = u.CreditCard.Add(*l.Amount)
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
			u := get(b.Currency)
			u.BudgetTotal = u.BudgetTotal.Add(b.Balance)
		}
		get("TWD") // TWD 一律列出
		for _, u := range byCur {
			u.Amount = u.Cash.Sub(u.CreditCard).Sub(u.BudgetTotal)
			out.ByCurrency = append(out.ByCurrency, *u)
		}
		slices.SortFunc(out.ByCurrency, func(a, b UnallocatedCurrency) int {
			if (a.Currency == "TWD") != (b.Currency == "TWD") {
				if a.Currency == "TWD" {
					return -1
				}
				return 1
			}
			return strings.Compare(a.Currency, b.Currency)
		})
		for _, u := range out.ByCurrency {
			if u.Currency == "TWD" {
				out.TotalTWD = out.TotalTWD.Add(u.Amount)
				continue
			}
			q, ok, err := prices.RateAsOf(ctx, tx, u.Currency+"TWD", asOf)
			if err != nil {
				return err
			}
			if !ok {
				out.Incomplete = true
				out.MissingFx = true
				continue
			}
			if u.Currency == "USD" {
				out.Fx = &q
			}
			out.TotalTWD = out.TotalTWD.Add(u.Amount.Mul(q.Value))
		}
		out.Excluded.DraftCount = nw.Excluded.DraftCount + bb.Excluded.DraftCount
		return nil
	})
	return out, err
}
