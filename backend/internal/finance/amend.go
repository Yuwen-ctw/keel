package finance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
)

// 修改提案：已確認入帳的明細不直接修改，而是以 kind=amendment 的事件提出修改項目，
// 確認時才套用，並把每一筆修改的前後內容寫入 core.record_changes。

type amendTarget struct {
	table  string   // 實際資料表，也是 record_changes.target_table
	fields []string // 允許修改的欄位（白名單），也是修改紀錄快照的欄位
}

var amendTargets = map[string]amendTarget{
	"expense_line":     {"finance.expense_lines", []string{"amount", "currency", "merchant", "item", "note", "category_id", "tag_ids", "budget_override_id"}},
	"income_line":      {"finance.income_lines", []string{"amount", "currency", "category_id", "account_id", "note", "basket_account_id"}},
	"budget_entry":     {"finance.budget_entries", []string{"amount", "budget_id", "note"}},
	"transfer":         {"finance.transfers", []string{"amount_from", "amount_to", "fx_rate", "note"}},
	"balance_snapshot": {"finance.balance_snapshots", []string{"amount"}},
	"investment_trade": {"finance.investment_trades", []string{"quantity", "price", "fee", "tax", "note"}},
}

// nullableFields 可以設為 null 的欄位；其餘欄位設為 null 回 Invalid。
var nullableFields = map[string]bool{"budget_override_id": true, "account_id": true, "fx_rate": true, "basket_account_id": true}

// deductionFields 支出的這些欄位變更時，預算自動扣款要重算。
var deductionFields = []string{"amount", "category_id", "budget_override_id"}

// targetRow 是修改目標目前的內容；lines 中只有對應種類的陣列有一筆資料。
type targetRow struct {
	eventID     uuid.UUID
	eventStatus string
	occurredOn  string // 目標所屬事件的日期
	voidedAt    *time.Time
	kind        string // 只用於 budget_entry
	lines       Lines
}

const targetHead = `SELECT l.event_id, e.status, to_char(e.occurred_on, 'YYYY-MM-DD'), l.voided_at, `

// loadTarget 讀取修改目標；找不到（含他人資料，RLS 擋掉）時 found 為 false。
func loadTarget(ctx context.Context, tx pgx.Tx, target string, id uuid.UUID) (r targetRow, found bool, err error) {
	query := func(cols string, dest ...any) error {
		sql := targetHead + cols + ` FROM ` + amendTargets[target].table + ` l JOIN core.events e ON e.id = l.event_id WHERE l.id = $1`
		return tx.QueryRow(ctx, sql, id).Scan(append([]any{&r.eventID, &r.eventStatus, &r.occurredOn, &r.voidedAt}, dest...)...)
	}
	switch target {
	case "expense_line":
		var x ExpenseInput
		err = query(`l.amount, l.currency, l.merchant, l.item, l.note, l.category_id, l.budget_override_id`,
			&x.Amount, &x.Currency, &x.Merchant, &x.Item, &x.Note, &x.CategoryID, &x.BudgetOverrideID)
		if err == nil {
			var rows pgx.Rows
			rows, err = tx.Query(ctx, `SELECT tag_id FROM finance.expense_line_tags
				WHERE expense_line_id = $1 AND voided_at IS NULL ORDER BY position, tag_id`, id)
			if err == nil {
				x.TagIDs, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			}
		}
		r.lines.Expenses = []ExpenseInput{x}
	case "income_line":
		var x IncomeInput
		err = query(`l.amount, l.currency, l.category_id, l.account_id, l.note, l.basket_account_id`,
			&x.Amount, &x.Currency, &x.CategoryID, &x.AccountID, &x.Note, &x.BasketAccountID)
		r.lines.Incomes = []IncomeInput{x}
	case "budget_entry":
		var x BudgetEntryInput
		err = query(`l.amount, l.budget_id, l.kind, l.note`, &x.Amount, &x.BudgetID, &x.Kind, &x.Note)
		r.kind = x.Kind
		r.lines.BudgetEntries = []BudgetEntryInput{x}
	case "transfer":
		var x TransferInput
		err = query(`l.from_account_id, l.to_account_id, l.amount_from, l.amount_to, l.fx_rate, l.note`,
			&x.FromAccountID, &x.ToAccountID, &x.AmountFrom, &x.AmountTo, &x.FxRate, &x.Note)
		r.lines.Transfers = []TransferInput{x}
	case "balance_snapshot":
		var x BalanceInput
		err = query(`l.account_id, l.amount`, &x.AccountID, &x.Amount)
		r.lines.Balances = []BalanceInput{x}
	case "investment_trade":
		var x TradeInput
		err = query(`l.account_id, l.instrument_id, l.quantity, l.price, l.fee, l.tax, l.note`,
			&x.AccountID, &x.InstrumentID, &x.Quantity, &x.Price, &x.Fee, &x.Tax, &x.Note)
		r.lines.Trades = []TradeInput{x}
	default:
		return r, false, fmt.Errorf("unknown amendment target %q", target)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

// snapshot 把目標內容轉成修改紀錄用的 JSON：白名單欄位（金額為字串）加上 voided_at。
func snapshot(target string, r targetRow) (map[string]any, error) {
	var line any
	switch target {
	case "expense_line":
		line = r.lines.Expenses[0]
	case "income_line":
		line = r.lines.Incomes[0]
	case "budget_entry":
		line = r.lines.BudgetEntries[0]
	case "transfer":
		line = r.lines.Transfers[0]
	case "balance_snapshot":
		line = r.lines.Balances[0]
	case "investment_trade":
		line = r.lines.Trades[0]
	}
	raw, err := json.Marshal(line)
	if err != nil {
		return nil, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	out := map[string]any{"voided_at": r.voidedAt}
	for _, f := range amendTargets[target].fields {
		out[f] = all[f]
	}
	return out, nil
}

// decodeField 解碼 set 中的一個值；不可為 null 的欄位遇到 null 回 errNullField。
func decodeField[T any](raw json.RawMessage, dst *T, nullable bool) error {
	if string(bytes.TrimSpace(raw)) == "null" {
		if !nullable {
			return errNullField
		}
		var zero T
		*dst = zero
		return nil
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return errBadField
	}
	*dst = v
	return nil
}

var (
	errNullField = errors.New("null field")
	errBadField  = errors.New("bad field")
)

// applySet 把 set 套用到目標目前的內容上，回傳修改後的內容（不寫入資料庫）。
func applySet(target string, cur Lines, set map[string]json.RawMessage, prefix string) (Lines, error) {
	var out Lines
	var e ExpenseInput
	var in IncomeInput
	var b BudgetEntryInput
	var t TransferInput
	var bal BalanceInput
	var tr TradeInput
	switch target {
	case "expense_line":
		e = cur.Expenses[0]
	case "income_line":
		in = cur.Incomes[0]
	case "budget_entry":
		b = cur.BudgetEntries[0]
	case "transfer":
		t = cur.Transfers[0]
	case "balance_snapshot":
		bal = cur.Balances[0]
	case "investment_trade":
		tr = cur.Trades[0]
	}
	for _, k := range sortedKeys(set) {
		raw, nullable := set[k], nullableFields[k]
		var err error
		switch target + "." + k {
		case "expense_line.amount":
			err = decodeField(raw, &e.Amount, nullable)
		case "expense_line.currency":
			err = decodeField(raw, &e.Currency, nullable)
		case "expense_line.merchant":
			err = decodeField(raw, &e.Merchant, nullable)
		case "expense_line.item":
			err = decodeField(raw, &e.Item, nullable)
		case "expense_line.note":
			err = decodeField(raw, &e.Note, nullable)
		case "expense_line.category_id":
			err = decodeField(raw, &e.CategoryID, nullable)
		case "expense_line.tag_ids":
			err = decodeField(raw, &e.TagIDs, nullable)
		case "expense_line.budget_override_id":
			err = decodeField(raw, &e.BudgetOverrideID, nullable)
		case "income_line.amount":
			err = decodeField(raw, &in.Amount, nullable)
		case "income_line.currency":
			err = decodeField(raw, &in.Currency, nullable)
		case "income_line.category_id":
			err = decodeField(raw, &in.CategoryID, nullable)
		case "income_line.account_id":
			err = decodeField(raw, &in.AccountID, nullable)
		case "income_line.note":
			err = decodeField(raw, &in.Note, nullable)
		case "income_line.basket_account_id":
			err = decodeField(raw, &in.BasketAccountID, nullable)
		case "budget_entry.amount":
			err = decodeField(raw, &b.Amount, nullable)
		case "budget_entry.budget_id":
			err = decodeField(raw, &b.BudgetID, nullable)
		case "budget_entry.note":
			err = decodeField(raw, &b.Note, nullable)
		case "transfer.amount_from":
			err = decodeField(raw, &t.AmountFrom, nullable)
		case "transfer.amount_to":
			err = decodeField(raw, &t.AmountTo, nullable)
		case "transfer.fx_rate":
			err = decodeField(raw, &t.FxRate, nullable)
		case "transfer.note":
			err = decodeField(raw, &t.Note, nullable)
		case "balance_snapshot.amount":
			err = decodeField(raw, &bal.Amount, nullable)
		case "investment_trade.quantity":
			err = decodeField(raw, &tr.Quantity, nullable)
		case "investment_trade.price":
			err = decodeField(raw, &tr.Price, nullable)
		case "investment_trade.fee":
			err = decodeField(raw, &tr.Fee, nullable)
		case "investment_trade.tax":
			err = decodeField(raw, &tr.Tax, nullable)
		case "investment_trade.note":
			err = decodeField(raw, &tr.Note, nullable)
		default:
			err = errors.New("field not in whitelist") // 呼叫前已檢查白名單，不應發生
		}
		switch {
		case errors.Is(err, errNullField):
			return out, apperr.Invalid(prefix+"set."+k, "此欄位不可為空值")
		case err != nil:
			return out, apperr.Invalid(prefix+"set."+k, "欄位格式錯誤")
		}
	}
	switch target {
	case "expense_line":
		if e.TagIDs == nil {
			e.TagIDs = []uuid.UUID{}
		}
		out.Expenses = []ExpenseInput{e}
	case "income_line":
		out.Incomes = []IncomeInput{in}
	case "budget_entry":
		out.BudgetEntries = []BudgetEntryInput{b}
	case "transfer":
		out.Transfers = []TransferInput{t}
	case "balance_snapshot":
		out.Balances = []BalanceInput{bal}
	case "investment_trade":
		out.Trades = []TradeInput{tr}
	}
	return out, nil
}

func sortedKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// remapField 把一般明細驗證的欄位路徑（例如 expenses[0].amount）換成修改項目的路徑（amendments[i].set.amount）。
func remapField(err error, prefix string) error {
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid" {
		return err
	}
	if _, rest, ok := strings.Cut(ae.Field, "]."); ok {
		return apperr.Invalid(prefix+"set."+rest, ae.Message)
	}
	return err
}

type preparedAmendment struct {
	before targetRow
	merged Lines // 只用於 update
}

// prepareAmendment 驗證一項修改並讀取目標目前的內容。
// atConfirm 為 true 時（確認階段），目標已作廢回 conflict；草稿階段則回 invalid。
func prepareAmendment(ctx context.Context, tx pgx.Tx, i int, a AmendmentInput, atConfirm bool) (preparedAmendment, error) {
	var pa preparedAmendment
	p := fmt.Sprintf("amendments[%d].", i)
	spec, ok := amendTargets[a.Target]
	if !ok {
		return pa, apperr.Invalid(p+"target", "修改目標類型不正確")
	}
	switch a.Action {
	case "update":
		if len(a.Set) == 0 {
			return pa, apperr.Invalid(p+"set", "請指定要修改的欄位")
		}
	case "void":
		if len(a.Set) > 0 {
			return pa, apperr.Invalid(p+"set", "作廢時不可指定修改欄位")
		}
	default:
		return pa, apperr.Invalid(p+"action", "修改動作必須是 update 或 void")
	}
	for _, k := range sortedKeys(a.Set) {
		if !slices.Contains(spec.fields, k) {
			return pa, apperr.Invalid(p+"set."+k, "此欄位不可修改")
		}
	}

	row, found, err := loadTarget(ctx, tx, a.Target, a.TargetID)
	if err != nil {
		return pa, err
	}
	if !found {
		return pa, apperr.Invalid(p+"target_id", "找不到修改目標")
	}
	if row.eventStatus != "confirmed" {
		return pa, apperr.Invalid(p+"target_id", "只能修改已確認入帳的紀錄")
	}
	if a.Target == "budget_entry" && row.kind == "auto_deduction" {
		return pa, apperr.Invalid(p+"target_id", "自動扣款跟著支出變動，請改為修改對應的支出")
	}
	if row.voidedAt != nil {
		if atConfirm {
			return pa, apperr.Conflict("修改目標已被作廢，請重新提出修改")
		}
		return pa, apperr.Invalid(p+"target_id", "修改目標已作廢")
	}
	pa.before = row
	if a.Action == "void" {
		return pa, nil
	}

	merged, err := applySet(a.Target, row.lines, a.Set, p)
	if err != nil {
		return pa, err
	}
	has := func(f string) bool { _, ok := a.Set[f]; return ok }
	if err := merged.validateLines(ctx, tx, has, row.lines.refIDs()); err != nil {
		return pa, remapField(err, p)
	}
	if a.Target == "expense_line" {
		if err := checkAmendedExpenseCurrency(ctx, tx, a, merged.Expenses[0], row.occurredOn, p); err != nil {
			return pa, err
		}
	}
	if a.Target == "budget_entry" {
		if err := checkSameBudgetCurrency(ctx, tx, row.lines.BudgetEntries[0].BudgetID, merged.BudgetEntries[0].BudgetID, p); err != nil {
			return pa, err
		}
	}
	pa.merged = merged
	return pa, nil
}

// checkAmendedExpenseCurrency 檢查修改後的支出幣別與扣款預算相同（沿用 updateTarget 決定扣款的方式）：
// 改了分類或預算指定時，扣款會以原事件的日期重新決定，依新的歸屬檢查；
// 只改幣別時扣款沿用原本的預算，與該預算比對；原本沒有扣款則不檢查。
func checkAmendedExpenseCurrency(ctx context.Context, tx pgx.Tx, a AmendmentInput, e ExpenseInput, occurredOn, prefix string) error {
	_, curChanged := a.Set["currency"]
	_, catChanged := a.Set["category_id"]
	_, overrideChanged := a.Set["budget_override_id"]
	field := prefix + "set.currency"
	switch {
	case curChanged:
	case overrideChanged:
		field = prefix + "set.budget_override_id"
	case catChanged:
		field = prefix + "set.category_id"
	default:
		return nil
	}
	if catChanged || overrideChanged {
		return checkExpenseBudgetCurrency(ctx, tx, e, occurredOn, field)
	}
	var budgetID uuid.UUID
	err := tx.QueryRow(ctx,
		`SELECT budget_id FROM finance.budget_entries
		 WHERE expense_line_id = $1 AND kind = 'auto_deduction' AND voided_at IS NULL`, a.TargetID).Scan(&budgetID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return checkBudgetCurrency(ctx, tx, budgetID, e.Currency, field)
}

// checkSameBudgetCurrency 檢查預算異動改到的預算與原預算同幣別；金額以預算的幣別解讀，跨幣別改預算會改變金額的意義。
func checkSameBudgetCurrency(ctx context.Context, tx pgx.Tx, from, to uuid.UUID, prefix string) error {
	if from == to {
		return nil
	}
	var same bool
	if err := tx.QueryRow(ctx,
		`SELECT coalesce(a.currency, 'TWD') = coalesce(b.currency, 'TWD')
		 FROM finance.categories a, finance.categories b WHERE a.id = $1 AND b.id = $2`, from, to).Scan(&same); err != nil {
		return err
	}
	if !same {
		return apperr.Invalid(prefix+"set.budget_id", "不能把預算異動改到不同幣別的預算，請作廢後重新記錄")
	}
	return nil
}

// lockTargets 依 (資料表, id) 排序後以 FOR UPDATE 鎖住所有修改目標，
// 讓同時確認、修改同一筆資料的提案依序執行（後者會看到前者的作廢而得到 conflict）。
func lockTargets(ctx context.Context, tx pgx.Tx, list []AmendmentInput) error {
	type key struct {
		table string
		id    uuid.UUID
	}
	var keys []key
	for _, a := range list {
		if spec, ok := amendTargets[a.Target]; ok {
			keys = append(keys, key{spec.table, a.TargetID})
		}
	}
	slices.SortFunc(keys, func(x, y key) int {
		if c := strings.Compare(x.table, y.table); c != 0 {
			return c
		}
		return bytes.Compare(x.id[:], y.id[:])
	})
	keys = slices.Compact(keys)
	for _, k := range keys {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM `+k.table+` WHERE id = $1 FOR UPDATE`, k.id); err != nil {
			return err
		}
	}
	return nil
}

// validateAmendments 驗證所有修改項目；atConfirm 時先鎖住目標列。
func validateAmendments(ctx context.Context, tx pgx.Tx, list []AmendmentInput, atConfirm bool) error {
	if atConfirm {
		if err := lockTargets(ctx, tx, list); err != nil {
			return err
		}
	}
	for i, a := range list {
		if _, err := prepareAmendment(ctx, tx, i, a, atConfirm); err != nil {
			return err
		}
	}
	return nil
}

// applyAmendments 依序套用修改：讀取 before → 更新或作廢 → 讀取 after → 寫入 core.record_changes。
// 呼叫前 validateAmendments(atConfirm=true) 已鎖住目標列；每一項仍以最新內容重新驗證，
// 因此同一提案中先作廢、再修改同一筆時，後者回 conflict。
func applyAmendments(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, list []AmendmentInput) error {
	var touched []uuid.UUID // 收入或預算異動被修改的原事件
	var holdings []holdingKey
	holdingField := map[holdingKey]string{} // 影響該持股的第一個修改項目
	for i, a := range list {
		pa, err := prepareAmendment(ctx, tx, i, a, true)
		if err != nil {
			return err
		}
		before, err := snapshot(a.Target, pa.before)
		if err != nil {
			return err
		}
		if a.Action == "void" {
			err = voidTarget(ctx, tx, a.Target, a.TargetID)
		} else {
			err = updateTarget(ctx, tx, uid, a, pa)
		}
		if err != nil {
			return err
		}
		row, found, err := loadTarget(ctx, tx, a.Target, a.TargetID)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("amendment target %s disappeared", a.TargetID)
		}
		after, err := snapshot(a.Target, row)
		if err != nil {
			return err
		}
		if err := insertRecordChanges(ctx, tx, uid, eventID, amendTargets[a.Target].table,
			[]recordChange{{a.TargetID, before, after}}); err != nil {
			return err
		}
		if a.Target == "income_line" || a.Target == "budget_entry" {
			touched = append(touched, pa.before.eventID)
		}
		_, qtyChanged := a.Set["quantity"]
		if a.Target == "investment_trade" && (a.Action == "void" || qtyChanged) {
			tr := pa.before.lines.Trades[0]
			k := holdingKey{tr.AccountID, tr.InstrumentID}
			if _, seen := holdingField[k]; !seen {
				holdings = append(holdings, k)
				holdingField[k] = fmt.Sprintf("amendments[%d].action", i)
				if qtyChanged {
					holdingField[k] = fmt.Sprintf("amendments[%d].set.quantity", i)
				}
			}
		}
	}
	// 交易股數變更或作廢後，以已入帳交易重新核對受影響的持股在任何日期都不為負。
	if err := checkPostedHoldings(ctx, tx, holdings, holdingField); err != nil {
		return err
	}
	// 所有修改都套用後，重新核對被修改的原事件的加總（只計未作廢的明細），
	// 所以需要成對修改時（例如移轉的兩邊、薪資的收入與分配）必須放在同一個提案中。
	slices.SortFunc(touched, func(x, y uuid.UUID) int { return bytes.Compare(x[:], y[:]) })
	for _, id := range slices.Compact(touched) {
		if err := checkEventTotals(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// checkEventTotals 以資料庫中未作廢的明細重新核對事件的加總規則。
func checkEventTotals(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) error {
	var kind string
	if err := tx.QueryRow(ctx, `SELECT kind FROM core.events WHERE id = $1`, eventID).Scan(&kind); err != nil {
		return err
	}
	income, allocated, moved := map[string]decimal.Decimal{}, map[string]decimal.Decimal{}, map[string]decimal.Decimal{}
	signs := map[string][2]bool{}
	rows, err := tx.Query(ctx, `SELECT 'income', currency, sum(amount), false, false FROM finance.income_lines
		WHERE event_id = $1 AND voided_at IS NULL GROUP BY currency
		UNION ALL
		SELECT b.kind, coalesce(c.currency, 'TWD'), sum(b.amount), bool_or(b.amount < 0), bool_or(b.amount > 0)
		FROM finance.budget_entries b JOIN finance.categories c ON c.id = b.budget_id
		WHERE b.event_id = $1 AND b.voided_at IS NULL AND b.kind IN ('allocation', 'move') GROUP BY b.kind, c.currency`, eventID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k, cur string
		var sum decimal.Decimal
		var neg, pos bool
		if err := rows.Scan(&k, &cur, &sum, &neg, &pos); err != nil {
			return err
		}
		switch k {
		case "income":
			income[cur] = sum
		case "allocation":
			allocated[cur] = sum
		case "move":
			moved[cur] = sum
			signs[cur] = [2]bool{neg, pos}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return checkTotals("amendments", kind, income, allocated, moved, signs)
}

// voidTarget 作廢目標；支出連同標籤與預算自動扣款一起作廢。
func voidTarget(ctx context.Context, tx pgx.Tx, target string, id uuid.UUID) error {
	if _, err := tx.Exec(ctx, `UPDATE `+amendTargets[target].table+` SET voided_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	if target != "expense_line" {
		return nil
	}
	if _, err := tx.Exec(ctx,
		`UPDATE finance.expense_line_tags SET voided_at = now() WHERE expense_line_id = $1 AND voided_at IS NULL`, id); err != nil {
		return err
	}
	return voidDeduction(ctx, tx, id)
}

func voidDeduction(ctx context.Context, tx pgx.Tx, expenseLineID uuid.UUID) error {
	return voidDeductions(ctx, tx, []uuid.UUID{expenseLineID})
}

// voidDeductions 作廢這些支出目前的自動扣款（一次更新）。
func voidDeductions(ctx context.Context, tx pgx.Tx, expenseLineIDs []uuid.UUID) error {
	_, err := tx.Exec(ctx,
		`UPDATE finance.budget_entries SET voided_at = now()
		 WHERE expense_line_id = ANY($1) AND kind = 'auto_deduction' AND voided_at IS NULL`, expenseLineIDs)
	return err
}

// reamountDeduction 作廢支出目前的自動扣款，並以相同的事件、預算與規則寫入新金額（支出的相反數）。
// 原本沒有扣款（未對應預算）時不產生。
func reamountDeduction(ctx context.Context, tx pgx.Tx, expenseLineID uuid.UUID, amount decimal.Decimal) error {
	var oldID uuid.UUID
	err := tx.QueryRow(ctx,
		`UPDATE finance.budget_entries SET voided_at = now()
		 WHERE expense_line_id = $1 AND kind = 'auto_deduction' AND voided_at IS NULL RETURNING id`, expenseLineID).Scan(&oldID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO finance.budget_entries (user_id, event_id, position, budget_id, amount, kind, expense_line_id, rule_id)
		 SELECT user_id, event_id, position, budget_id, $2, kind, expense_line_id, rule_id
		 FROM finance.budget_entries WHERE id = $1`, oldID, amount.Neg())
	return err
}

// updateTarget 以修改後的內容更新白名單欄位；支出經 writeExpenses（與批次修改共用），預算扣款的重算規則見該函式。
func updateTarget(ctx context.Context, tx pgx.Tx, uid uuid.UUID, a AmendmentInput, pa preparedAmendment) error {
	m := pa.merged
	var err error
	switch a.Target {
	case "expense_line":
		_, tagsChanged := a.Set["tag_ids"]
		err = writeExpenses(ctx, tx, uid, []expenseWrite{{
			id: a.TargetID, eventID: pa.before.eventID, occurredOn: pa.before.occurredOn, line: m.Expenses[0],
			tagsChanged: tagsChanged, changed: func(f string) bool { _, ok := a.Set[f]; return ok },
		}})
	case "income_line":
		in := m.Incomes[0]
		_, err = tx.Exec(ctx,
			`UPDATE finance.income_lines SET amount=$2, category_id=$3, account_id=$4, note=$5, basket_account_id=$6, currency=$7 WHERE id=$1`,
			a.TargetID, in.Amount, in.CategoryID, in.AccountID, in.Note, in.BasketAccountID, in.Currency)
	case "budget_entry":
		b := m.BudgetEntries[0]
		_, err = tx.Exec(ctx, `UPDATE finance.budget_entries SET amount=$2, budget_id=$3, note=$4 WHERE id=$1`,
			a.TargetID, b.Amount, b.BudgetID, b.Note)
	case "transfer":
		t := m.Transfers[0]
		_, err = tx.Exec(ctx, `UPDATE finance.transfers SET amount_from=$2, amount_to=$3, fx_rate=$4, note=$5 WHERE id=$1`,
			a.TargetID, t.AmountFrom, t.AmountTo, t.FxRate, t.Note)
	case "balance_snapshot":
		_, err = tx.Exec(ctx, `UPDATE finance.balance_snapshots SET amount=$2 WHERE id=$1`, a.TargetID, m.Balances[0].Amount)
	case "investment_trade":
		tr := m.Trades[0]
		_, err = tx.Exec(ctx, `UPDATE finance.investment_trades SET quantity=$2, price=$3, fee=$4, tax=$5, note=$6 WHERE id=$1`,
			a.TargetID, tr.Quantity, tr.Price, tr.Fee, tr.Tax, tr.Note)
	}
	return err
}

// expenseWrite 是一筆已入帳支出修改後要寫入的內容；修改提案與批次修改都經 writeExpenses 寫入。
type expenseWrite struct {
	id, eventID uuid.UUID
	occurredOn  string            // 支出所屬事件的日期，重新決定扣款預算時使用
	line        ExpenseInput      // 修改後的完整內容（白名單欄位全部寫入）
	tagsChanged bool              // 修改提案：標籤有變更時，整組換成 line.TagIDs
	addTags     []uuid.UUID       // 批次修改：只加上這些標籤（排在既有標籤之後）
	removeTags  []uuid.UUID       // 批次修改：只移除這些標籤
	changed     func(string) bool // 哪些欄位有變更，決定預算扣款如何重算
}

// writeExpenses 以修改後的內容更新支出的白名單欄位、變更標籤，並重算預算自動扣款。
// 欄位更新、標籤與重新產生扣款都是批次 SQL，筆數不影響往返次數；
// 只改金額的扣款（只有修改提案會發生）逐筆以 reamountDeduction 處理。
// 分類或預算指定變更時，作廢舊的自動扣款，並以支出原本的日期重新查規則產生；
// 只改金額時沿用原扣款的預算與規則（扣款仍掛在支出所屬的事件）。
func writeExpenses(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ws []expenseWrite) error {
	if len(ws) == 0 {
		return nil
	}
	n := len(ws)
	ids, cats := make([]uuid.UUID, n), make([]uuid.UUID, n)
	overrides := make([]*uuid.UUID, n)
	amounts := make([]decimal.Decimal, n)
	merchants, items, notes, currencies := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	for i, w := range ws {
		e := w.line
		ids[i], amounts[i], merchants[i], items[i], notes[i] = w.id, e.Amount, e.Merchant, e.Item, e.Note
		cats[i], overrides[i], currencies[i] = e.CategoryID, e.BudgetOverrideID, e.Currency
	}
	if _, err := tx.Exec(ctx,
		`UPDATE finance.expense_lines l SET amount=u.amount, merchant=u.merchant, item=u.item, note=u.note,
		        category_id=u.category_id, budget_override_id=u.budget_override_id, currency=u.currency
		 FROM unnest($1::uuid[], $2::numeric[], $3::text[], $4::text[], $5::text[], $6::uuid[], $7::uuid[], $8::text[])
		      AS u(id, amount, merchant, item, note, category_id, budget_override_id, currency)
		 WHERE l.id = u.id`,
		ids, amounts, merchants, items, notes, cats, overrides, currencies); err != nil {
		return err
	}
	var tagSets []lineTags
	var adds, removes []lineTags
	var redo []deductionTarget
	var redoIDs []uuid.UUID
	for _, w := range ws {
		if w.tagsChanged {
			tagSets = append(tagSets, lineTags{w.eventID, w.id, w.line.TagIDs})
		}
		if len(w.addTags) > 0 {
			adds = append(adds, lineTags{w.eventID, w.id, w.addTags})
		}
		if len(w.removeTags) > 0 {
			removes = append(removes, lineTags{w.eventID, w.id, w.removeTags})
		}
		switch {
		case w.changed("category_id") || w.changed("budget_override_id"):
			// 預算歸屬可能改變：以支出原本的日期重新查規則。
			redo = append(redo, deductionTarget{w.id, w.occurredOn})
			redoIDs = append(redoIDs, w.id)
		case slices.ContainsFunc(deductionFields, w.changed):
			// 只改金額：沿用原扣款的預算與規則，之後新增或變更的規則不影響已入帳的扣款。
			if err := reamountDeduction(ctx, tx, w.id, w.line.Amount); err != nil {
				return err
			}
		}
	}
	if err := replaceTags(ctx, tx, uid, tagSets); err != nil {
		return err
	}
	if err := removeTags(ctx, tx, removes); err != nil {
		return err
	}
	if err := addTags(ctx, tx, uid, adds); err != nil {
		return err
	}
	if len(redo) == 0 {
		return nil
	}
	if err := voidDeductions(ctx, tx, redoIDs); err != nil {
		return err
	}
	return applyAutoDeductions(ctx, tx, uid, redo)
}

// lineTags 是一筆支出修改後的完整標籤（依順序）。
type lineTags struct {
	eventID, lineID uuid.UUID
	tags            []uuid.UUID
}

// replaceTags 把每筆支出的標籤換成指定的標籤（兩次批次更新）：不在新標籤中的設 voided_at；
// 新的標籤寫入，曾被作廢的同一標籤（主鍵相同）則重新啟用並更新順序。
func replaceTags(ctx context.Context, tx pgx.Tx, uid uuid.UUID, sets []lineTags) error {
	if len(sets) == 0 {
		return nil
	}
	lineIDs := make([]uuid.UUID, len(sets))
	for i, s := range sets {
		lineIDs[i] = s.lineID
	}
	evs, lines, tags, positions := flattenTags(sets)
	if _, err := tx.Exec(ctx,
		`UPDATE finance.expense_line_tags t SET voided_at = now()
		 WHERE t.expense_line_id = ANY($1) AND t.voided_at IS NULL
		   AND NOT EXISTS (SELECT 1 FROM unnest($2::uuid[], $3::uuid[]) AS k(line, tag)
		                   WHERE k.line = t.expense_line_id AND k.tag = t.tag_id)`, lineIDs, lines, tags); err != nil {
		return err
	}
	if len(tags) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO finance.expense_line_tags (user_id, event_id, expense_line_id, tag_id, position)
		 SELECT $1, k.ev, k.line, k.tag, k.pos FROM unnest($2::uuid[], $3::uuid[], $4::uuid[], $5::int[]) AS k(ev, line, tag, pos)
		 ON CONFLICT (expense_line_id, tag_id) DO UPDATE SET voided_at = NULL, position = EXCLUDED.position`,
		uid, evs, lines, tags, positions)
	return err
}

// flattenTags 把每筆支出的標籤展開成平行陣列（事件、明細、標籤、在該筆中的順序，從 0 起）。
func flattenTags(sets []lineTags) (evs, lines, tags []uuid.UUID, ord []int) {
	for _, s := range sets {
		for j, tag := range s.tags {
			evs, lines, tags, ord = append(evs, s.eventID), append(lines, s.lineID), append(tags, tag), append(ord, j)
		}
	}
	return evs, lines, tags, ord
}

// removeTags 只作廢指定的標籤（一次更新），其他標籤與順序不動。
func removeTags(ctx context.Context, tx pgx.Tx, sets []lineTags) error {
	if len(sets) == 0 {
		return nil
	}
	_, lines, tags, _ := flattenTags(sets)
	_, err := tx.Exec(ctx,
		`UPDATE finance.expense_line_tags t SET voided_at = now()
		 FROM unnest($1::uuid[], $2::uuid[]) AS k(line, tag)
		 WHERE t.expense_line_id = k.line AND t.tag_id = k.tag AND t.voided_at IS NULL`, lines, tags)
	return err
}

// addTags 只加上指定的標籤（一次寫入），依序排在該筆目前標籤之後；曾被作廢的同一標籤重新啟用。
// 呼叫端保證加上的標籤目前不在該筆支出上，既有標籤的列與順序不動。
func addTags(ctx context.Context, tx pgx.Tx, uid uuid.UUID, sets []lineTags) error {
	if len(sets) == 0 {
		return nil
	}
	evs, lines, tags, ord := flattenTags(sets)
	_, err := tx.Exec(ctx,
		`INSERT INTO finance.expense_line_tags (user_id, event_id, expense_line_id, tag_id, position)
		 SELECT $1, k.ev, k.line, k.tag, coalesce(m.top, -1) + 1 + k.ord
		 FROM unnest($2::uuid[], $3::uuid[], $4::uuid[], $5::int[]) AS k(ev, line, tag, ord)
		 LEFT JOIN LATERAL (SELECT max(position) AS top FROM finance.expense_line_tags t
		                    WHERE t.expense_line_id = k.line AND t.voided_at IS NULL) m ON true
		 ON CONFLICT (expense_line_id, tag_id) DO UPDATE SET voided_at = NULL, position = EXCLUDED.position`,
		uid, evs, lines, tags, ord)
	return err
}

// recordChange 是一筆修改紀錄的目標與前後內容。
type recordChange struct {
	targetID      uuid.UUID
	before, after map[string]any
}

// insertRecordChanges 一次寫入多筆修改紀錄（core.record_changes）；修改提案與批次修改共用。
func insertRecordChanges(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, table string, cs []recordChange) error {
	if len(cs) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(cs))
	befores, afters := make([]string, len(cs)), make([]string, len(cs))
	for i, c := range cs {
		b, err := json.Marshal(c.before)
		if err != nil {
			return err
		}
		a, err := json.Marshal(c.after)
		if err != nil {
			return err
		}
		ids[i], befores[i], afters[i] = c.targetID, string(b), string(a)
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO core.record_changes (user_id, event_id, target_table, target_id, before, after)
		 SELECT $1, $2, $3, k.id, k.b, k.a FROM unnest($4::uuid[], $5::text[]::jsonb[], $6::text[]::jsonb[]) AS k(id, b, a)`,
		uid, eventID, table, ids, befores, afters)
	return err
}

// insertAmendments 寫入草稿的修改項目。
func insertAmendments(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, list []AmendmentInput) error {
	for i, a := range list {
		set := a.Set
		if set == nil {
			set = map[string]json.RawMessage{}
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO finance.amendments (user_id, event_id, position, target, target_id, action, set_fields)
			 VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			uid, eventID, i, a.Target, a.TargetID, a.Action, set); err != nil {
			return err
		}
	}
	return nil
}

// attachBefore 為已確認修改提案的每一項附上修改紀錄中的修改前內容（before）；
// 轉帳另附轉出、轉入帳戶（帳戶不可修改，讀目前的值即可）。找不到修改紀錄時不附。
func attachBefore(ctx context.Context, tx pgx.Tx, eventID uuid.UUID, list []AmendmentInput) error {
	for i := range list {
		var raw []byte
		err := tx.QueryRow(ctx,
			`SELECT before FROM core.record_changes WHERE event_id=$1 AND target_id=$2 ORDER BY changed_at, id LIMIT 1`,
			eventID, list[i].TargetID).Scan(&raw)
		if errors.Is(err, pgx.ErrNoRows) || raw == nil {
			continue
		}
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &list[i].Before); err != nil {
			return err
		}
		if list[i].Target == "transfer" {
			var from, to uuid.UUID
			err := tx.QueryRow(ctx, `SELECT from_account_id, to_account_id FROM finance.transfers WHERE id=$1`, list[i].TargetID).Scan(&from, &to)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				list[i].Before["from_account_id"] = from.String()
				list[i].Before["to_account_id"] = to.String()
			}
		}
		if err := attachDisplayBefore(ctx, tx, list[i]); err != nil {
			return err
		}
	}
	return nil
}

// attachDisplayBefore 為已確認的餘額、交易、預算異動補上僅供顯示的欄位（帳戶、代號、類型），
// 與草稿的 current 一致；這些欄位不屬於修改紀錄，找不到資料時不附。
func attachDisplayBefore(ctx context.Context, tx pgx.Tx, a AmendmentInput) error {
	var err error
	switch a.Target {
	case "balance_snapshot":
		var acct uuid.UUID
		if err = tx.QueryRow(ctx, `SELECT account_id FROM finance.balance_snapshots WHERE id=$1`, a.TargetID).Scan(&acct); err == nil {
			a.Before["account_id"] = acct.String()
		}
	case "investment_trade":
		var acct uuid.UUID
		var symbol string
		if err = tx.QueryRow(ctx, `SELECT t.account_id, i.symbol FROM finance.investment_trades t
			JOIN finance.instruments i ON i.id = t.instrument_id WHERE t.id=$1`, a.TargetID).Scan(&acct, &symbol); err == nil {
			a.Before["account_id"] = acct.String()
			a.Before["symbol"] = symbol
		}
	case "budget_entry":
		var kind string
		if err = tx.QueryRow(ctx, `SELECT kind FROM finance.budget_entries WHERE id=$1`, a.TargetID).Scan(&kind); err == nil {
			a.Before["kind"] = kind
		}
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	// 原明細所屬事件的日期，僅供顯示，輸入時忽略、不進修改紀錄；找不到時不附。
	var on string
	err = tx.QueryRow(ctx, `SELECT to_char(e.occurred_on, 'YYYY-MM-DD') FROM `+amendTargets[a.Target].table+` t
		JOIN core.events e ON e.id = t.event_id WHERE t.id=$1`, a.TargetID).Scan(&on)
	if err == nil {
		a.Before["occurred_on"] = on
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

// readAmendments 讀回事件的修改項目（依輸入順序）。草稿時為每一項附上目標目前的白名單欄位值（current），
// 讓使用者在確認前看到修改前、後的內容；確認後目標已是修改後的值，改附修改紀錄中的修改前內容（before）。
// 找不到目標（例如已不可見）時都不附。
func readAmendments(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) ([]AmendmentInput, error) {
	list, err := collect(ctx, tx,
		`SELECT target, target_id, action, set_fields FROM finance.amendments WHERE event_id=$1 ORDER BY position, id`, eventID,
		func(r pgx.Rows) (AmendmentInput, error) {
			var x AmendmentInput
			err := r.Scan(&x.Target, &x.TargetID, &x.Action, &x.Set)
			if x.Set == nil {
				x.Set = map[string]json.RawMessage{}
			}
			return x, err
		})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return list, nil
	}
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM core.events WHERE id=$1`, eventID).Scan(&status); err != nil {
		return nil, err
	}
	if status != "draft" {
		return list, attachBefore(ctx, tx, eventID, list)
	}
	for i := range list {
		row, found, err := loadTarget(ctx, tx, list[i].Target, list[i].TargetID)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		if list[i].Current, err = snapshot(list[i].Target, row); err != nil {
			return nil, err
		}
		// 原明細所屬事件的日期，僅供顯示，輸入時忽略、不進修改紀錄。
		list[i].Current["occurred_on"] = row.occurredOn
		if list[i].Target == "transfer" {
			// 轉出、轉入金額的幣別由帳戶決定；帳戶不可修改，只供顯示。
			t := row.lines.Transfers[0]
			list[i].Current["from_account_id"] = t.FromAccountID
			list[i].Current["to_account_id"] = t.ToAccountID
		}
		// 以下同為僅供顯示的欄位（帳戶決定幣別、代號與類型用來辨識項目），輸入時忽略，也不進修改紀錄。
		switch list[i].Target {
		case "balance_snapshot":
			list[i].Current["account_id"] = row.lines.Balances[0].AccountID
		case "investment_trade":
			t := row.lines.Trades[0]
			list[i].Current["account_id"] = t.AccountID
			var symbol string
			err := tx.QueryRow(ctx, `SELECT symbol FROM finance.instruments WHERE id=$1`, t.InstrumentID).Scan(&symbol)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
			if err == nil {
				list[i].Current["symbol"] = symbol
			}
		case "budget_entry":
			list[i].Current["kind"] = row.kind
		}
	}
	return list, nil
}

// checkKind 檢查事件類型與明細的搭配：amendment 事件只能有修改項目（確認時至少一項）；
// 其他事件不能有修改項目。
func checkKind(kind string, l Lines, confirming bool) error {
	// 快照修正屬於分析層、設定變更只改設定、飲食事件屬於飲食模組，都不可夾帶任何財務明細。
	if label, ok := map[string]string{
		"snapshot_revision": "快照修正", "settings_change": "設定變更", "meal": "飲食紀錄", "meal_amendment": "飲食修改提案",
	}[kind]; ok {
		for _, x := range []struct {
			field string
			n     int
		}{
			{"expenses", len(l.Expenses)}, {"incomes", len(l.Incomes)}, {"budget_entries", len(l.BudgetEntries)},
			{"transfers", len(l.Transfers)}, {"balances", len(l.Balances)}, {"trades", len(l.Trades)},
			{"amendments", len(l.Amendments)},
		} {
			if x.n > 0 {
				return apperr.Invalid(x.field, label+"不可包含財務明細")
			}
		}
		return nil
	}
	if kind != "amendment" {
		if len(l.Amendments) > 0 {
			return apperr.Invalid("amendments", "只有修改提案（kind=amendment）可以包含修改項目")
		}
		return nil
	}
	for _, x := range []struct {
		field string
		n     int
	}{
		{"expenses", len(l.Expenses)}, {"incomes", len(l.Incomes)}, {"budget_entries", len(l.BudgetEntries)},
		{"transfers", len(l.Transfers)}, {"balances", len(l.Balances)}, {"trades", len(l.Trades)},
	} {
		if x.n > 0 {
			return apperr.Invalid(x.field, "修改提案只能包含修改項目，不可新增明細")
		}
	}
	if confirming && len(l.Amendments) == 0 {
		return apperr.Invalid("amendments", "修改提案至少要有一項修改")
	}
	return nil
}
