package finance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/core/events"
	"keel/internal/platform/apperr"
	"keel/internal/platform/jsonx"
	"keel/internal/platform/limits"
)

// 批次修改：一組已入帳支出套用同一組變更（變更種類見 batchOps）。草稿內容存在 finance.batch_edits，
// 只記變更與候選（明細 UUID、是否勾選），不依賴對話代號表。建立、替換與每次讀取時逐筆檢查能否套用；
// 確認時只套用勾選的列，全部成功或全部不套用，欄位更新、標籤、預算扣款與修改紀錄與修改提案共用同一套寫入。

// BatchKind 是批次修改的事件種類。
const BatchKind = "batch_edit"

// BatchPayload 是批次修改草稿的輸入（事件 payload 的 finance）。
type BatchPayload struct {
	Target     string           `json:"target"` // 這次只有 "expense_line"
	Changes    BatchChanges     `json:"changes"`
	Candidates []BatchCandidate `json:"candidates"` // 依清單順序
}

// BatchChanges 是要套用的變更；至少一項，同一標籤不可同時加上與移除。
type BatchChanges struct {
	CategoryID   *uuid.UUID  `json:"category_id,omitempty"`
	AddTagIDs    []uuid.UUID `json:"add_tag_ids,omitempty"`
	RemoveTagIDs []uuid.UUID `json:"remove_tag_ids,omitempty"`
}

// BatchCandidate 是一筆候選明細與是否勾選。
type BatchCandidate struct {
	LineID   uuid.UUID `json:"line_id"`
	Selected bool      `json:"selected"`
}

// BatchRowView 是讀回批次修改時的每一列：明細目前的內容、能否套用與原因（只有草稿檢查）；
// 已確認時勾選的列另附修改前後內容：有變化的列取自確認當下寫入的修改紀錄；
// 沒有實際變化的列不產生修改紀錄，兩者相同、皆為讀取時的目前內容。
type BatchRowView struct {
	LineID     uuid.UUID      `json:"line_id"`
	Selected   bool           `json:"selected"` // 不能套用的列一律為 false
	OccurredOn string         `json:"occurred_on"`
	Merchant   string         `json:"merchant"`
	Item       string         `json:"item"`
	Note       string         `json:"note"`
	Amount     string         `json:"amount"`
	Currency   string         `json:"currency"`
	CategoryID *uuid.UUID     `json:"category_id,omitempty"` // 找不到的明細（已刪除）沒有
	TagIDs     []uuid.UUID    `json:"tag_ids"`
	Applicable bool           `json:"applicable"`
	Reason     string         `json:"reason,omitempty"` // 不能套用的原因
	Before     map[string]any `json:"before,omitempty"`
	After      map[string]any `json:"after,omitempty"`
}

// batchView 是 ReadDraft 回傳的批次修改內容。
type batchView struct {
	Target  string         `json:"target"`
	Changes BatchChanges   `json:"changes"`
	Rows    []BatchRowView `json:"rows"`
}

// ExpenseRow 是一筆支出目前的內容與所屬事件。
type ExpenseRow struct {
	ID, EventID uuid.UUID
	EventStatus string
	OccurredOn  string
	VoidedAt    *time.Time
	Line        ExpenseInput // TagIDs 為未作廢的標籤，依順序
}

// target 轉成修改提案的目標內容，供 snapshot 產生修改紀錄。
func (r ExpenseRow) target() targetRow {
	return targetRow{eventID: r.EventID, eventStatus: r.EventStatus, occurredOn: r.OccurredOn, voidedAt: r.VoidedAt,
		lines: Lines{Expenses: []ExpenseInput{r.Line}}}
}

const (
	reasonDeleted   = "已刪除"
	reasonVoided    = "已作廢"
	reasonNotPosted = "尚未入帳"
)

// loadExpenseRows 一次讀出多筆支出目前的內容（含標籤）；找不到（含他人資料，RLS 擋掉）的不在結果中。
func loadExpenseRows(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]ExpenseRow, error) {
	rows, err := tx.Query(ctx, `SELECT l.id, l.event_id, e.status, to_char(e.occurred_on, 'YYYY-MM-DD'), l.voided_at,
			l.amount, l.currency, l.merchant, l.item, l.note, l.category_id, l.budget_override_id, coalesce(t.tags, '{}')
		FROM finance.expense_lines l
		JOIN core.events e ON e.id = l.event_id
		LEFT JOIN LATERAL (SELECT array_agg(tag_id ORDER BY position, tag_id) AS tags FROM finance.expense_line_tags
			WHERE expense_line_id = l.id AND voided_at IS NULL) t ON true
		WHERE l.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]ExpenseRow{}
	for rows.Next() {
		var r ExpenseRow
		x := &r.Line
		if err := rows.Scan(&r.ID, &r.EventID, &r.EventStatus, &r.OccurredOn, &r.VoidedAt,
			&x.Amount, &x.Currency, &x.Merchant, &x.Item, &x.Note, &x.CategoryID, &x.BudgetOverrideID, &x.TagIDs); err != nil {
			return nil, err
		}
		if x.TagIDs == nil {
			x.TagIDs = []uuid.UUID{}
		}
		out[r.ID] = r
	}
	return out, rows.Err()
}

// batchRow 是一列的檢查結果。
type batchRow struct {
	view   BatchRowView
	row    ExpenseRow
	found  bool
	merged ExpenseInput   // 套用變更後的內容
	set    map[string]any // 實際有變化的欄位
}

// evalBatch 逐列讀出目前內容並檢查能否套用（以批次查詢完成）：明細已刪除、已作廢、未入帳，
// 或套用後違反既有規則（改分類後扣款預算的幣別與明細不同）時不能套用，勾選一律取消。
// lock 時（確認階段）先依 ID 順序鎖住勾選的明細，讓同時確認的修改提案或其他批次修改依序執行。
func evalBatch(ctx context.Context, tx pgx.Tx, p BatchPayload, lock bool) ([]batchRow, error) {
	if lock {
		if err := lockBatchLines(ctx, tx, p); err != nil {
			return nil, err
		}
	}
	ids := make([]uuid.UUID, len(p.Candidates))
	for i, c := range p.Candidates {
		ids[i] = c.LineID
	}
	cur, err := loadExpenseRows(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]batchRow, len(p.Candidates))
	var qs []budgetQuery
	var qAt []int
	for i, c := range p.Candidates {
		r, found := cur[c.LineID]
		b := batchRow{row: r, found: found, view: BatchRowView{LineID: c.LineID, TagIDs: []uuid.UUID{}}}
		if found {
			b.view = rowView(r)
			b.merged, b.set = diffBatchRow(r, p.Changes)
		}
		switch {
		case !found:
			b.view.Reason = reasonDeleted
		case r.VoidedAt != nil:
			b.view.Reason = reasonVoided
		case r.EventStatus != "confirmed":
			b.view.Reason = reasonNotPosted
		default:
			b.view.Applicable = true
			// 與修改提案相同：分類或預算指定有變更時，依新的歸屬檢查扣款預算的幣別。
			if _, ok := b.set["category_id"]; ok {
				qs = append(qs, budgetQuery{b.merged.CategoryID, b.merged.BudgetOverrideID, r.OccurredOn})
				qAt = append(qAt, i)
			}
		}
		out[i] = b
	}
	budgets, err := expenseBudgets(ctx, tx, qs)
	if err != nil {
		return nil, err
	}
	info, err := loadBudgetInfo(ctx, tx, budgets)
	if err != nil {
		return nil, err
	}
	for j, bd := range budgets {
		if bd.budgetID == nil {
			continue
		}
		b := &out[qAt[j]]
		bi := info[*bd.budgetID]
		if bi.currency != nil && *bi.currency != b.merged.Currency {
			b.view.Applicable = false
			b.view.Reason = fmt.Sprintf("預算「%s」的幣別為 %s，與明細幣別 %s 不同", bi.name, *bi.currency, b.merged.Currency)
		}
	}
	for i := range out {
		out[i].view.Selected = p.Candidates[i].Selected && out[i].view.Applicable
	}
	return out, nil
}

// rowView 以明細目前的內容填入一列（能否套用另外判斷）。
func rowView(r ExpenseRow) BatchRowView {
	return BatchRowView{
		LineID: r.ID, OccurredOn: r.OccurredOn, Merchant: r.Line.Merchant, Item: r.Line.Item, Note: r.Line.Note,
		Amount: r.Line.Amount.String(), Currency: r.Line.Currency, CategoryID: &r.Line.CategoryID, TagIDs: r.Line.TagIDs,
	}
}

// checkBatchRows 逐列檢查能否套用並回傳卡片的每一列；atConfirm 時先鎖住勾選的明細（見 evalBatch）。
func checkBatchRows(ctx context.Context, tx pgx.Tx, p BatchPayload, atConfirm bool) ([]BatchRowView, error) {
	rows, err := evalBatch(ctx, tx, p, atConfirm)
	if err != nil {
		return nil, err
	}
	out := make([]BatchRowView, len(rows))
	for i, r := range rows {
		out[i] = r.view
	}
	return out, nil
}

// lockBatchLines 以一次查詢依 ID 順序鎖住勾選的明細（與修改提案 lockTargets 的順序一致）。
func lockBatchLines(ctx context.Context, tx pgx.Tx, p BatchPayload) error {
	var ids []uuid.UUID
	for _, c := range p.Candidates {
		if c.Selected {
			ids = append(ids, c.LineID)
		}
	}
	_, err := tx.Exec(ctx, `SELECT 1 FROM (SELECT id FROM finance.expense_lines WHERE id = ANY($1) ORDER BY id FOR UPDATE) x`, ids)
	return err
}

// decodeBatch 解碼批次修改內容並檢查格式：目標種類、候選筆數上限、重複明細與變更。
func decodeBatch(ctx context.Context, tx pgx.Tx, payload json.RawMessage) (BatchPayload, error) {
	var p BatchPayload
	if t := bytes.TrimSpace(payload); len(t) == 0 || string(t) == "null" {
		return p, apperr.Invalid("payload.finance", "請提供批次修改內容")
	}
	if err := jsonx.DecodeBytes(payload, &p, "payload.finance"); err != nil {
		return p, err
	}
	return p, checkBatchPayload(ctx, tx, p)
}

// checkBatchPayload 檢查批次修改內容（不含逐列能否套用）。
func checkBatchPayload(ctx context.Context, tx pgx.Tx, p BatchPayload) error {
	if p.Target != "expense_line" {
		return apperr.Invalid("target", "批次修改目前只支援支出明細（expense_line）")
	}
	switch n := len(p.Candidates); {
	case n == 0:
		return apperr.Invalid("candidates", "請至少提供一筆明細")
	case n > limits.BatchLines:
		return apperr.Invalid("candidates", fmt.Sprintf("批次修改最多 %s 筆，目前 %s 筆",
			limits.Format(limits.BatchLines), limits.Format(n)))
	}
	seen := make(map[uuid.UUID]bool, len(p.Candidates))
	for i, c := range p.Candidates {
		if seen[c.LineID] {
			return apperr.Invalid(fmt.Sprintf("candidates[%d].line_id", i), "明細重複")
		}
		seen[c.LineID] = true
	}
	return validateBatchChanges(ctx, tx, p.Changes)
}

// writeBatchDraft 寫入批次修改草稿：只接受本人已入帳的支出明細；不能套用的列自動取消勾選。
func writeBatchDraft(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, payload json.RawMessage) error {
	p, err := decodeBatch(ctx, tx, payload)
	if err != nil {
		return err
	}
	rows, err := evalBatch(ctx, tx, p, false)
	if err != nil {
		return err
	}
	for i, r := range rows {
		field := fmt.Sprintf("candidates[%d].line_id", i)
		if !r.found {
			return apperr.Invalid(field, "找不到這筆支出明細")
		}
		if r.row.EventStatus != "confirmed" {
			return apperr.Invalid(field, "只能修改已確認入帳的明細")
		}
		p.Candidates[i].Selected = r.view.Selected
	}
	if err := deleteDraftLines(ctx, tx, eventID); err != nil {
		return err
	}
	changes, err := json.Marshal(p.Changes)
	if err != nil {
		return err
	}
	cands, err := json.Marshal(p.Candidates)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO finance.batch_edits (event_id, user_id, target, changes, candidates) VALUES ($1, $2, $3, $4, $5)`,
		eventID, uid, p.Target, changes, cands)
	return err
}

// storedBatch 讀取事件存下的批次修改內容；不是批次修改時 found 為 false。
func storedBatch(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (p BatchPayload, status string, found bool, err error) {
	var changes, cands []byte
	err = tx.QueryRow(ctx, `SELECT b.target, b.changes, b.candidates, e.status
		FROM finance.batch_edits b JOIN core.events e ON e.id = b.event_id WHERE b.event_id = $1`, eventID).
		Scan(&p.Target, &changes, &cands, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, "", false, nil
	}
	if err != nil {
		return p, "", false, err
	}
	if err := json.Unmarshal(changes, &p.Changes); err != nil {
		return p, "", false, err
	}
	if err := json.Unmarshal(cands, &p.Candidates); err != nil {
		return p, "", false, err
	}
	return p, status, true, nil
}

// readBatch 回傳批次修改的內容；草稿逐列檢查能否套用，已確認則附上修改前後內容。
// 草稿中存為勾選、但已不能套用的列，在確認流程以外的讀取時寫回為不勾選，
// 讓確認因某列不能套用而失敗後，重新讀取（卡片重新載入）即可再確認其餘的列；
// 確認流程中的讀取不寫回，確認只依確認前存下的勾選判斷（全部成功或全部不套用）。
func readBatch(ctx context.Context, tx pgx.Tx, eventID uuid.UUID, p BatchPayload, status string) (json.RawMessage, error) {
	v := batchView{Target: p.Target, Changes: p.Changes}
	var err error
	if status == "draft" {
		if v.Rows, err = checkBatchRows(ctx, tx, p, false); err != nil {
			return nil, err
		}
		if !events.Confirming(ctx) {
			if err := unselectStale(ctx, tx, eventID, p, v.Rows); err != nil {
				return nil, err
			}
		}
		return json.Marshal(v)
	}
	if v.Rows, err = confirmedBatchRows(ctx, tx, eventID, p, status == "confirmed"); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// unselectStale 把存為勾選、但讀取時已不能套用的列寫回為不勾選。只改這些明細的 selected，
// 不以讀到的整份內容覆蓋，所以同時寫回的勾選不會被舊內容蓋掉；草稿已不是草稿時（政策限制）不更新。
func unselectStale(ctx context.Context, tx pgx.Tx, eventID uuid.UUID, p BatchPayload, rows []BatchRowView) error {
	var stale []uuid.UUID
	for i, c := range p.Candidates {
		if c.Selected && !rows[i].Selected {
			stale = append(stale, c.LineID)
		}
	}
	if len(stale) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE finance.batch_edits SET candidates = (
			SELECT jsonb_agg(CASE WHEN (c->>'line_id')::uuid = ANY($2) THEN jsonb_set(c, '{selected}', 'false') ELSE c END ORDER BY o)
			FROM jsonb_array_elements(candidates) WITH ORDINALITY AS t(c, o))
		WHERE event_id = $1`, eventID, stale)
	return err
}

// confirmedBatchRows 以目前內容列出已確認或已捨棄的批次修改（不再檢查能否套用）；withChanges 時
// 勾選的列附上修改紀錄的前後內容，沒有修改紀錄（沒有實際變化）的勾選列前後皆為讀取時的目前內容。
func confirmedBatchRows(ctx context.Context, tx pgx.Tx, eventID uuid.UUID, p BatchPayload, withChanges bool) ([]BatchRowView, error) {
	ids := make([]uuid.UUID, len(p.Candidates))
	for i, c := range p.Candidates {
		ids[i] = c.LineID
	}
	cur, err := loadExpenseRows(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	type change struct{ before, after map[string]any }
	changes := map[uuid.UUID]change{}
	if withChanges {
		rows, err := tx.Query(ctx, `SELECT target_id, before, after FROM core.record_changes WHERE event_id = $1`, eventID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			var c change
			if err := rows.Scan(&id, &c.before, &c.after); err != nil {
				return nil, err
			}
			changes[id] = c
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	out := make([]BatchRowView, len(p.Candidates))
	for i, c := range p.Candidates {
		r, found := cur[c.LineID]
		v := BatchRowView{LineID: c.LineID, TagIDs: []uuid.UUID{}}
		if found {
			v = rowView(r)
		}
		v.Selected = c.Selected
		if withChanges && c.Selected {
			if ch, ok := changes[c.LineID]; ok {
				v.Before, v.After = ch.before, ch.after
			} else if found {
				snap, err := plainSnapshot(r)
				if err != nil {
					return nil, err
				}
				v.Before, v.After = snap, snap
			}
		}
		out[i] = v
	}
	return out, nil
}

// plainSnapshot 回傳與修改紀錄相同格式（JSON 往返後）的目前內容。
func plainSnapshot(r ExpenseRow) (map[string]any, error) {
	s, err := snapshot("expense_line", r.target())
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}

// applyBatch 在確認的交易內套用勾選的列：鎖住並重新檢查每一列，任一列不能套用時回 invalid（candidates[i]），
// 整個交易不寫入；全部可以套用時，以修改提案共用的 writeExpenses 寫入有實際變化的列，
// 並以一次寫入記下每列的修改前後內容（沒有變化的列不產生修改紀錄）。
func applyBatch(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, p BatchPayload) error {
	rows, err := evalBatch(ctx, tx, p, true)
	if err != nil {
		return err
	}
	var ws []expenseWrite
	var befores []recordChange
	selected := 0
	for i, r := range rows {
		if !p.Candidates[i].Selected {
			continue
		}
		selected++
		if !r.view.Applicable {
			return apperr.Invalid(fmt.Sprintf("candidates[%d]", i), r.view.Reason)
		}
		if len(r.set) == 0 {
			continue
		}
		set := r.set
		// 標籤只加上或移除實際有變化的，其他標籤的列與順序不動（不整組取代）。
		cur, next := r.row.Line.TagIDs, r.merged.TagIDs
		ws = append(ws, expenseWrite{
			id: r.row.ID, eventID: r.row.EventID, occurredOn: r.row.OccurredOn, line: r.merged,
			addTags:    slices.DeleteFunc(slices.Clone(next), func(t uuid.UUID) bool { return slices.Contains(cur, t) }),
			removeTags: slices.DeleteFunc(slices.Clone(cur), func(t uuid.UUID) bool { return slices.Contains(next, t) }),
			changed:    func(f string) bool { _, ok := set[f]; return ok },
		})
		before, err := snapshot("expense_line", r.row.target())
		if err != nil {
			return err
		}
		befores = append(befores, recordChange{targetID: r.row.ID, before: before})
	}
	if selected == 0 {
		return apperr.Invalid("candidates", "請至少勾選一筆明細")
	}
	if len(ws) == 0 {
		return nil
	}
	if err := writeExpenses(ctx, tx, uid, ws); err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(ws))
	for i, w := range ws {
		ids[i] = w.id
	}
	after, err := loadExpenseRows(ctx, tx, ids)
	if err != nil {
		return err
	}
	for i := range befores {
		r, ok := after[befores[i].targetID]
		if !ok {
			return fmt.Errorf("batch target %s disappeared", befores[i].targetID)
		}
		if befores[i].after, err = snapshot("expense_line", r.target()); err != nil {
			return err
		}
	}
	return insertRecordChanges(ctx, tx, uid, eventID, amendTargets["expense_line"].table, befores)
}
