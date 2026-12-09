package diet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
	"keel/internal/platform/jsonx"
)

// 修改提案：已確認入帳的飲食紀錄不直接修改，而是以 kind=meal_amendment 的事件提出修改項目，
// 確認時才套用，並把每一筆修改的前後內容寫入 core.record_changes。
// 提案列（diet.meal_amendments）的 before 欄位在確認時才寫入，內容為 {"before": 修改前, "after": 修改後} 的快照，草稿期間為空。

// AmendmentInput 是 payload.diet.amendments 的一項：修改或作廢一筆已入帳的飲食紀錄。
type AmendmentInput struct {
	TargetID uuid.UUID                  `json:"target_id"`
	Set      map[string]json.RawMessage `json:"set"`
	Void     bool                       `json:"void"`
}

// amendableFields 是 set 可使用的欄位（白名單）。
var amendableFields = map[string]bool{
	"eaten_at": true, "meal_tag": true, "name": true, "quantity": true, "unit": true, "nutrients": true, "note": true,
	"components": true, "food_id": true,
}

// patch 是解碼並驗證後的 set；指標為 nil 代表沒有指定該欄位。
type patch struct {
	eatenAt    *time.Time
	mealTag    optString
	name       *string
	quantity   *decimal.Decimal
	unit       *string
	nutrients  *Nutrients
	note       optString
	components *[]ComponentInput // 整份取代明細；空陣列表示移除明細（必須同時給 nutrients，或同時指定 food_id）
	foodID     optUUID
}

// optString 區分「沒指定」與「設為 null」。
type optString struct {
	set bool
	v   *string
}

// optUUID 區分「沒指定」與「設為 null」（取消引用食品）。
type optUUID struct {
	set bool
	v   *uuid.UUID
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// parsePatch 驗證 set；field 為錯誤欄位路徑的前綴（例如 amendments[0].set）。
func parsePatch(set map[string]json.RawMessage, field string) (patch, error) {
	var p patch
	for key, raw := range set {
		if !amendableFields[key] {
			return p, apperr.Invalid(field+"."+key, "不支援修改這個欄位")
		}
		f := field + "." + key
		if isNull(raw) && key != "meal_tag" && key != "note" && key != "food_id" {
			return p, apperr.Invalid(f, "這個欄位不可設為 null")
		}
		var err error
		switch key {
		case "eaten_at":
			var s string
			if err = json.Unmarshal(raw, &s); err == nil {
				var t time.Time
				if t, err = time.Parse(time.RFC3339, strings.TrimSpace(s)); err == nil {
					p.eatenAt = &t
				}
			}
			if err != nil {
				return p, apperr.Invalid(f, "用餐時間格式例如 2026-11-26T12:30:00+08:00")
			}
		case "meal_tag":
			p.mealTag.set = true
			if !isNull(raw) {
				var s string
				if err := json.Unmarshal(raw, &s); err != nil || !mealTags[s] {
					return p, apperr.Invalid(f, "餐別必須是 breakfast、lunch、dinner 或 snack")
				}
				p.mealTag.v = &s
			}
		case "name":
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				return p, apperr.Invalid(f, "名稱必須是字串")
			}
			s = strings.TrimSpace(s)
			if n := utf8.RuneCountInString(s); n < 1 || n > 100 {
				return p, apperr.Invalid(f, "名稱需為 1 到 100 字")
			}
			p.name = &s
		case "quantity":
			var d decimal.Decimal
			if err := json.Unmarshal(raw, &d); err != nil || !d.IsPositive() {
				return p, apperr.Invalid(f, "份量必須是大於 0 的數字")
			}
			p.quantity = &d
		case "unit":
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				return p, apperr.Invalid(f, "單位必須是字串")
			}
			s = strings.TrimSpace(s)
			if n := utf8.RuneCountInString(s); n < 1 || n > maxUnitLen {
				return p, apperr.Invalid(f, "單位需為 1 到 20 字")
			}
			p.unit = &s
		case "nutrients":
			n, err := ParseNutrients(raw, f)
			if err != nil {
				return p, err
			}
			p.nutrients = &n
		case "note":
			p.note.set = true
			if !isNull(raw) {
				var s string
				if err := json.Unmarshal(raw, &s); err != nil {
					return p, apperr.Invalid(f, "備註必須是字串")
				}
				s = strings.TrimSpace(s)
				if utf8.RuneCountInString(s) > maxNoteLen {
					return p, apperr.Invalid(f, "備註不得超過 500 字")
				}
				if s != "" {
					p.note.v = &s
				}
			}
		case "food_id":
			p.foodID.set = true
			if !isNull(raw) {
				var id uuid.UUID
				if err := json.Unmarshal(raw, &id); err != nil || id == uuid.Nil {
					return p, apperr.Invalid(f, "食品代號格式不正確")
				}
				p.foodID.v = &id
			}
		case "components":
			var cs []ComponentInput
			if err := jsonx.DecodeBytes(raw, &cs, f); err != nil {
				return p, err
			}
			p.components = &cs
		}
	}
	if p.foodID.v != nil {
		switch {
		case p.nutrients != nil:
			return p, apperr.Invalid(field+".food_id", "引用食品時不可同時指定 nutrients")
		case p.components != nil && len(*p.components) > 0:
			return p, apperr.Invalid(field+".food_id", "引用食品時不可同時指定非空的 components")
		}
	}
	if p.components != nil {
		switch {
		case len(*p.components) > 0 && p.nutrients != nil:
			return p, apperr.Invalid(field+".components", "修改明細時不可同時指定 nutrients")
		case len(*p.components) == 0 && p.nutrients == nil && !p.foodID.set:
			return p, apperr.Invalid(field+".components", msgClearComponents)
		}
	}
	return p, nil
}

// mealRow 是修改目標目前的內容。
type mealRow struct {
	eventStatus string
	eventKind   string
	voidedAt    *time.Time
	eatenAt     time.Time
	mealTag     *string
	name        string
	foodID      *uuid.UUID
	quantity    *decimal.Decimal
	unit        *string
	nutrients   Nutrients
	source      string
	note        *string
	components  []Component // 目前的拆解明細（沒有時為空陣列）
	// replaceComponents 為 true 時，確認時把舊明細標上 replaced_at，再寫入 components。
	replaceComponents bool
}

// loadMealRows 以兩次查詢讀取修改目標與其明細（重新套用可能多達數千項）；找不到（含他人資料，RLS 擋掉）的 id 不在結果中。
// lock 為 true 時依 id 排序鎖定這些紀錄列，固定的鎖定順序避免兩個提案以相反順序鎖同一批紀錄而死結；
// 明細只能經由鎖定的紀錄修改，所以不另外鎖定。
func loadMealRows(ctx context.Context, tx pgx.Tx, ids []uuid.UUID, lock bool) (map[uuid.UUID]mealRow, error) {
	out, err := loadMealEntryRows(ctx, tx, ids, lock)
	if err != nil {
		return nil, err
	}
	comps, err := loadComponents(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	for id, r := range out {
		r.components = componentsOf(comps, id)
		out[id] = r
	}
	return out, nil
}

func loadMealEntryRows(ctx context.Context, tx pgx.Tx, ids []uuid.UUID, lock bool) (map[uuid.UUID]mealRow, error) {
	q := `SELECT m.id, e.status, e.kind, m.voided_at, m.eaten_at, m.meal_tag, m.name, m.food_id, m.quantity, m.unit,
		m.energy, m.protein, m.fat, m.saturated_fat, m.trans_fat, m.carbohydrate, m.sugar, m.sodium, m.fiber,
		m.source, m.note
		FROM diet.meal_entries m JOIN core.events e ON e.id = m.event_id WHERE m.id = ANY($1) ORDER BY m.id`
	if lock {
		q += ` FOR UPDATE OF m`
	}
	rows, err := tx.Query(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[uuid.UUID]mealRow, len(ids))
	for rows.Next() {
		var id uuid.UUID
		var r mealRow
		dst := append([]any{&id, &r.eventStatus, &r.eventKind, &r.voidedAt, &r.eatenAt, &r.mealTag, &r.name, &r.foodID, &r.quantity, &r.unit},
			nutrientDests(&r.nutrients)...)
		dst = append(dst, &r.source, &r.note)
		if err := rows.Scan(dst...); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

// snapshot 是修改紀錄用的內容：白名單欄位（含明細）加上 food_id、source、voided_at（營養素與份量為字串）。
func (r mealRow) snapshot() map[string]any {
	var qty *string
	if r.quantity != nil {
		s := r.quantity.String()
		qty = &s
	}
	return map[string]any{
		"eaten_at": r.eatenAt.In(clock.Taipei()).Format(time.RFC3339), "meal_tag": r.mealTag, "name": r.name,
		"quantity": qty, "unit": r.unit, "nutrients": r.nutrients, "note": r.note,
		"food_id": r.foodID, "source": r.source, "voided_at": r.voidedAt, "components": componentsOrEmpty(r.components),
	}
}

// msgClearComponents 是有明細的紀錄改為直接營養時缺少 nutrients 或空陣列 components 的錯誤訊息。
const msgClearComponents = "有明細的紀錄改為直接營養時必須同時指定 nutrients 與空陣列的 components"

// componentsOrEmpty 讓快照的 components 一律輸出陣列。
func componentsOrEmpty(cs []Component) []Component {
	if cs == nil {
		return []Component{}
	}
	return cs
}

// foodCache 在同一個交易內快取載入的食物（重新套用時數千項修改常引用同一個食物）。
type foodCache map[uuid.UUID]Food

func (c foodCache) load(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Food, error) {
	if f, ok := c[id]; ok {
		return f, nil
	}
	f, err := LoadFoodTx(ctx, tx, id)
	if err == nil {
		c[id] = f
	}
	return f, err
}

// checkTarget 檢查目標可被修改：必須存在、屬於已確認的飲食事件，且未作廢。
func checkTarget(r mealRow, found bool, field string) error {
	if !found || r.eventKind != KindMeal || r.eventStatus != "confirmed" {
		return apperr.Invalid(field+".target_id", "找不到這筆飲食紀錄")
	}
	if r.voidedAt != nil {
		return apperr.Conflict("這筆飲食紀錄已經作廢")
	}
	return nil
}

// msgFoodNotFound 是 set.food_id 指向不存在、他人或已封存的食品時的錯誤訊息。
const msgFoodNotFound = "食品不存在"

// applyPatch 依規則算出修改後的內容：
//  0. set 含 food_id（沒有同時給非空 components）：非空時改為引用該食品，營養依 set 後的份量與單位以目前食品資料庫重算
//     （沒有份量或單位時用食品的基準量與基準單位），source 依食品來源；食品必須可見且使用中，
//     目標原本引用的或 draftRefs 中的食品除外。null 時取消引用，營養保留（或採用同時給的 nutrients），source 設為 user。
//     目標有明細時必須同時給 components: []。
//  1. set 含非空的 components：整份取代明細，營養為各項加總，food_id 設為空、source 設為 breakdown。
//     明細指向的食品必須是使用中、目標原本就引用的，或在 draftRefs 中（已存在的提案草稿本身引用的；建立草稿時為空）。
//     id 對得上目前明細且 food_id、用量、單位都沒變的項目沿用原本的營養快照與來源。
//  2. 否則 set 含 nutrients：直接採用，food_id 設為空、source 設為 user；目標有明細時必須同時給 components: []，明細全部取代為空。
//  3. 否則 quantity 或 unit 有指定且目標有 food_id：以目前食品資料庫重算營養。
//  4. 否則 quantity 有指定、目標沒有 food_id、新舊 quantity 都不為空且 unit 未變：營養依新舊份量等比例換算；
//     有明細時改為各項用量與營養等比例換算，紀錄營養為換算後各項的加總。
func applyPatch(ctx context.Context, tx pgx.Tx, foods foodCache, r mealRow, p patch, field string, draftRefs map[uuid.UUID]bool) (mealRow, error) {
	out := r
	out.replaceComponents = false
	if p.eatenAt != nil {
		out.eatenAt = *p.eatenAt
	}
	if p.mealTag.set {
		out.mealTag = p.mealTag.v
	}
	if p.name != nil {
		out.name = *p.name
	}
	if p.note.set {
		out.note = p.note.v
	}
	if p.quantity != nil {
		q := *p.quantity
		out.quantity = &q
	}
	if p.unit != nil {
		u := *p.unit
		out.unit = &u
	}
	switch {
	case p.foodID.set && !(p.components != nil && len(*p.components) > 0):
		if len(r.components) > 0 {
			if p.components == nil {
				return out, apperr.Invalid(field+".components", msgClearComponents)
			}
			out.components = []Component{}
			out.replaceComponents = true
		}
		if p.foodID.v == nil {
			// 取消引用：營養保留目前值（或採用同時給的 nutrients），來源改為 user。
			if p.nutrients != nil {
				out.nutrients = *p.nutrients
			}
			out.foodID = nil
			out.source = "user"
			break
		}
		f, err := foods.load(ctx, tx, *p.foodID.v)
		var ae *apperr.Error
		if errors.As(err, &ae) && ae.Code == "not_found" {
			return out, apperr.Invalid(field+".food_id", msgFoodNotFound)
		}
		if err != nil {
			return out, err
		}
		// 目標原本引用的食品，以及提案草稿已引用過的食品，即使之後被封存也接受。
		if f.Status != "active" && (r.foodID == nil || *r.foodID != f.ID) && !draftRefs[f.ID] {
			return out, apperr.Invalid(field+".food_id", msgFoodNotFound)
		}
		if out.quantity == nil {
			q := f.BaseAmount
			out.quantity = &q
		}
		if out.unit == nil {
			u := f.BaseUnit
			out.unit = &u
		}
		n, err := NutrientsFor(f, *out.quantity, *out.unit)
		if errors.Is(err, ErrUnknownUnit) {
			return out, apperr.Invalid(field+".unit", "這個食物沒有這個單位")
		}
		if err != nil {
			return out, err
		}
		id := f.ID
		out.foodID, out.nutrients, out.source = &id, n, f.Source
	case p.components != nil && len(*p.components) > 0:
		existing := map[uuid.UUID]bool{}
		for id := range draftRefs {
			existing[id] = true
		}
		if r.foodID != nil {
			existing[*r.foodID] = true
		}
		for _, c := range r.components {
			if c.FoodID != nil {
				existing[*c.FoodID] = true
			}
		}
		rows, total, err := buildComponents(ctx, tx, foods, field+".components", *p.components, componentOpts{existing: existing, keep: r.components})
		if err != nil {
			return out, err
		}
		out.components = make([]Component, len(rows))
		for i, c := range rows {
			out.components[i] = c.component()
		}
		out.replaceComponents = true
		out.nutrients = total
		out.foodID = nil
		out.source = "breakdown"
	case p.nutrients != nil:
		if len(r.components) > 0 {
			if p.components == nil {
				return out, apperr.Invalid(field+".components", msgClearComponents)
			}
			out.components = []Component{}
			out.replaceComponents = true
		}
		out.nutrients = *p.nutrients
		out.foodID = nil
		out.source = "user"
	case (p.quantity != nil || p.unit != nil) && r.foodID != nil:
		if out.quantity == nil || out.unit == nil {
			return out, apperr.Invalid(field+".quantity", "引用食物的紀錄必須有份量與單位")
		}
		f, err := foods.load(ctx, tx, *r.foodID)
		if err != nil {
			return out, err
		}
		n, err := NutrientsFor(f, *out.quantity, *out.unit)
		if errors.Is(err, ErrUnknownUnit) {
			key := ".quantity"
			if p.unit != nil {
				key = ".unit"
			}
			return out, apperr.Invalid(field+key, "這個食物沒有這個單位")
		}
		if err != nil {
			return out, err
		}
		out.nutrients = n
	case p.quantity != nil && r.foodID == nil && r.quantity != nil &&
		(p.unit == nil || r.unit != nil && *p.unit == *r.unit):
		if len(r.components) == 0 {
			out.nutrients = r.nutrients.ScaleRatio(*p.quantity, *r.quantity)
			break
		}
		if p.quantity.Equal(*r.quantity) {
			break // 份量未變：明細維持原樣，不重寫
		}
		cs, total, err := scaleComponents(r.components, *p.quantity, *r.quantity, field)
		if err != nil {
			return out, err
		}
		out.components, out.nutrients, out.replaceComponents = cs, total, true
	}
	return out, nil
}

// scaleComponents 把每項明細的用量與營養乘上 num ÷ den（先乘後除，四捨五入到小數 4 位），回傳新明細與換算後各項的加總。
// 換算後的明細保留原 id（預覽中仍對應同一項）；確認寫入時才換成新 id，舊列標上 replaced_at 保留。
func scaleComponents(in []Component, num, den decimal.Decimal, field string) ([]Component, Nutrients, error) {
	var total Nutrients
	out := make([]Component, len(in))
	for i, c := range in {
		c.Quantity = c.Quantity.Mul(num).DivRound(den, nutrientPlaces)
		if !c.Quantity.IsPositive() {
			return nil, total, apperr.Invalid(field+".quantity", "換算後明細用量必須大於 0")
		}
		c.Nutrients = c.Nutrients.ScaleRatio(num, den)
		total = total.Add(c.Nutrients)
		out[i] = c
	}
	return out, total, nil
}

// draftFoodRefs 回傳提案草稿各項 set.food_id 與 set.components 引用的食品 id：建立草稿時已確認可用，
// 之後被停用（例如衛福部同步）也不影響預覽、整份替換草稿與確認。格式錯誤的 set 略過，由 parsePatch 回報。
func draftFoodRefs(sets []map[string]json.RawMessage) map[uuid.UUID]bool {
	refs := map[uuid.UUID]bool{}
	for _, set := range sets {
		var fid *uuid.UUID
		if json.Unmarshal(set["food_id"], &fid) == nil && fid != nil {
			refs[*fid] = true
		}
		var cs []struct {
			FoodID *uuid.UUID `json:"food_id"`
		}
		if json.Unmarshal(set["components"], &cs) != nil {
			continue
		}
		for _, c := range cs {
			if c.FoodID != nil {
				refs[*c.FoodID] = true
			}
		}
	}
	return refs
}

// existingDraftFoodRefs 讀出草稿目前各修改項目引用的食品 id（見 draftFoodRefs）。
func existingDraftFoodRefs(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := tx.Query(ctx, `SELECT set FROM diet.meal_amendments WHERE event_id = $1`, eventID)
	if err != nil {
		return nil, err
	}
	sets, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]json.RawMessage, error) {
		var b []byte
		if err := row.Scan(&b); err != nil {
			return nil, err
		}
		var m map[string]json.RawMessage
		return m, json.Unmarshal(b, &m)
	})
	if err != nil {
		return nil, err
	}
	return draftFoodRefs(sets), nil
}

// parseAmendments 解碼 amendments；每一項只檢查格式（欄位白名單、值的型別與範圍）。
func parseAmendments(in []json.RawMessage) ([]AmendmentInput, []patch, error) {
	list := make([]AmendmentInput, 0, len(in))
	patches := make([]patch, 0, len(in))
	for i, raw := range in {
		field := "amendments[" + itoa(i) + "]"
		var a AmendmentInput
		if err := jsonx.DecodeBytes(raw, &a, field); err != nil {
			return nil, nil, err
		}
		if a.TargetID == uuid.Nil {
			return nil, nil, apperr.Invalid(field+".target_id", "必須指定要修改的飲食紀錄")
		}
		switch {
		case a.Void && len(a.Set) > 0:
			return nil, nil, apperr.Invalid(field+".set", "作廢時不可同時修改欄位")
		case !a.Void && len(a.Set) == 0:
			return nil, nil, apperr.Invalid(field, "必須指定 set 或 void")
		}
		p, err := parsePatch(a.Set, field+".set")
		if err != nil {
			return nil, nil, err
		}
		list = append(list, a)
		patches = append(patches, p)
	}
	return list, patches, nil
}

// writeAmendmentDraft 驗證並寫入修改項目：目標必須是自己已確認、未作廢的飲食紀錄，
// 修改單位時也確認食物有這個單位（確認時會在鎖定目標後再檢查一次）。
func writeAmendmentDraft(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, raws []json.RawMessage) error {
	if len(raws) > maxAmendments {
		return apperr.Invalid("amendments", "單一提案的修改項目最多 5000 項")
	}
	list, patches, err := parseAmendments(raws)
	if err != nil {
		return err
	}
	targets := make([]uuid.UUID, len(list))
	for i, a := range list {
		targets[i] = a.TargetID
	}
	loaded, err := loadMealRows(ctx, tx, targets, false)
	if err != nil {
		return err
	}
	// 整份替換既有草稿時，與確認相同以草稿原本引用的食品為白名單：建立後才封存的食品，
	// 在使用者修改其他項目再保存時仍可接受；新引入的封存食品照樣拒絕。建立草稿時沒有既有項目。
	refs, err := existingDraftFoodRefs(ctx, tx, eventID)
	if err != nil {
		return err
	}
	// 與確認時相同，依序套用到目前的狀態（同一筆的後續項目以前面的結果為基礎），讓草稿驗證與確認結果一致。
	foods := foodCache{}
	now := time.Now()
	for i, a := range list {
		field := "amendments[" + itoa(i) + "]"
		r, found := loaded[a.TargetID]
		if err := checkTarget(r, found, field); err != nil {
			return err
		}
		after := r
		if a.Void {
			after.voidedAt = &now
		} else if after, err = applyPatch(ctx, tx, foods, r, patches[i], field+".set", refs); err != nil {
			return err
		}
		loaded[a.TargetID] = after
	}
	if err := deleteDraft(ctx, tx, eventID); err != nil {
		return err
	}
	// 一次送出所有 INSERT，重新套用可能多達數千項。
	batch := &pgx.Batch{}
	for i, a := range list {
		set := a.Set
		if set == nil {
			set = map[string]json.RawMessage{}
		}
		b, err := json.Marshal(set)
		if err != nil {
			return err
		}
		batch.Queue(`INSERT INTO diet.meal_amendments (user_id, event_id, position, target_id, set, void)
			VALUES ($1, $2, $3, $4, $5, $6)`, uid, eventID, i, a.TargetID, b, a.Void)
	}
	br := tx.SendBatch(ctx, batch)
	for range list {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return err
		}
	}
	return br.Close()
}

// amendmentOut 是 ReadDraft 回傳的一項修改。
//   - current：目標目前的內容，只在提案仍是草稿時附上（找不到或已作廢的目標不附）。
//   - preview：套用這項修改後的內容；草稿時以目前的食品資料庫即時計算，確認後為實際套用的結果。
//   - before：確認後才有，修改前的內容。
//
// current 與 before 另附僅供顯示的 food_name、food_owner（me 或 tfda；沒有引用食品時為 null），不寫進修改紀錄。
type amendmentOut struct {
	TargetID uuid.UUID                  `json:"target_id"`
	Set      map[string]json.RawMessage `json:"set"`
	Void     bool                       `json:"void"`
	Current  map[string]any             `json:"current,omitempty"`
	Preview  map[string]any             `json:"preview,omitempty"`
	Before   map[string]any             `json:"before,omitempty"`
}

// appliedSnapshot 是 diet.meal_amendments.before 欄位在確認後的內容：修改前與修改後的快照。
type appliedSnapshot struct {
	Before json.RawMessage `json:"before"`
	After  json.RawMessage `json:"after"`
}

func readAmendments(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) ([]amendmentOut, error) {
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM core.events WHERE id = $1`, eventID).Scan(&status); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT target_id, set, void, before FROM diet.meal_amendments
		WHERE event_id = $1 ORDER BY position, id`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []amendmentOut{}
	for rows.Next() {
		var a amendmentOut
		var set, applied []byte
		if err := rows.Scan(&a.TargetID, &set, &a.Void, &applied); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(set, &a.Set); err != nil {
			return nil, err
		}
		if len(applied) > 0 {
			var s appliedSnapshot
			if err := json.Unmarshal(applied, &s); err != nil {
				return nil, err
			}
			if err := json.Unmarshal(s.Before, &a.Before); err != nil {
				return nil, err
			}
			if len(s.After) > 0 {
				if err := json.Unmarshal(s.After, &a.Preview); err != nil {
					return nil, err
				}
			}
		}
		out = append(out, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	foods := foodCache{}
	for i := range out {
		if out[i].Before != nil {
			if err := annotateFood(ctx, tx, foods, out[i].Before); err != nil {
				return nil, err
			}
		}
	}
	if status != "draft" {
		return out, nil
	}
	targets := make([]uuid.UUID, len(out))
	for i, a := range out {
		targets[i] = a.TargetID
	}
	loaded, err := loadMealRows(ctx, tx, targets, false)
	if err != nil {
		return nil, err
	}
	// 預覽與確認相同，依序套用到目前的狀態；current 一律為目標實際目前的內容。
	// 新明細在預覽中的 id 是暫時的，確認時才產生正式的 id。
	state := make(map[uuid.UUID]mealRow, len(loaded))
	for id, r := range loaded {
		state[id] = r
	}
	sets := make([]map[string]json.RawMessage, len(out))
	for i, a := range out {
		sets[i] = a.Set
	}
	refs := draftFoodRefs(sets)
	now := time.Now()
	for i := range out {
		a := &out[i]
		r, found := state[a.TargetID]
		if checkTarget(r, found, "") != nil {
			continue
		}
		a.Current = loaded[a.TargetID].snapshot()
		if err := annotateFood(ctx, tx, foods, a.Current); err != nil {
			return nil, err
		}
		if a.Void {
			after := r
			after.voidedAt = &now
			a.Preview = after.snapshot()
			state[a.TargetID] = after
			continue
		}
		p, err := parsePatch(a.Set, "set")
		if err != nil {
			return nil, err
		}
		after, err := applyPatch(ctx, tx, foods, r, p, "set", refs)
		if err != nil {
			// 食品資料庫在草稿之後改了（例如單位被移除）：不附預覽，確認時才會回報錯誤。
			var ae *apperr.Error
			if errors.As(err, &ae) {
				continue
			}
			return nil, err
		}
		a.Preview = after.snapshot()
		state[a.TargetID] = after
	}
	return out, nil
}

// annotateFood 在快照（current 或 before）附上引用食品的目前名稱與來源（me 或 tfda）；
// 沒有引用，或食品已無法讀取時兩者為 null。
func annotateFood(ctx context.Context, tx pgx.Tx, foods foodCache, snap map[string]any) error {
	var id uuid.UUID
	switch v := snap["food_id"].(type) {
	case *uuid.UUID:
		if v != nil {
			id = *v
		}
	case string:
		id, _ = uuid.Parse(v)
	}
	snap["food_name"], snap["food_owner"] = nil, nil
	if id == uuid.Nil {
		return nil
	}
	f, err := foods.load(ctx, tx, id)
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return nil
	}
	if err != nil {
		return err
	}
	snap["food_name"], snap["food_owner"] = f.Name, f.Owner
	return nil
}

// validateAmendmentEvent 在確認前檢查：提案至少要有一項修改。
func validateAmendmentEvent(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) error {
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM diet.meal_amendments WHERE event_id = $1`, eventID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return apperr.Invalid("amendments", "修改提案至少要有一項修改")
	}
	return nil
}

const entryUpdateSQL = `UPDATE diet.meal_entries SET eaten_at=$2, meal_tag=$3, name=$4, food_id=$5, quantity=$6, unit=$7,
	energy=$8, protein=$9, fat=$10, saturated_fat=$11, trans_fat=$12, carbohydrate=$13, sugar=$14, sodium=$15, fiber=$16,
	source=$17, note=$18 WHERE id=$1`

// applyAmendments 依序套用修改：先依 id 排序鎖住並讀取所有目標列，再逐項重新驗證 → 更新或作廢 →
// 寫入 core.record_changes 與提案列（前後快照）。同一提案中先作廢、再修改同一筆時，後者回 conflict。
func applyAmendments(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID) error {
	rows, err := tx.Query(ctx, `SELECT id, target_id, set, void FROM diet.meal_amendments WHERE event_id = $1 ORDER BY position, id`, eventID)
	if err != nil {
		return err
	}
	type stored struct {
		id, target uuid.UUID
		set        []byte
		void       bool
	}
	var list []stored
	for rows.Next() {
		var s stored
		if err := rows.Scan(&s.id, &s.target, &s.set, &s.void); err != nil {
			rows.Close()
			return err
		}
		list = append(list, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(list))
	for i, s := range list {
		ids[i] = s.target
	}
	// 一次鎖定並讀取所有目標（依 id 排序鎖定）。state 保存套用中的最新狀態：
	// 同一提案多次指向同一筆時，後面的項目以前面的結果為基礎（先作廢再修改會在 checkTarget 回 conflict）。
	state, err := loadMealRows(ctx, tx, ids, true)
	if err != nil {
		return err
	}
	var now time.Time // 交易時間，與 SQL now() 相同
	if err := tx.QueryRow(ctx, `SELECT now()`).Scan(&now); err != nil {
		return err
	}
	sets := make([]map[string]json.RawMessage, len(list))
	for i, s := range list {
		if err := json.Unmarshal(s.set, &sets[i]); err != nil {
			return err
		}
	}
	refs := draftFoodRefs(sets)
	foods := foodCache{}
	batch := &pgx.Batch{}
	for i, s := range list {
		field := "amendments[" + itoa(i) + "]"
		r, found := state[s.target]
		if err := checkTarget(r, found, field); err != nil {
			return err
		}
		after := r
		if s.void {
			after.voidedAt = &now
			batch.Queue(`UPDATE diet.meal_entries SET voided_at = $2 WHERE id = $1`, s.target, now)
		} else {
			p, err := parsePatch(sets[i], field+".set")
			if err != nil {
				return err
			}
			after, err = applyPatch(ctx, tx, foods, r, p, field+".set", refs)
			if err != nil {
				return err
			}
			args := append([]any{s.target, after.eatenAt, after.mealTag, after.name, after.foodID, after.quantity, after.unit},
				nutrientValues(after.nutrients)...)
			args = append(args, after.source, after.note)
			batch.Queue(entryUpdateSQL, args...)
			if after.replaceComponents {
				// 已確認紀錄的明細不刪除：舊明細標上 replaced_at 後再寫入新明細。
				batch.Queue(`UPDATE diet.meal_entry_components SET replaced_at = now() WHERE entry_id = $1 AND replaced_at IS NULL`, s.target)
				// 沿用舊 id 的項目（等比例換算）換成新 id，舊列仍以原 id 保留。
				old := make(map[uuid.UUID]bool, len(r.components))
				for _, c := range r.components {
					old[c.ID] = true
				}
				cs := make([]Component, len(after.components))
				rows := make([]componentRow, len(after.components))
				for j, c := range after.components {
					if old[c.ID] {
						c.ID = uuid.New()
					}
					cs[j], rows[j] = c, c.row()
				}
				after.components = cs
				queueComponentInserts(batch, uid, s.target, rows)
				after.replaceComponents = false
			}
		}
		state[s.target] = after
		batch.Queue(`INSERT INTO core.record_changes (user_id, event_id, target_table, target_id, before, after)
			VALUES ($1, $2, 'diet.meal_entries', $3, $4, $5)`, uid, eventID, s.target, r.snapshot(), after.snapshot())
		applied, err := json.Marshal(map[string]any{"before": r.snapshot(), "after": after.snapshot()})
		if err != nil {
			return err
		}
		batch.Queue(`UPDATE diet.meal_amendments SET before = $2 WHERE id = $1`, s.id, applied)
	}
	// 所有項目驗證通過後一次送出更新。
	return tx.SendBatch(ctx, batch).Close()
}

// EntriesUsing 回傳引用此食物、已入帳且未作廢的紀錄數（只算紀錄直接引用，不含拆解明細）；
// 食物不存在、屬於他人或是衛福部食品時回 not_found。
func (s *FoodService) EntriesUsing(ctx context.Context, uid, foodID uuid.UUID) (int, error) {
	var n int
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		if err := requireOwnFoodTx(ctx, tx, foodID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM diet.posted_meal_entries WHERE food_id = $1`, foodID).Scan(&n)
	})
	return n, err
}

// ReapplyInput 產生 kind=meal_amendment 的建立輸入：引用此食物、已入帳且未作廢的每一筆紀錄一項
// set:{quantity: 原值}，確認時會以目前的食品資料庫重算營養。已脫鉤（food_id 為空）的紀錄不在其中。
// 食物不存在、屬於他人或是衛福部食品時回 not_found；只算紀錄直接引用，不含拆解明細（明細是當時的估算快照）。
// 資料表由 RLS 限定為目前使用者，所以不需要 uid。occurred_on 為 now 在 Asia/Taipei 的日期；沒有紀錄時回 invalid。
func ReapplyInput(ctx context.Context, tx pgx.Tx, foodID uuid.UUID, now time.Time) (events.CreateInput, error) {
	if err := requireOwnFoodTx(ctx, tx, foodID); err != nil {
		return events.CreateInput{}, err
	}
	rows, err := tx.Query(ctx, `SELECT id, quantity FROM diet.posted_meal_entries
		WHERE food_id = $1 AND quantity IS NOT NULL ORDER BY eaten_at, id`, foodID)
	if err != nil {
		return events.CreateInput{}, err
	}
	defer rows.Close()
	list := []AmendmentInput{}
	for rows.Next() {
		var id uuid.UUID
		var q decimal.Decimal
		if err := rows.Scan(&id, &q); err != nil {
			return events.CreateInput{}, err
		}
		qb, err := json.Marshal(q.String())
		if err != nil {
			return events.CreateInput{}, err
		}
		list = append(list, AmendmentInput{TargetID: id, Set: map[string]json.RawMessage{"quantity": qb}})
	}
	if err := rows.Err(); err != nil {
		return events.CreateInput{}, err
	}
	if len(list) == 0 {
		return events.CreateInput{}, apperr.Invalid("food_id", "沒有引用這個食物的飲食紀錄")
	}
	payload, err := json.Marshal(map[string]any{"amendments": list})
	if err != nil {
		return events.CreateInput{}, err
	}
	return events.CreateInput{Kind: KindAmendment, OccurredOn: clock.TodayTaipei(now),
		Payload: map[string]json.RawMessage{ModuleName: payload}}, nil
}
