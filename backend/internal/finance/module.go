package finance

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/finance/accounts"
	"keel/internal/finance/budgetrules"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
)

// ModuleName 是事件 payload 中財務明細的 key。
const ModuleName = "finance"

// Module 把財務明細掛進事件生命週期。
type Module struct{}

var (
	_ events.Module          = Module{}
	_ events.DraftSummarizer = Module{}
	_ events.ManualScoper    = Module{}
)

func (Module) Name() string { return ModuleName }

// CheckManual 檢查手動新增的財務內容範圍：general 一次只能新增一種、一筆明細（預算移動為兩筆），
// 餘額只能是「一筆支出 + 一筆扣款」、「一筆轉移 + 轉出與轉入各一筆扣款」或「單筆餘額快照」，不支援修改提案；
// meal 的內容交給 WriteDraft 的既有規則。
func (Module) CheckManual(ctx context.Context, tx pgx.Tx, kind, occurredOn string, payload json.RawMessage) error {
	if kind != "general" {
		return nil
	}
	if len(payload) == 0 || string(payload) == "null" {
		return apperr.Invalid("payload", "請提供財務內容")
	}
	l, err := DecodeLines(payload)
	if err != nil {
		return err
	}
	if len(l.Amendments) > 0 {
		return apperr.Invalid("payload", "手動新增不支援修改提案")
	}
	if len(l.Transfers) > 0 {
		return checkManualTransfer(l)
	}
	if len(l.Balances) > 0 {
		if len(l.Expenses) > 0 {
			return checkManualDeduction(l)
		}
		return checkManualBalance(ctx, tx, l, occurredOn)
	}
	kinds := 0
	for _, n := range []int{len(l.Expenses), len(l.Incomes), len(l.BudgetEntries), len(l.Trades)} {
		if n > 0 {
			kinds++
		}
	}
	if kinds == 0 {
		return apperr.Invalid("payload", "請提供財務內容")
	}
	if kinds != 1 {
		return apperr.Invalid("payload", "手動新增一次只能新增一種明細")
	}
	one := apperr.Invalid("payload", "手動新增一次只能新增一筆")
	if len(l.Expenses) > 1 || len(l.Incomes) > 1 || len(l.Trades) > 1 {
		return one
	}
	if n := len(l.BudgetEntries); n > 0 {
		moves := 0
		for _, e := range l.BudgetEntries {
			if e.Kind == "move" {
				moves++
			}
		}
		if !(n == 1 && moves == 0) && !(n == 2 && moves == 2) {
			return one
		}
	}
	return nil
}

// checkManualBalance 檢查手動更新餘額：恰好一筆餘額快照（amount 或 delta）、沒有其他明細，日期必須是今天（台北時間），
// 且帳戶為啟用中、不是持股模式的證券帳戶（一般快照的既有驗證不擋已關閉帳戶，所以在此檢查）。帳戶不存在、delta 的帳戶種類、金額正負號與確認後為負數由驗證與確認負責。
func checkManualBalance(ctx context.Context, tx pgx.Tx, l Lines, occurredOn string) error {
	if len(l.Balances) != 1 || len(l.Incomes) > 0 || len(l.BudgetEntries) > 0 || len(l.Trades) > 0 {
		return apperr.Invalid("payload", "手動更新餘額只能有一筆餘額，不能搭配其他明細")
	}
	if occurredOn != clock.TodayTaipei(time.Now()) {
		return apperr.Invalid("occurred_on", "手動更新餘額的日期必須是今天")
	}
	id := l.Balances[0].AccountID
	accts, err := loadAccounts(ctx, tx, []uuid.UUID{id})
	if err != nil {
		return err
	}
	a, ok := accts[id]
	if !ok {
		return nil
	}
	if a.status != "active" {
		return apperr.Invalid("balances[0].account_id", "帳戶已關閉")
	}
	if a.typ == string(accounts.TypeBrokerage) && a.basketMode != nil && *a.basketMode == accounts.BasketHoldings {
		return apperr.Invalid("balances[0].account_id", "持股模式的證券帳戶不能更新餘額")
	}
	return nil
}

// checkManualDeduction 檢查手動新增的支出加扣款：只允許一筆支出搭配一筆扣款快照，
// 且扣款增減必須等於支出金額的相反數（退款為正數）。帳戶種類、幣別與餘額由驗證與確認負責。
func checkManualDeduction(l Lines) error {
	bad := apperr.Invalid("payload", "手動新增的餘額只能是一筆支出搭配一筆扣款")
	if len(l.Expenses) != 1 || len(l.Balances) != 1 || len(l.Incomes) > 0 || len(l.BudgetEntries) > 0 || len(l.Trades) > 0 {
		return bad
	}
	b := l.Balances[0]
	if b.Delta == nil {
		return apperr.Invalid("balances[0].delta", "手動新增的餘額只能是扣款（增減）")
	}
	if !b.Delta.Equal(l.Expenses[0].Amount.Neg()) {
		return apperr.Invalid("balances[0].delta", "扣款金額必須等於支出金額")
	}
	return nil
}

// checkManualTransfer 檢查手動新增的轉移：只允許一筆轉移搭配轉出與轉入帳戶各一筆扣款快照（順序不限），
// 轉出扣款為 −amount_from、轉入為 +amount_to，且兩邊金額相同。帳戶種類、幣別與餘額由驗證與確認負責。
func checkManualTransfer(l Lines) error {
	bad := apperr.Invalid("payload", "手動新增的轉移必須搭配轉出與轉入帳戶的扣款")
	if len(l.Transfers) != 1 || len(l.Balances) != 2 ||
		len(l.Expenses) > 0 || len(l.Incomes) > 0 || len(l.BudgetEntries) > 0 || len(l.Trades) > 0 {
		return bad
	}
	t := l.Transfers[0]
	if !t.AmountFrom.Equal(t.AmountTo) {
		return bad
	}
	matches := func(b BalanceInput, acct uuid.UUID, want decimal.Decimal) bool {
		return b.Delta != nil && b.AccountID == acct && b.Delta.Equal(want)
	}
	b0, b1 := l.Balances[0], l.Balances[1]
	from, to := t.AmountFrom.Neg(), t.AmountTo
	if (matches(b0, t.FromAccountID, from) && matches(b1, t.ToAccountID, to)) ||
		(matches(b1, t.FromAccountID, from) && matches(b0, t.ToAccountID, to)) {
		return nil
	}
	return bad
}

// WriteDraft 驗證明細後整份替換該草稿的明細。amendment 事件只能有修改項目，其他事件不能有；
// batch_edit 事件的內容是批次修改（見 writeBatchDraft）。
func (Module) WriteDraft(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, kind string, payload json.RawMessage) error {
	if kind == BatchKind {
		return writeBatchDraft(ctx, tx, uid, eventID, payload)
	}
	l, err := DecodeLines(payload)
	if err != nil {
		return err
	}
	if err := checkKind(kind, l, false); err != nil {
		return err
	}
	for i := range l.Balances {
		clearBalanceReadOnly(&l.Balances[i])
	}
	// 草稿目前引用的分類與帳戶：已封存或已關閉也可以保留，只擋新引用。
	cur, err := readLines(ctx, tx, eventID)
	if err != nil {
		return err
	}
	existing := cur.refIDs()
	if err := l.resolveInstruments(ctx, tx, uid, existing); err != nil {
		return err
	}
	if err := l.fillCurrencies(ctx, tx); err != nil {
		return err
	}
	if err := l.Validate(ctx, tx, uid, existing); err != nil {
		return err
	}
	var occurredOn string
	if len(l.Expenses) > 0 || len(l.Balances) > 0 {
		if err := tx.QueryRow(ctx, `SELECT to_char(occurred_on, 'YYYY-MM-DD') FROM core.events WHERE id=$1`, eventID).Scan(&occurredOn); err != nil {
			return err
		}
		if err := checkSnapshotDate(l.Balances, occurredOn); err != nil {
			return err
		}
	}
	if len(l.Expenses) > 0 {
		for i, e := range l.Expenses {
			if err := checkExpenseBudgetCurrency(ctx, tx, e, occurredOn, fmt.Sprintf("expenses[%d].currency", i)); err != nil {
				return err
			}
		}
	}
	if err := deleteDraftLines(ctx, tx, eventID); err != nil {
		return err
	}
	return l.insert(ctx, tx, uid, eventID)
}

// ReadDraft 回傳事件目前的明細（一律包含所有陣列，空的為 []）；批次修改事件回傳變更與每一列（見 readBatch）。
func (Module) ReadDraft(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (json.RawMessage, error) {
	p, status, isBatch, err := storedBatch(ctx, tx, eventID)
	if err != nil {
		return nil, err
	}
	if isBatch {
		return readBatch(ctx, tx, eventID, p, status)
	}
	l, err := readLines(ctx, tx, eventID)
	if err != nil {
		return nil, err
	}
	if err := fillBalancePreview(ctx, tx, eventID, l.Balances); err != nil {
		return nil, err
	}
	return json.Marshal(l)
}

// DraftExpenseTotals 回傳所有草稿事件中未作廢支出明細依幣別分列的有號合計（退款為負），不做換算。
func (Module) DraftExpenseTotals(ctx context.Context, tx pgx.Tx) ([]events.CurrencyAmount, error) {
	rows, err := tx.Query(ctx, `SELECT l.currency, sum(l.amount) FROM finance.expense_lines l
		JOIN core.events e ON e.id = l.event_id
		WHERE e.status = 'draft' AND l.voided_at IS NULL
		GROUP BY l.currency`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (events.CurrencyAmount, error) {
		var ca events.CurrencyAmount
		err := r.Scan(&ca.Currency, &ca.Amount)
		return ca, err
	})
}

// Validate 在確認前重新驗證明細（草稿本身引用的分類與帳戶即使已封存或已關閉也不擋），並核對加總：
// 薪資事件的預算分配合計必須等於收入合計；任何事件的預算移轉合計必須為 0。
// 投資交易加上已入帳交易後，持股在任何日期都不得為負。
// 修改提案則鎖住目標列後重新驗證（目標已被其他修改作廢時回 conflict）；批次修改只重新檢查變更。
func (Module) Validate(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ev events.Event) error {
	if ev.Kind == BatchKind {
		// 批次修改以存下的內容重新檢查變更（目標分類或標籤已封存時整批不套用）；逐列檢查在 OnConfirm 鎖住明細後進行。
		p, _, found, err := storedBatch(ctx, tx, ev.ID)
		if err != nil {
			return err
		}
		if !found {
			return apperr.Invalid("payload.finance", "請提供批次修改內容")
		}
		return checkBatchPayload(ctx, tx, p)
	}
	l, err := DecodeLines(ev.Payload[ModuleName])
	if err != nil {
		return err
	}
	if err := checkKind(ev.Kind, l, true); err != nil {
		return err
	}
	for i := range l.Balances {
		clearBalanceReadOnly(&l.Balances[i])
	}
	if err := checkSnapshotDate(l.Balances, ev.OccurredOn); err != nil {
		return err
	}
	if err := l.validateLines(ctx, tx, allFields, l.refIDs()); err != nil {
		return err
	}
	if err := validateAmendments(ctx, tx, l.Amendments, true); err != nil {
		return err
	}
	if err := checkTradeHoldings(ctx, tx, l.Trades, ev.OccurredOn); err != nil {
		return err
	}
	budgetCur, err := budgetCurrencies(ctx, tx, l.BudgetEntries)
	if err != nil {
		return err
	}
	income, allocated, moved := map[string]decimal.Decimal{}, map[string]decimal.Decimal{}, map[string]decimal.Decimal{}
	signs := map[string][2]bool{}
	for _, in := range l.Incomes {
		income[in.Currency] = income[in.Currency].Add(in.Amount)
	}
	for _, b := range l.BudgetEntries {
		cur := budgetCur[b.BudgetID]
		switch b.Kind {
		case "allocation":
			allocated[cur] = allocated[cur].Add(b.Amount)
		case "move":
			moved[cur] = moved[cur].Add(b.Amount)
			sg := signs[cur]
			if b.Amount.IsNegative() {
				sg[0] = true
			} else if b.Amount.IsPositive() {
				sg[1] = true
			}
			signs[cur] = sg
		}
	}
	return checkTotals("budget_entries", ev.Kind, income, allocated, moved, signs)
}

// budgetCurrencies 查出預算異動所指預算的幣別。
func budgetCurrencies(ctx context.Context, tx pgx.Tx, entries []BudgetEntryInput) (map[uuid.UUID]string, error) {
	var ids []uuid.UUID
	for _, b := range entries {
		ids = append(ids, b.BudgetID)
	}
	out := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT id, coalesce(currency, 'TWD') FROM finance.categories WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var cur string
		if err := rows.Scan(&id, &cur); err != nil {
			return nil, err
		}
		out[id] = cur
	}
	return out, rows.Err()
}

// checkTotals 依幣別核對加總規則（各 map 以幣別為鍵；moveSigns[cur] 記錄該幣別有無負、正的移轉）：
//   - 薪資事件：每種幣別的預算分配合計必須等於該幣別的收入合計。
//   - 預算移轉：只涉及一種幣別時合計必須為 0；涉及兩種幣別時，每種幣別必須同號，且一種全為移出、另一種全為移入；
//     涉及三種以上幣別一律拒絕。
//
// 確認新事件時 field 為 budget_entries；修改提案重新核對原事件時為 amendments。
func checkTotals(field, kind string, incomes, allocations, moves map[string]decimal.Decimal, moveSigns map[string][2]bool) error {
	if kind == "salary" {
		for _, cur := range sortedCurrencies(incomes, allocations) {
			if !allocations[cur].Equal(incomes[cur]) {
				return apperr.Invalid(field, fmt.Sprintf("預算分配合計 %s，不等於收入 %s",
					amountWithCurrency(allocations[cur], cur), amountWithCurrency(incomes[cur], cur)))
			}
		}
	}
	curs := sortedCurrencies(moves)
	switch {
	case len(curs) == 1:
		if m := moves[curs[0]]; !m.IsZero() {
			return apperr.Invalid(field, fmt.Sprintf("預算移轉合計應為 0，目前為 %s", amountWithCurrency(m, curs[0])))
		}
	case len(curs) == 2:
		a, b := moveSigns[curs[0]], moveSigns[curs[1]]
		if a[0] && a[1] || b[0] && b[1] || a[0] == b[0] || a[1] == b[1] {
			return apperr.Invalid(field, "跨幣別預算移轉時，每種幣別只能同方向：一種幣別全部移出、另一種幣別全部移入")
		}
	case len(curs) > 2:
		return apperr.Invalid(field, "預算移轉最多只能涉及兩種幣別")
	}
	return nil
}

// sortedCurrencies 回傳各 map 鍵的聯集，依字母排序。
func sortedCurrencies(ms ...map[string]decimal.Decimal) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range ms {
		for c := range m {
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	sort.Strings(out)
	return out
}

// amountWithCurrency 以千分位顯示金額；台幣後綴「元」，其他幣別後綴幣別代號。
func amountWithCurrency(d decimal.Decimal, cur string) string {
	if cur == "TWD" {
		return formatAmount(d) + " 元"
	}
	return formatAmount(d) + " " + cur
}

// OnConfirm 為事件中每一筆未作廢的支出產生預算自動扣款，計算餘額快照的扣款結果與原本餘額，
// 再依序套用修改提案的修改項目；批次修改事件改為套用勾選的列（見 applyBatch）。
func (Module) OnConfirm(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ev events.Event) error {
	if ev.Kind == BatchKind {
		p, _, _, err := storedBatch(ctx, tx, ev.ID)
		if err != nil {
			return err
		}
		return applyBatch(ctx, tx, uid, ev.ID, p)
	}
	rows, err := tx.Query(ctx,
		`SELECT id FROM finance.expense_lines WHERE event_id=$1 AND voided_at IS NULL ORDER BY position, id`, ev.ID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	ts := make([]deductionTarget, len(ids))
	for i, id := range ids {
		ts[i] = deductionTarget{id, ev.OccurredOn}
	}
	if err := applyAutoDeductions(ctx, tx, uid, ts); err != nil {
		return err
	}
	if err := confirmBalances(ctx, tx, ev); err != nil {
		return err
	}
	l, err := DecodeLines(ev.Payload[ModuleName])
	if err != nil {
		return err
	}
	return applyAmendments(ctx, tx, uid, ev.ID, l.Amendments)
}

// deductionTarget 是要產生自動扣款的支出與決定扣款預算的日期。
type deductionTarget struct {
	lineID     uuid.UUID
	occurredOn string
}

// applyAutoDeductions 為每筆支出產生一筆 auto_deduction，金額為支出的相反數（退款因此把預算加回去）。
// 預算優先用支出的 budget_override_id（rule_id 為 NULL），沒有時依 occurredOn 查預算規則；
// 兩者都沒有就不產生，報表會把這筆支出歸入「未對應預算」。查詢與寫入都是批次，筆數不影響往返次數；
// 幣別依輸入順序檢查，第一筆不符即回錯誤、不寫入任何扣款。tx 必須已設定 app.user_id 為 uid。
// 同一筆支出若已有未作廢的 auto_deduction，資料庫的部分唯一索引會拒絕第二筆。
func applyAutoDeductions(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ts []deductionTarget) error {
	if len(ts) == 0 {
		return nil
	}
	type line struct {
		eventID, categoryID uuid.UUID
		override            *uuid.UUID
		amount              decimal.Decimal
		currency            string
		position            int
	}
	ids := make([]uuid.UUID, len(ts))
	for i, t := range ts {
		ids[i] = t.lineID
	}
	rows, err := tx.Query(ctx,
		`SELECT id, event_id, category_id, budget_override_id, amount, currency, position FROM finance.expense_lines WHERE id = ANY($1)`, ids)
	if err != nil {
		return err
	}
	lines := map[uuid.UUID]line{}
	for rows.Next() {
		var id uuid.UUID
		var l line
		if err := rows.Scan(&id, &l.eventID, &l.categoryID, &l.override, &l.amount, &l.currency, &l.position); err != nil {
			rows.Close()
			return err
		}
		lines[id] = l
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	qs := make([]budgetQuery, len(ts))
	for i, t := range ts {
		l, ok := lines[t.lineID]
		if !ok {
			return fmt.Errorf("expense line %s: %w", t.lineID, pgx.ErrNoRows)
		}
		qs[i] = budgetQuery{l.categoryID, l.override, t.occurredOn}
	}
	budgets, err := expenseBudgets(ctx, tx, qs)
	if err != nil {
		return err
	}
	// 規則可能在草稿建立後才變動，插入前再檢查一次幣別。
	info, err := loadBudgetInfo(ctx, tx, budgets)
	if err != nil {
		return err
	}
	var evs, budgetIDs, lineIDs []uuid.UUID
	var ruleIDs []*uuid.UUID
	var positions []int
	var amounts []decimal.Decimal
	for i, t := range ts {
		b := budgets[i]
		if b.budgetID == nil {
			continue
		}
		l := lines[t.lineID]
		if err := info[*b.budgetID].check(l.currency, fmt.Sprintf("expenses[%d].currency", l.position)); err != nil {
			return err
		}
		evs, positions, budgetIDs = append(evs, l.eventID), append(positions, l.position), append(budgetIDs, *b.budgetID)
		amounts, lineIDs, ruleIDs = append(amounts, l.amount.Neg()), append(lineIDs, t.lineID), append(ruleIDs, b.ruleID)
	}
	if len(lineIDs) == 0 {
		return nil
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO finance.budget_entries (user_id, event_id, position, budget_id, amount, kind, expense_line_id, rule_id)
		 SELECT $1, k.ev, k.pos, k.budget, k.amount, 'auto_deduction', k.line, k.rule
		 FROM unnest($2::uuid[], $3::int[], $4::uuid[], $5::numeric[], $6::uuid[], $7::uuid[]) AS k(ev, pos, budget, amount, line, rule)`,
		uid, evs, positions, budgetIDs, amounts, lineIDs, ruleIDs)
	return err
}

// budgetQuery 是決定一筆支出扣款預算所需的內容。
type budgetQuery struct {
	categoryID uuid.UUID
	override   *uuid.UUID
	on         string
}

// budgetResult 是支出的扣款預算；都沒有時 budgetID 為 nil，預算指定時 ruleID 為 nil。
type budgetResult struct {
	budgetID, ruleID *uuid.UUID
}

// expenseBudgets 依序決定每筆支出的扣款預算：budget_override_id 優先，否則依日期查預算規則（一次查詢）。
func expenseBudgets(ctx context.Context, tx pgx.Tx, qs []budgetQuery) ([]budgetResult, error) {
	out := make([]budgetResult, len(qs))
	var keys []budgetrules.Key
	var at []int
	for i, q := range qs {
		if q.override != nil {
			out[i].budgetID = q.override
			continue
		}
		keys = append(keys, budgetrules.Key{CategoryID: q.categoryID, On: q.on})
		at = append(at, i)
	}
	ms, err := budgetrules.LookupMany(ctx, tx, keys)
	if err != nil {
		return nil, err
	}
	for j, m := range ms {
		if m != nil {
			out[at[j]] = budgetResult{&m.BudgetID, &m.RuleID}
		}
	}
	return out, nil
}

// expenseBudget 決定一筆支出的扣款預算，規則見 expenseBudgets；都沒有時回傳 nil。
func expenseBudget(ctx context.Context, tx pgx.Tx, categoryID uuid.UUID, override *uuid.UUID, occurredOn string) (budgetID, ruleID *uuid.UUID, err error) {
	rs, err := expenseBudgets(ctx, tx, []budgetQuery{{categoryID, override, occurredOn}})
	if err != nil {
		return nil, nil, err
	}
	return rs[0].budgetID, rs[0].ruleID, nil
}

// budgetInfo 是預算的名稱與幣別（未設定幣別為 nil，不限制支出幣別）。
type budgetInfo struct {
	name     string
	currency *string
}

// check 檢查支出幣別與預算的幣別相同，不同時回 field 上的 Invalid。
func (b budgetInfo) check(currency, field string) error {
	if b.currency == nil || *b.currency == currency {
		return nil
	}
	return apperr.Invalid(field, fmt.Sprintf("支出幣別 %s 與預算「%s」的幣別 %s 不同；請指定同幣別的預算，或以預算的幣別記錄",
		currency, b.name, *b.currency))
}

// loadBudgetInfo 一次查出結果中所有預算的名稱與幣別；任一預算查不到時回錯誤（與單筆查詢一致）。
func loadBudgetInfo(ctx context.Context, tx pgx.Tx, rs []budgetResult) (map[uuid.UUID]budgetInfo, error) {
	var ids []uuid.UUID
	for _, r := range rs {
		if r.budgetID != nil {
			ids = append(ids, *r.budgetID)
		}
	}
	out := map[uuid.UUID]budgetInfo{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT id, name, currency FROM finance.categories WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var b budgetInfo
		if err := rows.Scan(&id, &b.name, &b.currency); err != nil {
			return nil, err
		}
		out[id] = b
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			return nil, fmt.Errorf("budget %s: %w", id, pgx.ErrNoRows)
		}
	}
	return out, nil
}

// checkBudgetCurrency 檢查支出幣別與扣款預算的幣別相同，不同時回 field 上的 Invalid。
func checkBudgetCurrency(ctx context.Context, tx pgx.Tx, budgetID uuid.UUID, currency, field string) error {
	info, err := loadBudgetInfo(ctx, tx, []budgetResult{{budgetID: &budgetID}})
	if err != nil {
		return err
	}
	return info[budgetID].check(currency, field)
}

// checkExpenseBudgetCurrency 找出支出的扣款預算（同 applyAutoDeductions 的規則），有預算且幣別不同時回 Invalid；
// 沒有對應預算時不檢查。草稿寫入、確認與修改提案共用。
func checkExpenseBudgetCurrency(ctx context.Context, tx pgx.Tx, e ExpenseInput, occurredOn string, field string) error {
	budgetID, _, err := expenseBudget(ctx, tx, e.CategoryID, e.BudgetOverrideID, occurredOn)
	if err != nil || budgetID == nil {
		return err
	}
	return checkBudgetCurrency(ctx, tx, *budgetID, e.Currency, field)
}

// formatAmount 以千分位顯示金額；整數不顯示小數。例如 58815 → "58,815"、-1234.5 → "-1,234.5"。
func formatAmount(d decimal.Decimal) string {
	intPart, frac, _ := strings.Cut(d.Abs().String(), ".")
	var b strings.Builder
	if d.IsNegative() {
		b.WriteByte('-')
	}
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if frac != "" {
		b.WriteByte('.')
		b.WriteString(frac)
	}
	return b.String()
}
