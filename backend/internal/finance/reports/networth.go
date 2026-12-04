package reports

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/market"
	"keel/internal/platform/apperr"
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

func validDate(field, v string) (time.Time, error) {
	d, err := time.Parse(dateLayout, v)
	if err != nil {
		return d, apperr.Invalid(field, "日期格式必須是 YYYY-MM-DD")
	}
	return d, nil
}
