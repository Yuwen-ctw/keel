// Package settingsdraft 把設定變更（分類、預算規則、指標定義）掛進事件生命週期：
// AI 提出 settings_change 草稿，使用者確認後在同一個交易內依序套用全部變更。
// 草稿內容存在 core.events.content；確認時改寫為套用紀錄（套用前名稱、代稱對應的實際 ID）。
package settingsdraft

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/metrics"
	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
)

const (
	// ModuleName 是事件 payload 中設定變更的 key。
	ModuleName = "settings"
	// Kind 是設定變更的事件類型。
	Kind = "settings_change"

	maxOps    = 20
	maxRefLen = 50
	refPrefix = "ref:"
)

// Op 是一項設定變更；依 op 種類只能出現特定欄位（見 opSpecs）。
// 分類 ID 欄位（parent_id、分類 op 的 id、into、expense_category_id、budget_id）可寫成 ref:<代稱>，
// 指向同一草稿中較前面的 category_create。
// food_create 的 ref 另成一組代稱：之後 food 內食材的 food_id 可寫成 ref:<代稱>，指向較前面的 food_create。
type Op struct {
	Op                string          `json:"op"`
	Ref               string          `json:"ref,omitempty"`
	Kind              string          `json:"kind,omitempty"`
	Name              string          `json:"name,omitempty"`
	ParentID          string          `json:"parent_id,omitempty"`
	Nature            *string         `json:"nature,omitempty"`
	Currency          *string         `json:"currency,omitempty"`
	ID                string          `json:"id,omitempty"`
	Into              string          `json:"into,omitempty"`
	ExpenseCategoryID string          `json:"expense_category_id,omitempty"`
	BudgetID          string          `json:"budget_id,omitempty"`
	EffectiveFrom     string          `json:"effective_from,omitempty"`
	Definition        json.RawMessage `json:"definition,omitempty"`
	Nutrient          string          `json:"nutrient,omitempty"`
	Min               *string         `json:"min,omitempty"`
	Max               *string         `json:"max,omitempty"`
	Food              json.RawMessage `json:"food,omitempty"`
	FromLookup        bool            `json:"from_lookup,omitempty"`
}

// Content 是 ReadDraft 回傳的內容；草稿時 Names/Metrics 依目前資料計算，已確認時為確認當下寫入的紀錄。
type Content struct {
	Ops     []Op                          `json:"ops"`
	Names   map[string]string             `json:"names"`   // 分類、指標 ID → 名稱；ref 解析後的 ID 也在內
	Refs    map[string]string             `json:"refs"`    // 代稱 → 實際 ID（只在已確認時有值）
	Metrics map[string]metrics.Definition `json:"metrics"` // metric_update 目標的修改前定義
	Applied bool                          `json:"applied"`
}

func newContent(ops []Op) Content {
	return Content{Ops: ops, Names: map[string]string{}, Refs: map[string]string{}, Metrics: map[string]metrics.Definition{}}
}

// Module 把設定變更掛進事件生命週期。
type Module struct {
	Categories  *categories.Service
	BudgetRules *budgetrules.Service
}

var _ events.Module = Module{}

func (Module) Name() string { return ModuleName }

// opSpec 列出一種 op 的必填與選填欄位；其餘欄位不可出現。
type opSpec struct{ required, optional []string }

var opSpecs = map[string]opSpec{
	"category_create":    {required: []string{"kind", "name"}, optional: []string{"ref", "parent_id", "nature", "currency"}},
	"category_rename":    {required: []string{"id", "name"}},
	"category_merge":     {required: []string{"id", "into"}},
	"category_archive":   {required: []string{"id"}},
	"budget_rule_create": {required: []string{"expense_category_id", "budget_id", "effective_from"}},
	"metric_create":      {required: []string{"definition"}},
	"metric_update":      {required: []string{"id", "definition"}},
	"metric_archive":     {required: []string{"id"}},

	"nutrient_target_set": {required: []string{"nutrient"}, optional: []string{"min", "max"}},
	"food_create":         {required: []string{"food"}, optional: []string{"ref"}},
	"food_update":         {required: []string{"id", "food"}, optional: []string{"from_lookup"}},
	"food_archive":        {required: []string{"id"}},
}

// fields 回傳 op 中有值的欄位（op 本身除外），依固定順序。
func (o Op) fields() []string {
	var out []string
	for _, x := range []struct {
		name string
		set  bool
	}{
		{"ref", o.Ref != ""}, {"kind", o.Kind != ""}, {"name", o.Name != ""}, {"parent_id", o.ParentID != ""},
		{"nature", o.Nature != nil}, {"currency", o.Currency != nil}, {"id", o.ID != ""}, {"into", o.Into != ""},
		{"expense_category_id", o.ExpenseCategoryID != ""}, {"budget_id", o.BudgetID != ""},
		{"effective_from", o.EffectiveFrom != ""}, {"definition", !emptyJSON(o.Definition)},
		{"nutrient", o.Nutrient != ""}, {"min", o.Min != nil}, {"max", o.Max != nil},
		{"food", !emptyJSON(o.Food)}, {"from_lookup", o.FromLookup},
	} {
		if x.set {
			out = append(out, x.name)
		}
	}
	return out
}

// categoryRefs 回傳 op 中可以寫成 ref: 的分類 ID 欄位與其值。
func (o Op) categoryRefs() []struct{ field, value string } {
	var out []struct{ field, value string }
	add := func(field, v string) {
		if v != "" {
			out = append(out, struct{ field, value string }{field, v})
		}
	}
	switch o.Op {
	case "category_create":
		add("parent_id", o.ParentID)
	case "category_rename", "category_archive":
		add("id", o.ID)
	case "category_merge":
		add("id", o.ID)
		add("into", o.Into)
	case "budget_rule_create":
		add("expense_category_id", o.ExpenseCategoryID)
		add("budget_id", o.BudgetID)
	}
	return out
}

func isMetricOp(op string) bool { return strings.HasPrefix(op, "metric_") }
func isFoodOp(op string) bool   { return strings.HasPrefix(op, "food_") }

// substituteFoodRefs 把 food JSON 內食材 food_id 的 ref:<代稱> 換成 lookup 回傳的 ID 字串；
// 找不到代稱時回 ops[i].food.ingredients[j].food_id 的 invalid。其餘結構問題原樣留給 DecodeFoodInput 回報。
func substituteFoodRefs(i int, raw json.RawMessage, lookup func(name string) (string, bool)) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	var ings []map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || json.Unmarshal(m["ingredients"], &ings) != nil {
		return raw, nil
	}
	changed := false
	for j, ing := range ings {
		var s string
		if json.Unmarshal(ing["food_id"], &s) != nil {
			continue
		}
		name, ok := strings.CutPrefix(s, refPrefix)
		if !ok {
			continue
		}
		id, ok := lookup(name)
		if !ok {
			return nil, apperr.Invalid(opField(i, fmt.Sprintf("food.ingredients[%d].food_id", j)),
				"代稱 "+name+" 必須是前面 food_create 定義的代稱")
		}
		ing["food_id"], _ = json.Marshal(id)
		changed = true
	}
	if !changed {
		return raw, nil
	}
	m["ingredients"], _ = json.Marshal(ings)
	return json.Marshal(m)
}

// ingredientIDs 盡力讀出 food JSON 內食材的實際 ID（ref 與壞格式略過），顯示名稱用。
func ingredientIDs(raw json.RawMessage) []uuid.UUID {
	var in struct {
		Ingredients []struct {
			FoodID string `json:"food_id"`
		} `json:"ingredients"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	var out []uuid.UUID
	for _, g := range in.Ingredients {
		if id, err := uuid.Parse(g.FoodID); err == nil {
			out = append(out, id)
		}
	}
	return out
}

func emptyJSON(p json.RawMessage) bool {
	t := bytes.TrimSpace(p)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

func opField(i int, field string) string {
	if field == "" {
		return fmt.Sprintf("ops[%d]", i)
	}
	return fmt.Sprintf("ops[%d].%s", i, field)
}

// definitionInput 是指標定義可接受的欄位（與指標服務的定義格式相同，不含 id、status）。
type definitionInput struct {
	Kind        string         `json:"kind"`
	Name        string         `json:"name"`
	Year        *int           `json:"year"`
	Numerator   []metrics.Term `json:"numerator"`
	Denominator []metrics.Term `json:"denominator"`
	Items       []metrics.Item `json:"items"`
}

// parseDefinition 嚴格解碼指標定義；內容驗證交給指標服務。
func parseDefinition(raw json.RawMessage) (metrics.Definition, error) {
	var in definitionInput
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || dec.More() {
		return metrics.Definition{}, errors.New("bad definition")
	}
	return metrics.Definition{Kind: in.Kind, Name: in.Name, Year: in.Year,
		Numerator: in.Numerator, Denominator: in.Denominator, Items: in.Items}, nil
}

// parse 嚴格解碼 payload 並檢查格式：op 種類、必填與不可出現的欄位、ID 格式、代稱規則。
// 不查資料庫；資料相關的檢查在 apply。
func parse(payload json.RawMessage) ([]Op, error) {
	if emptyJSON(payload) {
		return nil, apperr.Invalid("ops", "請提供至少一項設定變更")
	}
	var in struct {
		Ops []json.RawMessage `json:"ops"`
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || dec.More() {
		return nil, apperr.Invalid("payload", "設定變更格式錯誤：只能包含 ops")
	}
	if len(in.Ops) == 0 {
		return nil, apperr.Invalid("ops", "請提供至少一項設定變更")
	}
	if len(in.Ops) > maxOps {
		return nil, apperr.Invalid("ops", fmt.Sprintf("一筆草稿最多 %d 項設定變更，目前 %d 項", maxOps, len(in.Ops)))
	}
	ops := make([]Op, len(in.Ops))
	refs := map[string]bool{}
	foodRefs := map[string]bool{}
	for i, raw := range in.Ops {
		var o Op
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if err := d.Decode(&o); err != nil || d.More() {
			return nil, apperr.Invalid(opField(i, ""), "設定變更格式錯誤（含未知欄位或型別不符）")
		}
		spec, ok := opSpecs[o.Op]
		if !ok {
			return nil, apperr.Invalid(opField(i, "op"), "未知的設定變更種類")
		}
		allowed := map[string]bool{}
		for _, f := range append(append([]string{}, spec.required...), spec.optional...) {
			allowed[f] = true
		}
		present := map[string]bool{}
		for _, f := range o.fields() {
			present[f] = true
			if !allowed[f] {
				return nil, apperr.Invalid(opField(i, ""), fmt.Sprintf("%s 不可包含欄位 %s", o.Op, f))
			}
		}
		for _, f := range spec.required {
			if !present[f] {
				return nil, apperr.Invalid(opField(i, f), f+" 為必填")
			}
		}
		for _, r := range o.categoryRefs() {
			if name, ok := strings.CutPrefix(r.value, refPrefix); ok {
				if !refs[name] {
					return nil, apperr.Invalid(opField(i, r.field), "代稱 "+name+" 必須是前面 category_create 定義的代稱")
				}
			} else if _, err := uuid.Parse(r.value); err != nil {
				return nil, apperr.Invalid(opField(i, r.field), "ID 格式不正確")
			}
		}
		if isMetricOp(o.Op) && o.ID != "" {
			if _, err := uuid.Parse(o.ID); err != nil {
				return nil, apperr.Invalid(opField(i, "id"), "指標 ID 格式不正確（指標不支援代稱）")
			}
		}
		if isFoodOp(o.Op) && o.ID != "" {
			if _, err := uuid.Parse(o.ID); err != nil {
				return nil, apperr.Invalid(opField(i, "id"), "食物 ID 格式不正確")
			}
		}
		if o.Op == "nutrient_target_set" {
			if !slices.Contains(diet.NutrientKeys, o.Nutrient) {
				return nil, apperr.Invalid(opField(i, "nutrient"), "不支援的營養素")
			}
			for _, x := range []struct {
				field string
				v     *string
			}{{"min", o.Min}, {"max", o.Max}} {
				if x.v == nil {
					continue
				}
				if _, err := decimal.NewFromString(*x.v); err != nil {
					return nil, apperr.Invalid(opField(i, x.field), "請輸入數字")
				}
			}
		}
		if !emptyJSON(o.Food) {
			// 以固定的占位 ID 代入代稱後解碼，只驗證格式；實際 ID 在 apply 時才有。
			sub, err := substituteFoodRefs(i, o.Food, func(name string) (string, bool) {
				return uuid.Nil.String(), foodRefs[name]
			})
			if err != nil {
				return nil, err
			}
			if _, err := diet.DecodeFoodInput(sub, opField(i, "food")); err != nil {
				return nil, err
			}
		}
		if o.Ref != "" {
			if strings.TrimSpace(o.Ref) != o.Ref || utf8.RuneCountInString(o.Ref) > maxRefLen {
				return nil, apperr.Invalid(opField(i, "ref"), fmt.Sprintf("代稱不可有前後空白，且不得超過 %d 字", maxRefLen))
			}
			if refs[o.Ref] || foodRefs[o.Ref] {
				return nil, apperr.Invalid(opField(i, "ref"), "代稱 "+o.Ref+" 重複")
			}
			if o.Op == "food_create" {
				foodRefs[o.Ref] = true
			} else {
				refs[o.Ref] = true
			}
		}
		if !emptyJSON(o.Definition) {
			if _, err := parseDefinition(o.Definition); err != nil {
				return nil, apperr.Invalid(opField(i, "definition"),
					"指標定義格式錯誤：只能包含 kind、name、year、numerator、denominator、items")
			}
		}
		ops[i] = o
	}
	return ops, nil
}

// readEvent 讀取事件的種類、狀態與內容；內容為 NULL 時 content 為 nil。
func readEvent(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (kind, status string, content []byte, err error) {
	err = tx.QueryRow(ctx, `SELECT kind, status, content FROM core.events WHERE id=$1`, eventID).Scan(&kind, &status, &content)
	return kind, status, content, err
}

// storedOps 讀取設定變更草稿存下的 ops。
func storedOps(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) ([]Op, error) {
	_, _, raw, err := readEvent(ctx, tx, eventID)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, apperr.Invalid("ops", "設定變更缺少內容")
	}
	var c Content
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	if len(c.Ops) == 0 {
		return nil, apperr.Invalid("ops", "設定變更缺少內容")
	}
	return c.Ops, nil
}

func writeContent(ctx context.Context, tx pgx.Tx, eventID uuid.UUID, c Content) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE core.events SET content=$2 WHERE id=$1`, eventID, b)
	return err
}

// dryRun 在 savepoint 中執行 fn，之後一律回滾到 savepoint。
func dryRun(ctx context.Context, tx pgx.Tx, fn func(pgx.Tx) error) error {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	err = fn(sp)
	if rbErr := sp.Rollback(ctx); err == nil {
		err = rbErr
	}
	return err
}

// WriteDraft 整份替換設定變更：只有 settings_change 事件可以（且必須）帶 ops。
// 格式檢查後在 savepoint 中實際套用一次再回滾，確認以目前資料能全部成功，才寫入 content。
func (m Module) WriteDraft(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, kind string, payload json.RawMessage) error {
	if kind != Kind {
		if !emptyJSON(payload) {
			return apperr.Invalid("payload", "只有設定變更事件可以包含設定變更")
		}
		_, err := tx.Exec(ctx, `UPDATE core.events SET content=NULL WHERE id=$1 AND content IS NOT NULL`, eventID)
		return err
	}
	ops, err := parse(payload)
	if err != nil {
		return err
	}
	if err := dryRun(ctx, tx, func(sp pgx.Tx) error {
		_, err := m.apply(ctx, sp, uid, ops)
		return err
	}); err != nil {
		return err
	}
	return writeContent(ctx, tx, eventID, Content{Ops: ops})
}

// ReadDraft 回傳設定變更的內容；不是設定變更事件時回傳 nil。
// 已確認時回傳確認當下寫入的套用紀錄；其餘依目前資料附上名稱與指標定義。
func (Module) ReadDraft(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (json.RawMessage, error) {
	kind, status, raw, err := readEvent(ctx, tx, eventID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil || kind != Kind || raw == nil {
		return nil, err
	}
	if status == "confirmed" {
		return raw, nil
	}
	var stored Content
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, err
	}
	c, err := current(ctx, tx, stored.Ops)
	if err != nil {
		return nil, err
	}
	return json.Marshal(c)
}

// Validate 在確認前以 savepoint 試套用；資料在草稿建立後變動而無法套用時回錯誤。
func (m Module) Validate(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ev events.Event) error {
	if ev.Kind != Kind {
		return nil
	}
	ops, err := storedOps(ctx, tx, ev.ID)
	if err != nil {
		return err
	}
	return dryRun(ctx, tx, func(sp pgx.Tx) error {
		_, err := m.apply(ctx, sp, uid, ops)
		return err
	})
}

// OnConfirm 在確認的交易內依序套用全部 op，並把套用紀錄寫回 content（此時事件仍是草稿）。
func (m Module) OnConfirm(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ev events.Event) error {
	if ev.Kind != Kind {
		return nil
	}
	ops, err := storedOps(ctx, tx, ev.ID)
	if err != nil {
		return err
	}
	c, err := m.apply(ctx, tx, uid, ops)
	if err != nil {
		return err
	}
	c.Applied = true
	return writeContent(ctx, tx, ev.ID, c)
}
