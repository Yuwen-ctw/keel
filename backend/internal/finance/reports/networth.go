package reports

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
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
