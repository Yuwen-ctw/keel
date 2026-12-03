// Package finance 實作財務明細（支出、收入、預算異動、轉移、餘額）與事件模組。
package finance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/finance/accounts"
	"keel/internal/finance/investments"
	"keel/internal/platform/apperr"
)

// Lines 是事件 payload 中 "finance" 的內容。
type Lines struct {
	Expenses      []ExpenseInput     `json:"expenses"`
	Incomes       []IncomeInput      `json:"incomes"`
	BudgetEntries []BudgetEntryInput `json:"budget_entries"`
	Transfers     []TransferInput    `json:"transfers"`
	Balances      []BalanceInput     `json:"balances"`
	Trades        []TradeInput       `json:"trades"`
	Amendments    []AmendmentInput   `json:"amendments"` // 只出現在 kind=amendment 的事件
}

// AmendmentInput 是修改提案中的一項修改：針對一筆已確認入帳的明細，修改白名單內的欄位或作廢。
type AmendmentInput struct {
	Target   string                     `json:"target"` // expense_line|income_line|budget_entry|transfer|balance_snapshot|investment_trade
	TargetID uuid.UUID                  `json:"target_id"`
	Action   string                     `json:"action"`            // update|void
	Set      map[string]json.RawMessage `json:"set"`               // 只用於 update；key 必須在該 Target 的白名單內
	Current  map[string]any             `json:"current,omitempty"` // 唯讀：讀回時為目標目前的白名單欄位值（與修改紀錄的 before 同格式），輸入時忽略
	Before   map[string]any             `json:"before,omitempty"`  // 唯讀：已確認時為修改紀錄中的修改前內容（轉帳另附兩個帳戶），輸入時忽略
}

type ExpenseInput struct {
	ID               *uuid.UUID      `json:"id,omitempty"` // 唯讀：讀回時提供（修改提案的 target_id），輸入時忽略
	Amount           decimal.Decimal `json:"amount"`       // 不得為 0；負數為退款、退貨或理賠
	Currency         string          `json:"currency"`     // TWD|USD，未給為 TWD；有扣款預算時必須與預算同幣別
	Merchant         string          `json:"merchant"`
	Item             string          `json:"item"`
	Note             string          `json:"note"`
	CategoryID       uuid.UUID       `json:"category_id"`
	TagIDs           []uuid.UUID     `json:"tag_ids"`
	BudgetOverrideID *uuid.UUID      `json:"budget_override_id"`
}

type IncomeInput struct {
	ID         *uuid.UUID      `json:"id,omitempty"` // 唯讀：讀回時提供（修改提案的 target_id），輸入時忽略
	Amount     decimal.Decimal `json:"amount"`       // > 0
	Currency   string          `json:"currency"`     // TWD|USD，未給為入帳帳戶的幣別（無帳戶為 TWD）；有帳戶時必須與帳戶同幣別
	CategoryID uuid.UUID       `json:"category_id"`
	AccountID  *uuid.UUID      `json:"account_id"`
	Note       string          `json:"note"`
	// BasketAccountID 標記配息來自哪個證券帳戶（basket_mode=holdings、TWD）：同時是被動收入與該籃子的流出。
	BasketAccountID *uuid.UUID `json:"basket_account_id"`
}

type BudgetEntryInput struct {
	ID       *uuid.UUID      `json:"id,omitempty"` // 唯讀：讀回時提供（修改提案的 target_id），輸入時忽略
	BudgetID uuid.UUID       `json:"budget_id"`
	Amount   decimal.Decimal `json:"amount"`
	Kind     string          `json:"kind"` // allocation|withdrawal|move（auto_deduction 由系統產生）
	Note     string          `json:"note"`
	Currency string          `json:"currency"` // 唯讀：讀回時為所屬預算的幣別，輸入時忽略
}

type TransferInput struct {
	ID            *uuid.UUID       `json:"id,omitempty"` // 唯讀：讀回時提供（修改提案的 target_id），輸入時忽略
	FromAccountID uuid.UUID        `json:"from_account_id"`
	ToAccountID   uuid.UUID        `json:"to_account_id"`
	AmountFrom    decimal.Decimal  `json:"amount_from"`
	AmountTo      decimal.Decimal  `json:"amount_to"`
	FxRate        *decimal.Decimal `json:"fx_rate"` // 兩邊幣別不同時必填
	Note          string           `json:"note"`
}

// BalanceInput 是一筆餘額快照。Delta 有值即為扣款快照（確認時才依當時餘額算出結果）。
type BalanceInput struct {
	ID         *uuid.UUID       `json:"id,omitempty"` // 唯讀：讀回時提供（修改提案的 target_id），輸入時忽略
	AccountID  uuid.UUID        `json:"account_id"`
	Amount     decimal.Decimal  `json:"amount"`                // 一般快照的新餘額（負債帳戶為未繳或剩餘本金，存正數）；扣款快照為預覽或確認後的結果
	Delta      *decimal.Decimal `json:"delta,omitempty"`       // 有值即為扣款快照
	BalanceOn  *string          `json:"balance_on,omitempty"`  // 唯讀：已確認扣款快照的日期
	PrevAmount *decimal.Decimal `json:"prev_amount,omitempty"` // 唯讀：已確認快照確認時的原本餘額
	Before     *decimal.Decimal `json:"before,omitempty"`      // 唯讀：草稿的即時原本餘額
}

// TradeInput 是一筆投資交易；幣別為證券帳戶的幣別（TWD 或 USD）。
// 輸入以 Symbol 指定標的，市場依證券帳戶幣別決定；沒有對應標的時於寫入草稿時自動建立（見 resolveInstruments）。
type TradeInput struct {
	ID            *uuid.UUID      `json:"id,omitempty"` // 唯讀：讀回時提供（修改提案的 target_id），輸入時忽略
	AccountID     uuid.UUID       `json:"account_id"`
	InstrumentID  uuid.UUID       `json:"instrument_id"` // 讀回時一定有值；輸入時忽略，由 Symbol 解析後覆寫
	Symbol        string          `json:"symbol,omitempty"`
	AssetClass    string          `json:"asset_class,omitempty"`    // 只在新建標的時使用
	Name          string          `json:"name,omitempty"`           // 只在新建標的時使用
	NewInstrument bool            `json:"new_instrument,omitempty"` // 唯讀：這個標的還沒有已入帳交易；輸入時忽略
	Quantity      decimal.Decimal `json:"quantity"`                 // 負數為賣出；最多 6 位小數
	Price         decimal.Decimal `json:"price"`                    // > 0；最多 6 位小數
	Fee           decimal.Decimal `json:"fee"`                      // >= 0
	Tax           decimal.Decimal `json:"tax"`                      // >= 0
	Note          string          `json:"note"`
}

const (
	maxShortText = 100
	maxNoteText  = 500
	linePlaces   = 2 // 支出、收入、預算金額（TWD）
	acctPlaces   = 4 // 轉移、餘額、交易手續費與交易稅（欄位精度）
	unitPlaces   = 6 // 股數與成交價（欄位精度）
)

// MaxLinesPerEvent 是單一事件所有明細（含修改項目）的合計上限；每筆明細寫入時各需一次資料庫往返，
// 週期性範本每期也會依同一份明細產生草稿。
const MaxLinesPerEvent = 200

// count 回傳所有陣列的明細合計。
func (l Lines) count() int {
	return len(l.Expenses) + len(l.Incomes) + len(l.BudgetEntries) + len(l.Transfers) +
		len(l.Balances) + len(l.Trades) + len(l.Amendments)
}

// DecodeLines 解碼 payload；nil 或 null 視為沒有明細，未知欄位或明細合計超過上限回 Invalid。
func DecodeLines(payload json.RawMessage) (Lines, error) {
	var l Lines
	if len(bytes.TrimSpace(payload)) == 0 || string(bytes.TrimSpace(payload)) == "null" {
		return l, nil
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil || dec.More() {
		return l, apperr.Invalid("payload.finance", "財務明細格式錯誤")
	}
	if n := l.count(); n > MaxLinesPerEvent {
		return Lines{}, apperr.Invalid("payload.finance", fmt.Sprintf("單一事件的明細最多 %d 筆，目前 %d 筆", MaxLinesPerEvent, n))
	}
	return l, nil
}

func places(d decimal.Decimal, n int32) bool { return d.Equal(d.Round(n)) }

// 金額欄位為 numeric(18,4)、匯率為 numeric(18,8)：整數位分別最多 14、10 位，超過會溢位。
var (
	maxAmount = decimal.New(1, 14)
	maxFxRate = decimal.New(1, 10)
	maxUnits  = decimal.New(1, 12) // 股數與成交價為 numeric(18,6)
)

// inRange 檢查金額絕對值小於上限。
func inRange(d decimal.Decimal) bool { return d.Abs().LessThan(maxAmount) }

const msgTooLarge = "金額超出上限（絕對值須小於 100 兆）"

func textLen(field, v string, max int) error {
	if utf8.RuneCountInString(v) > max {
		return apperr.Invalid(field, fmt.Sprintf("長度不得超過 %d 字", max))
	}
	return nil
}

type catInfo struct{ kind, status string }
type acctInfo struct {
	typ, currency, status string
	basketMode            *string
}

type instInfo struct{ currency string }

func loadCategories(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]catInfo, error) {
	out := map[uuid.UUID]catInfo{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT id, kind, status FROM finance.categories WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var c catInfo
		if err := rows.Scan(&id, &c.kind, &c.status); err != nil {
			return nil, err
		}
		out[id] = c
	}
	return out, rows.Err()
}

func loadAccounts(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]acctInfo, error) {
	out := map[uuid.UUID]acctInfo{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT id, type, currency, status, basket_mode FROM finance.accounts WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var a acctInfo
		if err := rows.Scan(&id, &a.typ, &a.currency, &a.status, &a.basketMode); err != nil {
			return nil, err
		}
		out[id] = a
	}
	return out, rows.Err()
}

func loadInstruments(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]instInfo, error) {
	out := map[uuid.UUID]instInfo{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT id, currency FROM finance.instruments WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var i instInfo
		if err := rows.Scan(&id, &i.currency); err != nil {
			return nil, err
		}
		out[id] = i
	}
	return out, rows.Err()
}

var kindLabel = map[string]string{"expense": "支出", "income": "收入", "budget": "預算", "tag": "標籤"}

func checkCategory(cats map[uuid.UUID]catInfo, field string, id uuid.UUID, kind string, existing refCounts) error {
	c, ok := cats[id]
	if !ok {
		return apperr.Invalid(field, "分類不存在")
	}
	if c.kind != kind {
		return apperr.Invalid(field, "分類類型必須是"+kindLabel[kind])
	}
	if c.status != "active" && !existing.take(id) {
		return apperr.Invalid(field, "分類已封存")
	}
	return nil
}

// validCurrency 回傳幣別是否為支援的幣別。
func validCurrency(c string) bool { return c == "TWD" || c == "USD" }

const msgBadCurrency = "幣別只能是 TWD 或 USD"

// fillCurrencies 補上未指定的幣別：支出為 TWD；收入為入帳帳戶的幣別，
// 沒有帳戶（或帳戶不存在，之後的驗證會擋下）時為 TWD。
func (l *Lines) fillCurrencies(ctx context.Context, tx pgx.Tx) error {
	for i := range l.Expenses {
		if l.Expenses[i].Currency == "" {
			l.Expenses[i].Currency = "TWD"
		}
	}
	var ids []uuid.UUID
	for _, in := range l.Incomes {
		if in.Currency == "" && in.AccountID != nil {
			ids = append(ids, *in.AccountID)
		}
	}
	accts, err := loadAccounts(ctx, tx, ids)
	if err != nil {
		return err
	}
	for i := range l.Incomes {
		in := &l.Incomes[i]
		if in.Currency != "" {
			continue
		}
		in.Currency = "TWD"
		if in.AccountID != nil {
			if a, ok := accts[*in.AccountID]; ok {
				in.Currency = a.currency
			}
		}
	}
	return nil
}

func checkAccount(accts map[uuid.UUID]acctInfo, field string, id uuid.UUID) (acctInfo, error) {
	a, ok := accts[id]
	if !ok {
		return a, apperr.Invalid(field, "帳戶不存在")
	}
	return a, nil
}

// Validate 檢查金額、正負號、精度，以及分類與帳戶（在同一交易中查詢，RLS 限定為目前使用者）；
// 修改項目另檢查目標是否存在、已確認入帳、尚未作廢，以及欄位是否在白名單內且值合法。
// 事件類型與明細種類的搭配（amendment 事件只能有修改項目）由 Module 檢查。
// existing 是原本就引用的分類與帳戶：其中已封存的分類、已關閉的帳戶不擋（只擋新引用）。
func (l Lines) Validate(ctx context.Context, tx pgx.Tx, uid uuid.UUID, existing refCounts) error {
	if err := l.validateLines(ctx, tx, allFields, existing); err != nil {
		return err
	}
	return validateAmendments(ctx, tx, l.Amendments, false)
}

func allFields(string) bool { return true }

// refCounts 是原本就引用的分類與帳戶，以及各自被引用的次數。已封存的分類、已關閉的帳戶
// 最多只能沿用原本的次數：改原有明細不擋，新增一筆或把別筆改成它仍會擋下。
type refCounts map[uuid.UUID]int

// take 用掉一次原本的引用；沒有剩餘次數時回 false。
func (r refCounts) take(id uuid.UUID) bool {
	if r[id] <= 0 {
		return false
	}
	r[id]--
	return true
}

// clone 複製一份，讓每一輪驗證各自計算次數。
func (r refCounts) clone() refCounts {
	out := make(refCounts, len(r))
	for k, v := range r {
		out[k] = v
	}
	return out
}

// refIDs 回傳明細引用的所有分類與帳戶 ID 及次數。
func (l Lines) refIDs() refCounts {
	out := refCounts{}
	add := func(id *uuid.UUID) {
		if id != nil {
			out[*id]++
		}
	}
	for _, e := range l.Expenses {
		add(&e.CategoryID)
		add(e.BudgetOverrideID)
		for _, t := range e.TagIDs {
			out[t]++
		}
	}
	for _, in := range l.Incomes {
		add(&in.CategoryID)
		add(in.AccountID)
		add(in.BasketAccountID)
	}
	for _, b := range l.BudgetEntries {
		add(&b.BudgetID)
	}
	for _, t := range l.Transfers {
		add(&t.FromAccountID)
		add(&t.ToAccountID)
	}
	for _, b := range l.Balances {
		add(&b.AccountID)
	}
	for _, t := range l.Trades {
		add(&t.AccountID)
	}
	return out
}

// validateLines 檢查一般明細；has 回傳 false 的欄位略過不檢查（修改提案只檢查有修改的欄位）。
// 帳戶是否存在一律檢查，因為轉移的匯率規則與餘額的負債規則需要帳戶資料。
func (l Lines) validateLines(ctx context.Context, tx pgx.Tx, has func(string) bool, existing refCounts) error {
	existing = existing.clone()
	var catIDs, acctIDs, instIDs []uuid.UUID
	for _, e := range l.Expenses {
		catIDs = append(catIDs, e.CategoryID)
		catIDs = append(catIDs, e.TagIDs...)
		if e.BudgetOverrideID != nil {
			catIDs = append(catIDs, *e.BudgetOverrideID)
		}
	}
	for _, in := range l.Incomes {
		catIDs = append(catIDs, in.CategoryID)
		if in.AccountID != nil {
			acctIDs = append(acctIDs, *in.AccountID)
		}
		if in.BasketAccountID != nil {
			acctIDs = append(acctIDs, *in.BasketAccountID)
		}
	}
	for _, b := range l.BudgetEntries {
		catIDs = append(catIDs, b.BudgetID)
	}
	for _, t := range l.Transfers {
		acctIDs = append(acctIDs, t.FromAccountID, t.ToAccountID)
	}
	for _, b := range l.Balances {
		acctIDs = append(acctIDs, b.AccountID)
	}
	for _, t := range l.Trades {
		acctIDs = append(acctIDs, t.AccountID)
		instIDs = append(instIDs, t.InstrumentID)
	}
	cats, err := loadCategories(ctx, tx, catIDs)
	if err != nil {
		return err
	}
	accts, err := loadAccounts(ctx, tx, acctIDs)
	if err != nil {
		return err
	}
	insts, err := loadInstruments(ctx, tx, instIDs)
	if err != nil {
		return err
	}

	for i, e := range l.Expenses {
		p := fmt.Sprintf("expenses[%d].", i)
		if has("amount") {
			if e.Amount.IsZero() {
				return apperr.Invalid(p+"amount", "支出金額不得為 0")
			}
			if !inRange(e.Amount) {
				return apperr.Invalid(p+"amount", msgTooLarge)
			}
			if !places(e.Amount, linePlaces) {
				return apperr.Invalid(p+"amount", "金額最多 2 位小數")
			}
		}
		if has("category_id") {
			if err := checkCategory(cats, p+"category_id", e.CategoryID, "expense", existing); err != nil {
				return err
			}
		}
		if has("tag_ids") {
			seen := map[uuid.UUID]bool{}
			for j, tag := range e.TagIDs {
				f := fmt.Sprintf("%stag_ids[%d]", p, j)
				if seen[tag] {
					return apperr.Invalid(f, "標籤重複")
				}
				seen[tag] = true
				if err := checkCategory(cats, f, tag, "tag", existing); err != nil {
					return err
				}
			}
		}
		if has("currency") && !validCurrency(e.Currency) {
			return apperr.Invalid(p+"currency", msgBadCurrency)
		}
		if has("budget_override_id") && e.BudgetOverrideID != nil {
			if err := checkCategory(cats, p+"budget_override_id", *e.BudgetOverrideID, "budget", existing); err != nil {
				return err
			}
		}
		if err := checkText(has, p, "merchant", e.Merchant, maxShortText); err != nil {
			return err
		}
		if err := checkText(has, p, "item", e.Item, maxShortText); err != nil {
			return err
		}
		if err := checkText(has, p, "note", e.Note, maxNoteText); err != nil {
			return err
		}
	}

	for i, in := range l.Incomes {
		p := fmt.Sprintf("incomes[%d].", i)
		if has("amount") {
			if !in.Amount.IsPositive() {
				return apperr.Invalid(p+"amount", "收入金額必須大於 0")
			}
			if !inRange(in.Amount) {
				return apperr.Invalid(p+"amount", msgTooLarge)
			}
			if !places(in.Amount, linePlaces) {
				return apperr.Invalid(p+"amount", "金額最多 2 位小數")
			}
		}
		if has("category_id") {
			if err := checkCategory(cats, p+"category_id", in.CategoryID, "income", existing); err != nil {
				return err
			}
		}
		if has("currency") && !validCurrency(in.Currency) {
			return apperr.Invalid(p+"currency", msgBadCurrency)
		}
		if has("account_id") && in.AccountID != nil {
			if _, err := checkAccount(accts, p+"account_id", *in.AccountID); err != nil {
				return err
			}
		}
		if (has("currency") || has("account_id")) && in.AccountID != nil {
			if a, ok := accts[*in.AccountID]; ok && a.currency != in.Currency {
				// 修改提案只改帳戶時，錯誤標在帳戶欄位。
				field := p + "currency"
				if !has("currency") {
					field = p + "account_id"
				}
				return apperr.Invalid(field, fmt.Sprintf("收入幣別 %s 與入帳帳戶的幣別 %s 不同；收入必須以入帳帳戶的幣別記錄", in.Currency, a.currency))
			}
		}
		if has("basket_account_id") && in.BasketAccountID != nil {
			a, err := checkAccount(accts, p+"basket_account_id", *in.BasketAccountID)
			if err != nil {
				return err
			}
			if a.typ != string(accounts.TypeBrokerage) || a.basketMode == nil || *a.basketMode != accounts.BasketHoldings || a.currency != "TWD" {
				return apperr.Invalid(p+"basket_account_id", "配息來源必須是以持有標的為籃子（holdings）的台幣證券帳戶")
			}
		}
		// 配息是台幣證券帳戶的流出，金額必須是台幣。
		if (has("currency") || has("basket_account_id")) && in.BasketAccountID != nil && in.Currency != "TWD" {
			return apperr.Invalid(p+"currency", "配息收入必須以台幣記錄")
		}
		if err := checkText(has, p, "note", in.Note, maxNoteText); err != nil {
			return err
		}
	}

	for i, b := range l.BudgetEntries {
		p := fmt.Sprintf("budget_entries[%d].", i)
		switch b.Kind {
		case "allocation":
			if has("amount") && !b.Amount.IsPositive() {
				return apperr.Invalid(p+"amount", "分配金額必須大於 0")
			}
		case "withdrawal":
			if has("amount") && !b.Amount.IsNegative() {
				return apperr.Invalid(p+"amount", "提領金額必須小於 0")
			}
		case "move":
			if has("amount") && b.Amount.IsZero() {
				return apperr.Invalid(p+"amount", "移轉金額不得為 0")
			}
		case "auto_deduction":
			return apperr.Invalid(p+"kind", "自動扣抵由系統產生，不可手動輸入")
		default:
			return apperr.Invalid(p+"kind", "預算異動類型不正確")
		}
		if has("amount") && !places(b.Amount, linePlaces) {
			return apperr.Invalid(p+"amount", "金額最多 2 位小數")
		}
		if has("amount") && !inRange(b.Amount) {
			return apperr.Invalid(p+"amount", msgTooLarge)
		}
		if has("budget_id") {
			if err := checkCategory(cats, p+"budget_id", b.BudgetID, "budget", existing); err != nil {
				return err
			}
		}
		if err := checkText(has, p, "note", b.Note, maxNoteText); err != nil {
			return err
		}
	}

	for i, t := range l.Transfers {
		p := fmt.Sprintf("transfers[%d].", i)
		from, err := checkAccount(accts, p+"from_account_id", t.FromAccountID)
		if err != nil {
			return err
		}
		to, err := checkAccount(accts, p+"to_account_id", t.ToAccountID)
		if err != nil {
			return err
		}
		if t.FromAccountID == t.ToAccountID {
			return apperr.Invalid(p+"to_account_id", "轉出與轉入帳戶不得相同")
		}
		if has("amount_from") && (!t.AmountFrom.IsPositive() || !places(t.AmountFrom, acctPlaces) || !inRange(t.AmountFrom)) {
			return apperr.Invalid(p+"amount_from", "轉出金額必須大於 0 且小於 100 兆，最多 4 位小數")
		}
		if has("amount_to") && (!t.AmountTo.IsPositive() || !places(t.AmountTo, acctPlaces) || !inRange(t.AmountTo)) {
			return apperr.Invalid(p+"amount_to", "轉入金額必須大於 0 且小於 100 兆，最多 4 位小數")
		}
		if has("fx_rate") {
			if from.currency != to.currency && t.FxRate == nil {
				return apperr.Invalid(p+"fx_rate", "幣別不同的轉移必須提供匯率")
			}
			if t.FxRate != nil && (!t.FxRate.IsPositive() || !t.FxRate.LessThan(maxFxRate) || !places(*t.FxRate, 8)) {
				return apperr.Invalid(p+"fx_rate", "匯率必須大於 0 且小於 100 億，最多 8 位小數")
			}
		}
		if err := checkText(has, p, "note", t.Note, maxNoteText); err != nil {
			return err
		}
	}

	seenBalance := map[uuid.UUID]bool{}
	for i, b := range l.Balances {
		p := fmt.Sprintf("balances[%d].", i)
		a, err := checkAccount(accts, p+"account_id", b.AccountID)
		if err != nil {
			return err
		}
		if seenBalance[b.AccountID] {
			return apperr.Invalid(p+"account_id", "同一筆紀錄中，每個帳戶只能有一筆餘額")
		}
		seenBalance[b.AccountID] = true
		if b.Delta != nil && has("delta") {
			if a.typ != string(accounts.TypeCash) {
				return apperr.Invalid(p+"delta", "增減只能用於現金帳戶")
			}
			if b.Delta.IsZero() || !places(*b.Delta, acctPlaces) || !inRange(*b.Delta) {
				return apperr.Invalid(p+"delta", "增減不可為 0 且須小於 100 兆，最多 4 位小數")
			}
			// 有支出時，扣款帳戶要與其中一筆支出同幣別（純增減沒有支出，不受限）。
			if len(l.Expenses) > 0 {
				if err := checkDeductionCurrency(l.Expenses, a.currency, p+"account_id"); err != nil {
					return err
				}
			}
		}
		// 扣款快照的 amount 由系統算出，草稿與確認不檢查；修改提案只改 amount 時照一般快照檢查。
		if has("amount") && (b.Delta == nil || !has("delta")) {
			if !places(b.Amount, acctPlaces) {
				return apperr.Invalid(p+"amount", "金額最多 4 位小數")
			}
			if !inRange(b.Amount) {
				return apperr.Invalid(p+"amount", msgTooLarge)
			}
			if accounts.Type(a.typ).IsLiability() && b.Amount.IsNegative() {
				return apperr.Invalid(p+"amount", "負債帳戶請以正數表示未繳或剩餘本金")
			}
			if a.typ == string(accounts.TypeCash) && b.Amount.IsNegative() {
				return apperr.Invalid(p+"amount", "現金帳戶的餘額不可為負數")
			}
		}
	}

	for i, t := range l.Trades {
		if err := validateTrade(t, fmt.Sprintf("trades[%d].", i), has, accts, insts, existing); err != nil {
			return err
		}
	}
	return nil
}

// checkDeductionCurrency 要求扣款帳戶幣別等於至少一筆支出的幣別（未指定視為 TWD）。
func checkDeductionCurrency(exps []ExpenseInput, acctCur, field string) error {
	var cur []string
	for _, e := range exps {
		c := e.Currency
		if c == "" {
			c = "TWD"
		}
		if c == acctCur {
			return nil
		}
		cur = append(cur, c)
	}
	return apperr.Invalid(field, fmt.Sprintf("扣款帳戶幣別 %s 與支出幣別 %s 不同", acctCur, strings.Join(cur, "、")))
}

// validateTrade 檢查一筆投資交易：帳戶必須是使用中的證券帳戶，標的使用中且幣別與帳戶相同。
func validateTrade(t TradeInput, p string, has func(string) bool, accts map[uuid.UUID]acctInfo, insts map[uuid.UUID]instInfo, existing refCounts) error {
	if has("account_id") {
		a, err := checkAccount(accts, p+"account_id", t.AccountID)
		if err != nil {
			return err
		}
		if a.typ != string(accounts.TypeBrokerage) {
			return apperr.Invalid(p+"account_id", "交易帳戶必須是證券帳戶")
		}
		if a.status != "active" && !existing.take(t.AccountID) {
			return apperr.Invalid(p+"account_id", "帳戶已關閉")
		}
	}
	if has("instrument_id") {
		in, ok := insts[t.InstrumentID]
		if !ok {
			return apperr.Invalid(p+"instrument_id", "標的不存在")
		}
		if a, ok := accts[t.AccountID]; ok && a.currency != in.currency {
			return apperr.Invalid(p+"instrument_id", "標的幣別必須與證券帳戶幣別相同")
		}
	}
	if has("quantity") && (t.Quantity.IsZero() || !t.Quantity.Abs().LessThan(maxUnits) || !places(t.Quantity, unitPlaces)) {
		return apperr.Invalid(p+"quantity", "股數不得為 0，絕對值須小於 1 兆，最多 6 位小數")
	}
	if has("price") && (!t.Price.IsPositive() || !t.Price.LessThan(maxUnits) || !places(t.Price, unitPlaces)) {
		return apperr.Invalid(p+"price", "成交價必須大於 0 且小於 1 兆，最多 6 位小數")
	}
	for _, x := range []struct {
		field, label string
		v            decimal.Decimal
	}{{"fee", "手續費", t.Fee}, {"tax", "交易稅", t.Tax}} {
		if !has(x.field) {
			continue
		}
		if x.v.IsNegative() || !places(x.v, acctPlaces) {
			return apperr.Invalid(p+x.field, x.label+"不得為負數，最多 4 位小數")
		}
		if !inRange(x.v) {
			return apperr.Invalid(p+x.field, msgTooLarge)
		}
	}
	return checkText(has, p, "note", t.Note, maxNoteText)
}

// checkText 在 has(field) 時檢查文字長度。
func checkText(has func(string) bool, prefix, field, v string, max int) error {
	if !has(field) {
		return nil
	}
	return textLen(prefix+field, v, max)
}

// deleteDraftLines 刪除事件的所有明細；RLS 只允許刪除草稿事件的明細。
func deleteDraftLines(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) error {
	for _, t := range []string{"amendments", "budget_entries", "expense_line_tags", "expense_lines", "income_lines", "transfers", "balance_snapshots", "investment_trades"} {
		if _, err := tx.Exec(ctx, `DELETE FROM finance.`+t+` WHERE event_id=$1`, eventID); err != nil {
			return err
		}
	}
	return nil
}

func (l Lines) insert(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID) error {
	for i, e := range l.Expenses {
		var id uuid.UUID
		err := tx.QueryRow(ctx,
			`INSERT INTO finance.expense_lines (user_id, event_id, position, amount, merchant, item, note, category_id, budget_override_id, currency)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
			uid, eventID, i, e.Amount, e.Merchant, e.Item, e.Note, e.CategoryID, e.BudgetOverrideID, e.Currency).Scan(&id)
		if err != nil {
			return err
		}
		for j, tag := range e.TagIDs {
			if _, err := tx.Exec(ctx,
				`INSERT INTO finance.expense_line_tags (user_id, event_id, expense_line_id, tag_id, position) VALUES ($1,$2,$3,$4,$5)`,
				uid, eventID, id, tag, j); err != nil {
				return err
			}
		}
	}
	for i, in := range l.Incomes {
		if _, err := tx.Exec(ctx,
			`INSERT INTO finance.income_lines (user_id, event_id, position, amount, category_id, account_id, note, basket_account_id, currency)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			uid, eventID, i, in.Amount, in.CategoryID, in.AccountID, in.Note, in.BasketAccountID, in.Currency); err != nil {
			return err
		}
	}
	for i, b := range l.BudgetEntries {
		if _, err := tx.Exec(ctx,
			`INSERT INTO finance.budget_entries (user_id, event_id, position, budget_id, amount, kind, note) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			uid, eventID, i, b.BudgetID, b.Amount, b.Kind, b.Note); err != nil {
			return err
		}
	}
	for i, t := range l.Transfers {
		if _, err := tx.Exec(ctx,
			`INSERT INTO finance.transfers (user_id, event_id, position, from_account_id, to_account_id, amount_from, amount_to, fx_rate, note)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			uid, eventID, i, t.FromAccountID, t.ToAccountID, t.AmountFrom, t.AmountTo, t.FxRate, t.Note); err != nil {
			return err
		}
	}
	for i, b := range l.Balances {
		amount := b.Amount
		if b.Delta != nil {
			// 扣款快照先寫入預覽結果；確認時才依當時餘額重算。
			before, err := latestBalance(ctx, tx, b.AccountID, "")
			if err != nil {
				return err
			}
			amount = b.Delta.Copy()
			if before != nil {
				amount = before.Add(*b.Delta)
			}
			if !inRange(amount) {
				return apperr.Invalid(fmt.Sprintf("balances[%d].delta", i), msgTooLarge)
			}
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO finance.balance_snapshots (user_id, event_id, position, account_id, amount, delta) VALUES ($1,$2,$3,$4,$5,$6)`,
			uid, eventID, i, b.AccountID, amount, b.Delta); err != nil {
			return err
		}
	}
	for i, t := range l.Trades {
		if _, err := tx.Exec(ctx,
			`INSERT INTO finance.investment_trades (user_id, event_id, position, account_id, instrument_id, quantity, price, fee, tax, note)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			uid, eventID, i, t.AccountID, t.InstrumentID, t.Quantity, t.Price, t.Fee, t.Tax, t.Note); err != nil {
			return err
		}
	}
	return insertAmendments(ctx, tx, uid, eventID, l.Amendments)
}

func collect[T any](ctx context.Context, tx pgx.Tx, sql string, eventID uuid.UUID, scan func(pgx.Rows) (T, error)) ([]T, error) {
	out := []T{}
	rows, err := tx.Query(ctx, sql, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// readLines 讀回事件未作廢的明細；系統產生的 auto_deduction 不列入。
func readLines(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (Lines, error) {
	var l Lines
	type expenseRow struct {
		id uuid.UUID
		in ExpenseInput
	}
	exps, err := collect(ctx, tx,
		`SELECT id, amount, currency, merchant, item, note, category_id, budget_override_id FROM finance.expense_lines
		 WHERE event_id=$1 AND voided_at IS NULL ORDER BY position, id`, eventID,
		func(r pgx.Rows) (expenseRow, error) {
			var x expenseRow
			err := r.Scan(&x.id, &x.in.Amount, &x.in.Currency, &x.in.Merchant, &x.in.Item, &x.in.Note, &x.in.CategoryID, &x.in.BudgetOverrideID)
			x.in.TagIDs = []uuid.UUID{}
			return x, err
		})
	if err != nil {
		return l, err
	}
	type tagRow struct{ line, tag uuid.UUID }
	tags, err := collect(ctx, tx,
		`SELECT expense_line_id, tag_id FROM finance.expense_line_tags
		 WHERE event_id=$1 AND voided_at IS NULL ORDER BY expense_line_id, position`, eventID,
		func(r pgx.Rows) (tagRow, error) {
			var x tagRow
			return x, r.Scan(&x.line, &x.tag)
		})
	if err != nil {
		return l, err
	}
	byLine := map[uuid.UUID][]uuid.UUID{}
	for _, t := range tags {
		byLine[t.line] = append(byLine[t.line], t.tag)
	}
	l.Expenses = make([]ExpenseInput, 0, len(exps))
	for _, x := range exps {
		if ts, ok := byLine[x.id]; ok {
			x.in.TagIDs = ts
		}
		id := x.id
		x.in.ID = &id
		l.Expenses = append(l.Expenses, x.in)
	}

	if l.Incomes, err = collect(ctx, tx,
		`SELECT id, amount, currency, category_id, account_id, note, basket_account_id FROM finance.income_lines
		 WHERE event_id=$1 AND voided_at IS NULL ORDER BY position, id`, eventID,
		func(r pgx.Rows) (IncomeInput, error) {
			var x IncomeInput
			return x, r.Scan(&x.ID, &x.Amount, &x.Currency, &x.CategoryID, &x.AccountID, &x.Note, &x.BasketAccountID)
		}); err != nil {
		return l, err
	}
	if l.BudgetEntries, err = collect(ctx, tx,
		`SELECT b.id, b.budget_id, b.amount, b.kind, b.note, coalesce(c.currency, '') FROM finance.budget_entries b
		 LEFT JOIN finance.categories c ON c.id = b.budget_id
		 WHERE b.event_id=$1 AND b.voided_at IS NULL AND b.kind <> 'auto_deduction' ORDER BY b.position, b.id`, eventID,
		func(r pgx.Rows) (BudgetEntryInput, error) {
			var x BudgetEntryInput
			return x, r.Scan(&x.ID, &x.BudgetID, &x.Amount, &x.Kind, &x.Note, &x.Currency)
		}); err != nil {
		return l, err
	}
	if l.Transfers, err = collect(ctx, tx,
		`SELECT id, from_account_id, to_account_id, amount_from, amount_to, fx_rate, note FROM finance.transfers
		 WHERE event_id=$1 AND voided_at IS NULL ORDER BY position, id`, eventID,
		func(r pgx.Rows) (TransferInput, error) {
			var x TransferInput
			return x, r.Scan(&x.ID, &x.FromAccountID, &x.ToAccountID, &x.AmountFrom, &x.AmountTo, &x.FxRate, &x.Note)
		}); err != nil {
		return l, err
	}
	if l.Balances, err = collect(ctx, tx,
		`SELECT id, account_id, amount, delta, to_char(balance_on, 'YYYY-MM-DD'), prev_amount FROM finance.balance_snapshots
		 WHERE event_id=$1 AND voided_at IS NULL ORDER BY position, id`, eventID,
		func(r pgx.Rows) (BalanceInput, error) {
			var x BalanceInput
			return x, r.Scan(&x.ID, &x.AccountID, &x.Amount, &x.Delta, &x.BalanceOn, &x.PrevAmount)
		}); err != nil {
		return l, err
	}
	if l.Trades, err = collect(ctx, tx,
		`SELECT t.id, t.account_id, t.instrument_id, i.symbol, i.asset_class, i.name,
		        NOT EXISTS (SELECT 1 FROM finance.posted_investment_trades p WHERE p.instrument_id = t.instrument_id),
		        t.quantity, t.price, t.fee, t.tax, t.note
		 FROM finance.investment_trades t JOIN finance.instruments i ON i.id = t.instrument_id
		 WHERE t.event_id=$1 AND t.voided_at IS NULL ORDER BY t.position, t.id`, eventID,
		func(r pgx.Rows) (TradeInput, error) {
			var x TradeInput
			return x, r.Scan(&x.ID, &x.AccountID, &x.InstrumentID, &x.Symbol, &x.AssetClass, &x.Name, &x.NewInstrument,
				&x.Quantity, &x.Price, &x.Fee, &x.Tax, &x.Note)
		}); err != nil {
		return l, err
	}
	if l.Amendments, err = readAmendments(ctx, tx, eventID); err != nil {
		return l, err
	}
	return l, nil
}

// resolveInstruments 依代號找到或建立每筆交易的標的，寫回 InstrumentID；輸入中的 instrument_id 一律忽略。
// 市場由證券帳戶的幣別決定；帳戶不存在、不是證券帳戶或已關閉時回帳戶錯誤，且不建立標的。
func (l *Lines) resolveInstruments(ctx context.Context, tx pgx.Tx, uid uuid.UUID, existing refCounts) error {
	existing = existing.clone()
	if len(l.Trades) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(l.Trades))
	for i, t := range l.Trades {
		ids[i] = t.AccountID
	}
	accts, err := loadAccounts(ctx, tx, ids)
	if err != nil {
		return err
	}
	for i := range l.Trades {
		t := &l.Trades[i]
		p := fmt.Sprintf("trades[%d].", i)
		if strings.TrimSpace(t.Symbol) == "" {
			return apperr.Invalid(p+"symbol", "請指定標的代號")
		}
		a, err := checkAccount(accts, p+"account_id", t.AccountID)
		if err != nil {
			return err
		}
		if a.typ != string(accounts.TypeBrokerage) {
			return apperr.Invalid(p+"account_id", "交易帳戶必須是證券帳戶")
		}
		if a.status != "active" && !existing.take(t.AccountID) {
			return apperr.Invalid(p+"account_id", "帳戶已關閉")
		}
		market := map[string]string{"TWD": "TW", "USD": "US"}[a.currency]
		if t.InstrumentID, err = investments.EnsureInstrument(ctx, tx, uid, market, t.Symbol, t.AssetClass, t.Name, p); err != nil {
			return err
		}
	}
	return nil
}
