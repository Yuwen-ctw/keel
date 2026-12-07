package finance

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/platform/apperr"
	"keel/internal/platform/inputdef"
)

// batchOp 是批次修改註冊表的一項：一種目標（目前只有支出明細）可用的一種變更。
// 驗證、工具說明（Def）、實際變更的判斷（Diff）與卡片文字（Label）都由這裡產生；
// 之後要加其他變更，只需新增一項。
type batchOp struct {
	Name string
	Def  *inputdef.Field // 參數的輸入格式定義，鍵與 BatchChanges 的 JSON 欄位同名
	// Validate 檢查這項變更的參數（沒有指定時不檢查）；錯誤欄位為 changes.<參數>。
	Validate func(ctx context.Context, tx pgx.Tx, c BatchChanges) error
	// Diff 依目前內容計算這項變更實際要改的欄位（鍵為修改提案白名單欄位）；沒有變化時 changed 為 false。
	Diff func(cur ExpenseRow, c BatchChanges) (set map[string]any, changed bool)
	// Label 回傳卡片顯示的文字；沒有指定這項變更時回空字串。
	Label func(names func(uuid.UUID) string, c BatchChanges) string
	// Brief 回傳 AI 歷史草稿清單摘要中的精簡文字（例如「+外食」）；沒有指定這項變更時回空字串。
	Brief func(names func(uuid.UUID) string, c BatchChanges) string
}

var batchOps = []batchOp{
	{
		Name: "category",
		Def: &inputdef.Field{Name: "category_id", Kind: inputdef.KindString, Ref: "c",
			Desc: "改成這個消費類型（支出分類、未封存）；已是這個分類的明細不變"},
		Validate: func(ctx context.Context, tx pgx.Tx, c BatchChanges) error {
			if c.CategoryID == nil {
				return nil
			}
			return checkCategoryIDs(ctx, tx, []uuid.UUID{*c.CategoryID}, "expense", true, func(int) string { return "changes.category_id" })
		},
		Diff: func(cur ExpenseRow, c BatchChanges) (map[string]any, bool) {
			if c.CategoryID == nil || cur.Line.CategoryID == *c.CategoryID {
				return nil, false
			}
			return map[string]any{"category_id": *c.CategoryID}, true
		},
		Label: func(names func(uuid.UUID) string, c BatchChanges) string {
			if c.CategoryID == nil {
				return ""
			}
			return "消費類型 → " + names(*c.CategoryID)
		},
		Brief: func(names func(uuid.UUID) string, c BatchChanges) string {
			if c.CategoryID == nil {
				return ""
			}
			return "消費類型→" + names(*c.CategoryID)
		},
	},
	{
		Name: "add_tags",
		Def: &inputdef.Field{Name: "add_tag_ids", Kind: inputdef.KindArray, Ref: "c",
			Desc: "加上這些標籤（未封存）；已有的略過，其他標籤不動"},
		Validate: func(ctx context.Context, tx pgx.Tx, c BatchChanges) error {
			return checkCategoryIDs(ctx, tx, c.AddTagIDs, "tag", true, elemField("changes.add_tag_ids"))
		},
		Diff: func(cur ExpenseRow, c BatchChanges) (map[string]any, bool) {
			tags := slices.Clone(cur.Line.TagIDs)
			for _, t := range c.AddTagIDs {
				if !slices.Contains(tags, t) {
					tags = append(tags, t)
				}
			}
			if len(tags) == len(cur.Line.TagIDs) {
				return nil, false
			}
			return map[string]any{"tag_ids": tags}, true
		},
		Label: func(names func(uuid.UUID) string, c BatchChanges) string {
			return tagLabel("加上標籤 ", names, c.AddTagIDs)
		},
		Brief: func(names func(uuid.UUID) string, c BatchChanges) string {
			return tagBrief("+", names, c.AddTagIDs)
		},
	},
	{
		Name: "remove_tags",
		Def: &inputdef.Field{Name: "remove_tag_ids", Kind: inputdef.KindArray, Ref: "c",
			Desc: "移除這些標籤；沒有的略過，其他標籤不動"},
		Validate: func(ctx context.Context, tx pgx.Tx, c BatchChanges) error {
			// 已封存的標籤仍可從明細移除。
			return checkCategoryIDs(ctx, tx, c.RemoveTagIDs, "tag", false, elemField("changes.remove_tag_ids"))
		},
		Diff: func(cur ExpenseRow, c BatchChanges) (map[string]any, bool) {
			tags := slices.DeleteFunc(slices.Clone(cur.Line.TagIDs), func(t uuid.UUID) bool { return slices.Contains(c.RemoveTagIDs, t) })
			if len(tags) == len(cur.Line.TagIDs) {
				return nil, false
			}
			return map[string]any{"tag_ids": tags}, true
		},
		Label: func(names func(uuid.UUID) string, c BatchChanges) string {
			return tagLabel("移除標籤 ", names, c.RemoveTagIDs)
		},
		Brief: func(names func(uuid.UUID) string, c BatchChanges) string {
			return tagBrief("-", names, c.RemoveTagIDs)
		},
	},
}

// BatchChangesDef 是批次修改 changes 的輸入格式定義，由註冊表的參數定義組成。
var BatchChangesDef = func() *inputdef.Def {
	d := &inputdef.Def{Name: "batch_changes", Desc: "批次變更"}
	for _, op := range batchOps {
		d.Fields = append(d.Fields, *op.Def)
	}
	return d
}()

func tagLabel(prefix string, names func(uuid.UUID) string, ids []uuid.UUID) string {
	if len(ids) == 0 {
		return ""
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = names(id)
	}
	return prefix + strings.Join(parts, "、")
}

// batchLabel 依註冊表順序組出卡片上的變更文字，例如「消費類型 → 生活/吃 ・ 加上標籤 外食」。
func batchLabel(names func(uuid.UUID) string, c BatchChanges) string {
	var parts []string
	for _, op := range batchOps {
		if s := op.Label(names, c); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ・ ")
}

// elemField 回傳陣列參數第 j 個元素的錯誤欄位，例如 changes.add_tag_ids[0]。
func elemField(field string) func(int) string {
	return func(j int) string { return fmt.Sprintf("%s[%d]", field, j) }
}

// checkCategoryIDs 檢查分類存在、種類正確、沒有重複；activeOnly 時也不可已封存。fieldAt 回傳第 j 個的錯誤欄位。
func checkCategoryIDs(ctx context.Context, tx pgx.Tx, ids []uuid.UUID, kind string, activeOnly bool, fieldAt func(int) string) error {
	cats, err := loadCategories(ctx, tx, ids)
	if err != nil {
		return err
	}
	for j, id := range ids {
		f := fieldAt(j)
		if slices.Contains(ids[:j], id) {
			return apperr.Invalid(f, "重複指定")
		}
		existing := refCounts{}
		if !activeOnly {
			existing[id] = 1 // 不擋已封存
		}
		if err := checkCategory(cats, f, id, kind, existing); err != nil {
			return err
		}
	}
	return nil
}

// validateBatchChanges 檢查 changes：至少一項變更、同一標籤不可同時加上與移除，再依註冊表檢查各項參數。
func validateBatchChanges(ctx context.Context, tx pgx.Tx, c BatchChanges) error {
	if c.CategoryID == nil && len(c.AddTagIDs) == 0 && len(c.RemoveTagIDs) == 0 {
		return apperr.Invalid("changes", "請至少指定一項變更")
	}
	for j, t := range c.RemoveTagIDs {
		if slices.Contains(c.AddTagIDs, t) {
			return apperr.Invalid(fmt.Sprintf("changes.remove_tag_ids[%d]", j), "同一個標籤不可同時加上與移除")
		}
	}
	for _, op := range batchOps {
		if err := op.Validate(ctx, tx, c); err != nil {
			return err
		}
	}
	return nil
}

// diffBatchRow 依註冊表順序計算一列的實際變更，回傳套用後的內容與有變更的欄位。
func diffBatchRow(cur ExpenseRow, c BatchChanges) (ExpenseInput, map[string]any) {
	row := cur
	row.Line.TagIDs = slices.Clone(cur.Line.TagIDs)
	set := map[string]any{}
	for _, op := range batchOps {
		s, changed := op.Diff(row, c)
		if !changed {
			continue
		}
		for k, v := range s {
			set[k] = v
			switch k {
			case "category_id":
				row.Line.CategoryID = v.(uuid.UUID)
			case "tag_ids":
				row.Line.TagIDs = v.([]uuid.UUID)
			default:
				panic("batch op sets unsupported field " + k)
			}
		}
	}
	return row.Line, set
}

// tagBrief 把每個標籤寫成 sign 加名稱，以「、」分隔，例如「+外食、+早餐」。
func tagBrief(sign string, names func(uuid.UUID) string, ids []uuid.UUID) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = sign + names(id)
	}
	return strings.Join(parts, "、")
}

// BatchBrief 是一份批次修改的精簡內容：已選與總筆數（依存下的勾選），以及依註冊表順序的各項變更文字。
type BatchBrief struct {
	Selected, Total int
	Changes         []string
}

// BatchBriefs 讀出多份批次修改的精簡內容（不是批次修改的事件不在結果中）。
// 分類名稱為「上層/子分類」，經 clean 整理後才放進文字（例如整理成單行，供 AI 歷史使用）。
func BatchBriefs(ctx context.Context, tx pgx.Tx, eventIDs []uuid.UUID, clean func(string) string) (map[uuid.UUID]BatchBrief, error) {
	out := map[uuid.UUID]BatchBrief{}
	if len(eventIDs) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT event_id, changes, candidates FROM finance.batch_edits WHERE event_id = ANY($1)`, eventIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type stored struct {
		changes BatchChanges
		cands   []BatchCandidate
	}
	batches := map[uuid.UUID]stored{}
	var catIDs []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		var s stored
		if err := rows.Scan(&id, &s.changes, &s.cands); err != nil {
			return nil, err
		}
		batches[id] = s
		if s.changes.CategoryID != nil {
			catIDs = append(catIDs, *s.changes.CategoryID)
		}
		catIDs = append(append(catIDs, s.changes.AddTagIDs...), s.changes.RemoveTagIDs...)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	names, err := categoryPaths(ctx, tx, catIDs)
	if err != nil {
		return nil, err
	}
	name := func(id uuid.UUID) string { return clean(names[id]) }
	for id, s := range batches {
		b := BatchBrief{Total: len(s.cands)}
		for _, c := range s.cands {
			if c.Selected {
				b.Selected++
			}
		}
		for _, op := range batchOps {
			if t := op.Brief(name, s.changes); t != "" {
				b.Changes = append(b.Changes, t)
			}
		}
		out[id] = b
	}
	return out, nil
}

// categoryPaths 回傳分類的顯示名稱：有上層時為「上層/名稱」。
func categoryPaths(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT c.id, coalesce(p.name || '/', '') || c.name
		FROM finance.categories c LEFT JOIN finance.categories p ON p.id = c.parent_id WHERE c.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}
