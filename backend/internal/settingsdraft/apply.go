package settingsdraft

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/metrics"
	"keel/internal/diet"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
)

// opErr 把服務回傳的錯誤標上 op 位置：invalid 的欄位加上 ops[i]. 前綴（prefix 為欄位前的子路徑，例如 definition）；
// conflict 與 not_found 轉成 ops[i] 的 invalid，讓呼叫端知道是哪一項。其他錯誤原樣回傳。
func opErr(i int, prefix string, err error) error {
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		return err
	}
	switch ae.Code {
	case "invalid":
		field := ae.Field
		if prefix != "" {
			field = strings.TrimSuffix(prefix+"."+field, ".")
		}
		return &apperr.Error{Code: "invalid", Message: ae.Message, Field: opField(i, field), Cause: ae.Cause}
	case "conflict", "not_found":
		return &apperr.Error{Code: "invalid", Message: ae.Message, Field: opField(i, ""), Cause: ae}
	}
	return err
}

type catRow struct {
	kind, name, status string
	mergedInto         *uuid.UUID
}

// activeCategory 鎖住並檢查分類：必須存在（RLS 限定使用者）、未封存、未被合併。
// forUpdate 為 false 時以 FOR SHARE 鎖住，讓它在本交易結束前不被封存或合併。
func activeCategory(ctx context.Context, tx pgx.Tx, field string, id uuid.UUID, forUpdate bool) (catRow, error) {
	q := `SELECT kind, name, status, merged_into FROM finance.categories WHERE id=$1 FOR SHARE`
	if forUpdate {
		q = `SELECT kind, name, status, merged_into FROM finance.categories WHERE id=$1 FOR UPDATE`
	}
	var c catRow
	err := tx.QueryRow(ctx, q, id).Scan(&c.kind, &c.name, &c.status, &c.mergedInto)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, apperr.Invalid(field, "分類不存在")
	}
	if err != nil {
		return c, err
	}
	if c.status != "active" {
		return c, apperr.Invalid(field, "分類「"+c.name+"」已封存")
	}
	if c.mergedInto != nil {
		return c, apperr.Invalid(field, "分類「"+c.name+"」已被合併")
	}
	return c, nil
}

// applier 依序套用 ops，並記下套用前的名稱、指標定義與代稱對應。
type applier struct {
	m    Module
	ctx  context.Context
	tx   pgx.Tx
	uid  uuid.UUID
	refs map[string]uuid.UUID
	// foodRefs 是 food_create 的代稱對應，與分類代稱分開。
	foodRefs map[string]uuid.UUID
	out      Content
}

// name 記下 ID 的名稱；已記過時保留最早（套用前）的值。
func (a *applier) name(id uuid.UUID, name string) {
	if _, ok := a.out.Names[id.String()]; !ok {
		a.out.Names[id.String()] = name
	}
}

// resolve 把分類 ID 欄位（UUID 或 ref:<代稱>）轉成實際 ID。
func (a *applier) resolve(i int, field, v string) (uuid.UUID, error) {
	if name, ok := strings.CutPrefix(v, refPrefix); ok {
		id, ok := a.refs[name]
		if !ok {
			return uuid.Nil, apperr.Invalid(opField(i, field), "代稱 "+name+" 必須是前面 category_create 定義的代稱")
		}
		return id, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return uuid.Nil, apperr.Invalid(opField(i, field), "ID 格式不正確")
	}
	return id, nil
}

// active 解析 ID 欄位並做前置檢查（存在、未封存、未被合併），記下名稱。
func (a *applier) active(i int, field, v string, forUpdate bool) (uuid.UUID, catRow, error) {
	id, err := a.resolve(i, field, v)
	if err != nil {
		return id, catRow{}, err
	}
	c, err := activeCategory(a.ctx, a.tx, opField(i, field), id, forUpdate)
	if err != nil {
		return id, c, err
	}
	a.name(id, c.name)
	return id, c, nil
}

// categoryName 記下分類目前的名稱（不做狀態檢查，交給服務）；看不到時略過。
func (a *applier) categoryName(id uuid.UUID) error {
	var n string
	err := a.tx.QueryRow(a.ctx, `SELECT name FROM finance.categories WHERE id=$1`, id).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	a.name(id, n)
	return nil
}

// definitionRefIDs 收集指標定義內所有項目篩選用到的分類與標籤 ID（顯示名稱用）。
func definitionRefIDs(d metrics.Definition) []uuid.UUID {
	var out []uuid.UUID
	collect := func(ts []metrics.Term) {
		for _, t := range ts {
			out = append(out, t.Filter.CategoryIDs...)
			out = append(out, t.Filter.TagIDs...)
		}
	}
	collect(d.Numerator)
	collect(d.Denominator)
	for _, it := range d.Items {
		collect(it.Terms)
	}
	return out
}

// definitionNames 記下指標定義內分類與標籤目前的名稱；看不到的略過。
func (a *applier) definitionNames(d metrics.Definition) error {
	for _, id := range definitionRefIDs(d) {
		if err := a.categoryName(id); err != nil {
			return err
		}
	}
	return nil
}

// metric 讀取指標定義並記下名稱；找不到回 ops[i].id 的 invalid。
func (a *applier) metric(i int, v string) (metrics.Definition, error) {
	id, err := uuid.Parse(v)
	if err != nil {
		return metrics.Definition{}, apperr.Invalid(opField(i, "id"), "指標 ID 格式不正確")
	}
	d, err := metrics.GetTx(a.ctx, a.tx, id)
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Code == "not_found" {
		return d, apperr.Invalid(opField(i, "id"), "指標定義不存在")
	}
	if err != nil {
		return d, err
	}
	a.name(id, d.Name)
	return d, nil
}

func (a *applier) definition(i int, o Op) (metrics.Definition, error) {
	d, err := parseDefinition(o.Definition)
	if err != nil {
		return d, apperr.Invalid(opField(i, "definition"), "指標定義格式錯誤：只能包含 kind、name、year、numerator、denominator、items")
	}
	return d, nil
}

// foodName 記下食物目前的名稱；看不到時略過。
func (a *applier) foodName(id uuid.UUID) error {
	var n string
	err := a.tx.QueryRow(a.ctx, `SELECT name FROM diet.foods WHERE id=$1`, id).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	a.name(id, n)
	return nil
}

// food 解析 food_update／food_archive 的目標食物 ID，必須存在；記下修改前的名稱。
func (a *applier) food(i int, v string) (uuid.UUID, error) {
	id, err := uuid.Parse(v)
	if err != nil {
		return id, apperr.Invalid(opField(i, "id"), "食物 ID 格式不正確")
	}
	var n string
	err = a.tx.QueryRow(a.ctx, `SELECT name FROM diet.foods WHERE id=$1`, id).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return id, apperr.Invalid(opField(i, "id"), "食物不存在")
	}
	if err != nil {
		return id, err
	}
	a.name(id, n)
	return id, nil
}

// foodInput 把 food JSON 內食材的 ref:<代稱> 換成已建立的食物 ID 後解碼，並記下既有食材的名稱。
func (a *applier) foodInput(i int, raw json.RawMessage) (diet.FoodInput, error) {
	sub, err := substituteFoodRefs(i, raw, func(name string) (string, bool) {
		id, ok := a.foodRefs[name]
		return id.String(), ok
	})
	if err != nil {
		return diet.FoodInput{}, err
	}
	in, err := diet.DecodeFoodInput(sub, opField(i, "food"))
	if err != nil {
		return in, err
	}
	for _, g := range in.Ingredients {
		if err := a.foodName(g.FoodID); err != nil {
			return in, err
		}
	}
	return in, nil
}

func (a *applier) op(i int, o Op) error {
	ctx, tx, uid := a.ctx, a.tx, a.uid
	switch o.Op {
	case "category_create":
		in := categories.CreateInput{Kind: categories.Kind(o.Kind), Name: o.Name}
		if o.ParentID != "" {
			pid, _, err := a.active(i, "parent_id", o.ParentID, false)
			if err != nil {
				return err
			}
			in.ParentID = &pid
		}
		if o.Nature != nil {
			n := categories.Nature(*o.Nature)
			in.Nature = &n
		}
		in.Currency = o.Currency
		c, err := a.m.Categories.CreateTx(ctx, tx, uid, in)
		if err != nil {
			return opErr(i, "", err)
		}
		a.name(c.ID, c.Name)
		if o.Ref != "" {
			a.refs[o.Ref] = c.ID
			a.out.Refs[o.Ref] = c.ID.String()
		}
	case "category_rename":
		id, _, err := a.active(i, "id", o.ID, true)
		if err != nil {
			return err
		}
		if _, err := a.m.Categories.RenameTx(ctx, tx, uid, id, o.Name); err != nil {
			return opErr(i, "", err)
		}
	case "category_merge":
		id, src, err := a.active(i, "id", o.ID, true)
		if err != nil {
			return err
		}
		into, dst, err := a.active(i, "into", o.Into, false)
		if err != nil {
			return err
		}
		if dst.kind != src.kind {
			return apperr.Invalid(opField(i, "into"), "合併目標必須是同一類型")
		}
		if _, err := a.m.Categories.MergeTx(ctx, tx, uid, id, into); err != nil {
			return opErr(i, "", err)
		}
	case "category_archive":
		id, _, err := a.active(i, "id", o.ID, true)
		if err != nil {
			return err
		}
		if _, err := a.m.Categories.ArchiveTx(ctx, tx, uid, id); err != nil {
			return opErr(i, "", err)
		}
	case "budget_rule_create":
		exp, err := a.resolve(i, "expense_category_id", o.ExpenseCategoryID)
		if err != nil {
			return err
		}
		bud, err := a.resolve(i, "budget_id", o.BudgetID)
		if err != nil {
			return err
		}
		for _, id := range []uuid.UUID{exp, bud} {
			if err := a.categoryName(id); err != nil {
				return err
			}
		}
		if _, err := a.m.BudgetRules.CreateTx(ctx, tx, uid, exp, bud, o.EffectiveFrom); err != nil {
			return opErr(i, "", err)
		}
	case "metric_create":
		d, err := a.definition(i, o)
		if err != nil {
			return err
		}
		if err := a.definitionNames(d); err != nil {
			return err
		}
		out, err := metrics.CreateTx(ctx, tx, uid, d)
		if err != nil {
			return opErr(i, "definition", err)
		}
		a.name(out.ID, out.Name)
	case "metric_update":
		cur, err := a.metric(i, o.ID)
		if err != nil {
			return err
		}
		if _, ok := a.out.Metrics[cur.ID.String()]; !ok {
			a.out.Metrics[cur.ID.String()] = cur
		}
		d, err := a.definition(i, o)
		if err != nil {
			return err
		}
		if err := a.definitionNames(d); err != nil {
			return err
		}
		if _, err := metrics.UpdateTx(ctx, tx, uid, cur.ID, d); err != nil {
			return opErr(i, "definition", err)
		}
	case "metric_archive":
		cur, err := a.metric(i, o.ID)
		if err != nil {
			return err
		}
		if _, err := metrics.ArchiveTx(ctx, tx, uid, cur.ID); err != nil {
			return opErr(i, "", err)
		}
	case "nutrient_target_set":
		t := diet.Target{Nutrient: o.Nutrient}
		for _, x := range []struct {
			field string
			v     *string
			dst   **decimal.Decimal
		}{{"min", o.Min, &t.Min}, {"max", o.Max, &t.Max}} {
			if x.v == nil {
				continue
			}
			d, err := decimal.NewFromString(*x.v)
			if err != nil {
				return apperr.Invalid(opField(i, x.field), "請輸入數字")
			}
			*x.dst = &d
		}
		if err := diet.SetTargetTx(ctx, tx, uid, t); err != nil {
			return opErr(i, "", err)
		}
	case "food_create":
		in, err := a.foodInput(i, o.Food)
		if err != nil {
			return err
		}
		id, err := diet.CreateFoodTx(ctx, tx, uid, in)
		if err != nil {
			return opErr(i, "food", err)
		}
		a.name(id, strings.TrimSpace(in.Name))
		if o.Ref != "" {
			a.foodRefs[o.Ref] = id
			a.out.Refs[o.Ref] = id.String()
		}
	case "food_update":
		id, err := a.food(i, o.ID)
		if err != nil {
			return err
		}
		in, err := a.foodInput(i, o.Food)
		if err != nil {
			return err
		}
		if _, err := diet.UpdateFoodTx(ctx, tx, uid, id, in, o.FromLookup); err != nil {
			return opErr(i, "food", err)
		}
	case "food_archive":
		id, err := a.food(i, o.ID)
		if err != nil {
			return err
		}
		if err := diet.ArchiveFoodTx(ctx, tx, uid, id); err != nil {
			return opErr(i, "", err)
		}
	default:
		return apperr.Invalid(opField(i, "op"), "未知的設定變更種類")
	}
	return nil
}

// apply 依序套用 ops，回傳套用紀錄（套用前名稱、代稱對應、修改前的指標定義）；任一項失敗即回錯誤，由呼叫端回滾。
// 有分類變更時先取得使用者的合併鎖，再鎖任何分類列：合併必須如此（見 categories.LockMerges），
// 改名、封存也一併序列化，避免與設定頁的並行合併以相反順序互等。
func (m Module) apply(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ops []Op) (Content, error) {
	a := &applier{m: m, ctx: ctx, tx: tx, uid: uid, refs: map[string]uuid.UUID{}, foodRefs: map[string]uuid.UUID{}, out: newContent(ops)}
	for _, o := range ops {
		if strings.HasPrefix(o.Op, "category_") {
			if err := categories.LockMerges(ctx, tx, uid); err != nil {
				return Content{}, err
			}
			break
		}
	}
	for i, o := range ops {
		if err := a.op(i, o); err != nil {
			return Content{}, err
		}
	}
	return a.out, nil
}

// current 依目前資料組出草稿的顯示內容：各 ID 目前的名稱、metric_update 目標目前的定義。
func current(ctx context.Context, tx pgx.Tx, ops []Op) (Content, error) {
	c := newContent(ops)
	var catIDs, metricIDs, updateIDs, foodIDs []uuid.UUID
	for _, o := range ops {
		if isFoodOp(o.Op) {
			if id, err := uuid.Parse(o.ID); err == nil {
				foodIDs = append(foodIDs, id)
			}
			foodIDs = append(foodIDs, ingredientIDs(o.Food)...)
			continue
		}
		if isMetricOp(o.Op) {
			if !emptyJSON(o.Definition) {
				if d, err := parseDefinition(o.Definition); err == nil {
					catIDs = append(catIDs, definitionRefIDs(d)...)
				}
			}
			if id, err := uuid.Parse(o.ID); err == nil {
				metricIDs = append(metricIDs, id)
				if o.Op == "metric_update" {
					updateIDs = append(updateIDs, id)
				}
			}
			continue
		}
		for _, r := range o.categoryRefs() {
			if id, err := uuid.Parse(r.value); err == nil {
				catIDs = append(catIDs, id)
			}
		}
	}
	for _, q := range []struct {
		sql string
		ids []uuid.UUID
	}{
		{`SELECT id, name FROM finance.categories WHERE id = ANY($1)`, catIDs},
		{`SELECT id, name FROM analytics.metric_definitions WHERE id = ANY($1)`, metricIDs},
		{`SELECT id, name FROM diet.foods WHERE id = ANY($1)`, foodIDs},
	} {
		if len(q.ids) == 0 {
			continue
		}
		rows, err := tx.Query(ctx, q.sql, q.ids)
		if err != nil {
			return c, err
		}
		for rows.Next() {
			var id uuid.UUID
			var n string
			if err := rows.Scan(&id, &n); err != nil {
				rows.Close()
				return c, err
			}
			c.Names[id.String()] = n
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return c, err
		}
	}
	for _, id := range updateIDs {
		d, err := metrics.GetTx(ctx, tx, id)
		var ae *apperr.Error
		if errors.As(err, &ae) && ae.Code == "not_found" {
			continue
		}
		if err != nil {
			return c, err
		}
		c.Metrics[id.String()] = d
	}
	return c, nil
}
