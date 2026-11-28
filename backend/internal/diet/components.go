package diet

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
)

// maxComponents 是一筆飲食紀錄的拆解明細上限。
const maxComponents = 30

// componentSources 是明細可用的來源：食品的來源再加上衛福部（tfda 只限引用衛福部食品）。
var componentSources = map[string]bool{"label": true, "official": true, "database": true, "estimate": true, "user": true, "tfda": true}

// checkTFDASource 確認來源為 tfda 時引用的是衛福部食品；food 為 nil 表示沒有引用食品。
func checkTFDASource(source string, food *Food, field string) error {
	if source == "tfda" && (food == nil || food.Owner != "tfda") {
		return apperr.Invalid(field, "只有引用衛福部食品時來源才可以是 tfda")
	}
	return nil
}

// ComponentInput 是一項拆解明細的輸入；food_name、owner 唯讀，輸入時忽略；id 只在修改已入帳紀錄時用來對應目前的明細。
// 有 food_id 時營養由食品換算（輸入的 nutrients 被忽略），source 預設取食品的來源；
// 沒有 food_id 時 nutrients 與 source 必填。
type ComponentInput struct {
	ID        *uuid.UUID      `json:"id,omitempty"` // 修改已入帳紀錄時對應目前的明細，其餘情況忽略
	Name      string          `json:"name"`
	FoodID    *uuid.UUID      `json:"food_id"`
	FoodName  *string         `json:"food_name,omitempty"` // 唯讀，輸入時忽略
	Owner     *string         `json:"owner,omitempty"`     // 唯讀，輸入時忽略
	Quantity  decimal.Decimal `json:"quantity"`
	Unit      string          `json:"unit"`
	Nutrients json.RawMessage `json:"nutrients,omitempty"`
	Source    string          `json:"source"`
}

// Component 是讀取時的一項拆解明細；營養為已乘上用量的快照。
// FoodName 為指向食品目前的名稱，Owner 為 me（我的食品）或 tfda（衛福部食品）；沒有 food_id 時皆為 null。
type Component struct {
	ID        uuid.UUID       `json:"id"`
	Name      string          `json:"name"`
	FoodID    *uuid.UUID      `json:"food_id"`
	FoodName  *string         `json:"food_name"`
	Owner     *string         `json:"owner"`
	Quantity  decimal.Decimal `json:"quantity"`
	Unit      string          `json:"unit"`
	Nutrients Nutrients       `json:"nutrients"`
	Source    string          `json:"source"`
}

// componentRow 是驗證後、準備寫入 diet.meal_entry_components 的一項明細；id 由程式產生，
// foodName、owner 為指向食品的名稱與擁有者（只供快照顯示，不寫入）。
type componentRow struct {
	id        uuid.UUID
	name      string
	foodID    *uuid.UUID
	foodName  *string
	owner     *string
	quantity  decimal.Decimal
	unit      string
	nutrients Nutrients
	source    string
}

// componentOpts 是 buildComponents 的選項：
//   - existing：已引用的食品（此草稿或目標原本就引用的），封存了也可以使用；其餘指向的食品必須是使用中。
//   - keep：目前的明細（修改已入帳紀錄時）：輸入的 id 對得上其中一項，且 food_id、用量、單位都沒變時，
//     沿用該項的 id、營養快照與來源，只更新名稱；其餘項目依目前的食品計算。
//   - archivedMsg：引用封存食品時的錯誤訊息，空字串為「已封存的食物不能新增紀錄」。
type componentOpts struct {
	existing    map[uuid.UUID]bool
	keep        []Component
	archivedMsg string
}

// buildComponents 驗證明細並計算各項營養，回傳明細列與營養加總；field 為錯誤欄位前綴（例如 entries[0].components）。
// foods 在同一個交易內快取載入的食品。
func buildComponents(ctx context.Context, tx pgx.Tx, foods foodCache, field string, in []ComponentInput, opts componentOpts) ([]componentRow, Nutrients, error) {
	var total Nutrients
	if len(in) > maxComponents {
		return nil, total, apperr.Invalid(field, "一筆紀錄的明細最多 30 項")
	}
	kept := make(map[uuid.UUID]Component, len(opts.keep))
	for _, k := range opts.keep {
		if k.FoodID != nil {
			kept[k.ID] = k
		}
	}
	rows := make([]componentRow, 0, len(in))
	for i, c := range in {
		cf := field + "[" + itoa(i) + "]"
		if k, ok := unchangedComponent(kept, c); ok {
			delete(kept, k.ID) // 同一個 id 只沿用一次
			r := k.row()
			if name := strings.TrimSpace(c.Name); name != "" {
				r.name = name
			}
			if n := utf8.RuneCountInString(r.name); n < 1 || n > 100 {
				return nil, total, apperr.Invalid(cf+".name", "名稱需為 1 到 100 字")
			}
			total = total.Add(r.nutrients)
			rows = append(rows, r)
			continue
		}
		r := componentRow{id: uuid.New(), quantity: c.Quantity}
		if !c.Quantity.IsPositive() {
			return nil, total, apperr.Invalid(cf+".quantity", msgQuantityPositive)
		}
		r.unit = strings.TrimSpace(c.Unit)
		if n := utf8.RuneCountInString(r.unit); n < 1 || n > maxUnitLen {
			return nil, total, apperr.Invalid(cf+".unit", "單位需為 1 到 20 字")
		}
		var food *Food
		if c.FoodID != nil {
			f, err := foods.load(ctx, tx, *c.FoodID)
			var ae *apperr.Error
			if errors.As(err, &ae) && ae.Code == "not_found" {
				return nil, total, apperr.Invalid(cf+".food_id", "找不到這個食物")
			}
			if err != nil {
				return nil, total, err
			}
			if f.Status != "active" && !opts.existing[f.ID] {
				msg := opts.archivedMsg
				if msg == "" {
					msg = "已封存的食物不能新增紀錄"
				}
				return nil, total, apperr.Invalid(cf+".food_id", msg)
			}
			n, err := NutrientsFor(f, r.quantity, r.unit)
			if errors.Is(err, ErrUnknownUnit) {
				return nil, total, apperr.Invalid(cf+".unit", "這個食物沒有這個單位")
			}
			if err != nil {
				return nil, total, err
			}
			id, name, owner := f.ID, f.Name, f.Owner
			r.foodID, r.foodName, r.owner, r.nutrients, food = &id, &name, &owner, n, &f
		} else {
			if emptyJSON(c.Nutrients) {
				return nil, total, apperr.Invalid(cf+".nutrients", "沒有 food_id 的明細要給 nutrients 與 source（例如 estimate）；有 food_id 時只給 quantity、unit")
			}
			n, err := ParseNutrients(c.Nutrients, cf+".nutrients")
			if err != nil {
				return nil, total, err
			}
			r.nutrients = n
		}
		r.name = strings.TrimSpace(c.Name)
		if r.name == "" && food != nil {
			r.name = food.Name
		}
		if n := utf8.RuneCountInString(r.name); n < 1 || n > 100 {
			if food == nil {
				return nil, total, apperr.Invalid(cf+".name", "沒有 food_id 的明細要給 name（1 到 100 字）")
			}
			return nil, total, apperr.Invalid(cf+".name", "名稱需為 1 到 100 字")
		}
		r.source = c.Source
		if r.source == "" && food != nil {
			r.source = food.Source
		}
		if !componentSources[r.source] {
			msg := "來源必須是 label、official、database、estimate、user 或 tfda"
			if food == nil {
				msg += "；沒有 food_id 的明細 source 通常填 estimate"
			}
			return nil, total, apperr.Invalid(cf+".source", msg)
		}
		if err := checkTFDASource(r.source, food, cf+".source"); err != nil {
			return nil, total, err
		}
		total = total.Add(r.nutrients)
		rows = append(rows, r)
	}
	return rows, total, nil
}

// unchangedComponent 找出輸入對應、且 food_id、用量、單位都沒變的目前明細。
func unchangedComponent(kept map[uuid.UUID]Component, c ComponentInput) (Component, bool) {
	if c.ID == nil || c.FoodID == nil {
		return Component{}, false
	}
	k, ok := kept[*c.ID]
	if !ok || *k.FoodID != *c.FoodID || !k.Quantity.Equal(c.Quantity) || k.Unit != strings.TrimSpace(c.Unit) {
		return Component{}, false
	}
	return k, true
}

// insertComponents 依順序寫入一筆紀錄的明細。
func insertComponents(ctx context.Context, tx pgx.Tx, uid, entryID uuid.UUID, rows []componentRow) error {
	if len(rows) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	queueComponentInserts(batch, uid, entryID, rows)
	return tx.SendBatch(ctx, batch).Close()
}

// queueComponentInserts 把一筆紀錄的明細 INSERT 依順序加入 batch。
func queueComponentInserts(batch *pgx.Batch, uid, entryID uuid.UUID, rows []componentRow) {
	for i, r := range rows {
		args := append([]any{r.id, entryID, uid, i, r.name, r.foodID, r.quantity, r.unit}, nutrientValues(r.nutrients)...)
		args = append(args, r.source)
		batch.Queue(`INSERT INTO diet.meal_entry_components (id, entry_id, user_id, position, name, food_id, quantity, unit,
			energy, protein, fat, saturated_fat, trans_fat, carbohydrate, sugar, sodium, fiber, source)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`, args...)
	}
}

// component 轉成讀取用的明細。
func (r componentRow) component() Component {
	return Component{ID: r.id, Name: r.name, FoodID: r.foodID, FoodName: r.foodName, Owner: r.owner,
		Quantity: r.quantity, Unit: r.unit, Nutrients: r.nutrients, Source: r.source}
}

// row 轉成可寫入的明細列（保留原 id）。
func (c Component) row() componentRow {
	return componentRow{id: c.ID, name: c.Name, foodID: c.FoodID, foodName: c.FoodName, owner: c.Owner,
		quantity: c.Quantity, unit: c.Unit, nutrients: c.Nutrients, source: c.Source}
}

// loadComponents 一次載入多筆紀錄目前的明細（replaced_at IS NULL），依 position 排序。
func loadComponents(ctx context.Context, tx pgx.Tx, entryIDs []uuid.UUID) (map[uuid.UUID][]Component, error) {
	out := map[uuid.UUID][]Component{}
	if len(entryIDs) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT c.entry_id, c.id, c.name, c.food_id, f.name, CASE WHEN f.id IS NULL THEN NULL ELSE f.user_id IS NULL END, c.quantity, c.unit,
		c.energy, c.protein, c.fat, c.saturated_fat, c.trans_fat, c.carbohydrate, c.sugar, c.sodium, c.fiber, c.source
		FROM diet.meal_entry_components c LEFT JOIN diet.foods f ON f.id = c.food_id
		WHERE c.entry_id = ANY($1) AND c.replaced_at IS NULL ORDER BY c.entry_id, c.position`, entryIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Component
		var entryID uuid.UUID
		var shared *bool
		dst := append([]any{&entryID, &c.ID, &c.Name, &c.FoodID, &c.FoodName, &shared, &c.Quantity, &c.Unit},
			nutrientDests(&c.Nutrients)...)
		dst = append(dst, &c.Source)
		if err := rows.Scan(dst...); err != nil {
			return nil, err
		}
		if shared != nil {
			owner := "me"
			if *shared {
				owner = "tfda"
			}
			c.Owner = &owner
		}
		out[entryID] = append(out[entryID], c)
	}
	return out, rows.Err()
}

// componentsOf 回傳某筆紀錄的明細；沒有明細時回傳空陣列（JSON 一律輸出陣列）。
func componentsOf(m map[uuid.UUID][]Component, entryID uuid.UUID) []Component {
	if cs := m[entryID]; cs != nil {
		return cs
	}
	return []Component{}
}
