package diet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
)

const (
	// ModuleName 是事件 payload 中飲食內容的 key。
	ModuleName = "diet"
	// KindMeal 是飲食紀錄的事件類型。
	KindMeal = "meal"
	// KindAmendment 是飲食修改提案的事件類型。
	KindAmendment = "meal_amendment"

	refPrefix  = "ref:"
	maxEntries = 50
	// maxAmendments 較高，因為「重新套用」會為每筆引用食物的紀錄各產生一項（天天吃的食物一年多就超過 500 筆）。
	maxAmendments = 5000
	maxNewFoods   = 20
	maxRefLen     = 50
	maxNoteLen    = 500
	maxUnitLen    = 20
)

var mealTags = map[string]bool{"breakfast": true, "lunch": true, "dinner": true, "snack": true}

// entrySources 是沒有明細的紀錄可用的來源：食品的來源再加上衛福部（tfda 只限引用衛福部食品）；
// breakdown 只由程式為有明細的紀錄設定。
var entrySources = map[string]bool{"label": true, "web": true, "estimate": true, "user": true, "tfda": true}

// Module 把飲食紀錄掛進事件生命週期。
type Module struct{}

var (
	_ events.Module       = Module{}
	_ events.ManualScoper = Module{}
)

func (Module) Name() string { return ModuleName }

// CheckManual 檢查手動新增的飲食內容範圍：meal 恰一筆紀錄，不支援新食物與拆解明細；general 交給既有規則。
func (Module) CheckManual(_ context.Context, _ pgx.Tx, kind, _ string, payload json.RawMessage) error {
	if kind != KindMeal {
		return nil
	}
	p, err := decodePayload(payload)
	if err != nil {
		return err
	}
	if len(p.Entries) != 1 {
		return apperr.Invalid("payload", "手動新增一次只能新增一筆")
	}
	if len(p.NewFoods) > 0 || len(p.Entries[0].Components) > 0 {
		return apperr.Invalid("payload", "手動新增不支援新食物或拆解明細")
	}
	return nil
}

// payloadInput 是 payload.diet 的輸入格式。
type payloadInput struct {
	Entries    []entryInput      `json:"entries"`
	NewFoods   []newFoodInput    `json:"new_foods"`
	Amendments []json.RawMessage `json:"amendments"`
}

// entryInput 是一筆飲食紀錄的輸入；id、food_name 唯讀，輸入時忽略。
type entryInput struct {
	ID        *uuid.UUID       `json:"id,omitempty"`
	EatenAt   string           `json:"eaten_at"`
	MealTag   *string          `json:"meal_tag"`
	Name      string           `json:"name"`
	FoodID    *uuid.UUID       `json:"food_id"`
	FoodRef   *string          `json:"food_ref"`
	FoodName  *string          `json:"food_name,omitempty"` // 唯讀（讀取時才有），輸入時忽略
	Quantity  *decimal.Decimal `json:"quantity"`
	Unit      *string          `json:"unit"`
	Nutrients json.RawMessage  `json:"nutrients,omitempty"`
	Source    string           `json:"source"`
	Note      string           `json:"note"`
	// Components 是拆解明細；非空時紀錄營養為明細加總，不可同時有 food_id、food_ref、nutrients。
	Components []ComponentInput `json:"components,omitempty"`
}

// newFoodInput 是草稿提出的新食物；save 為 true 的在確認時寫入食品資料庫。
type newFoodInput struct {
	Ref  string          `json:"ref"`
	Save bool            `json:"save"`
	Food json.RawMessage `json:"food"`
}

// storedFood 是 diet.draft_foods.definition 的內容：食物定義，另以底線開頭的內部鍵
// （_position、_entries）與食物 JSON 存在同一個物件裡，記錄在 new_foods 中的順序
// 與引用它的紀錄位置（meal_entries.position）；內部鍵不會輸出給呼叫端。
type storedFood struct {
	FoodInput
	Position int   `json:"_position"`
	Entries  []int `json:"_entries"`
}

// foodOf 建立記憶體中的 Food，供尚未入庫的新食物計算營養。
func foodOf(in FoodInput) Food {
	return Food{Kind: in.Kind, Name: in.Name, Brand: in.Brand, BaseAmount: in.BaseAmount, BaseUnit: in.BaseUnit,
		Nutrients: in.Nutrients, Source: in.Source, Units: in.Units}
}

// Entry 是 ReadDraft 回傳的一筆飲食紀錄。
type Entry struct {
	ID         uuid.UUID        `json:"id"`
	EatenAt    string           `json:"eaten_at"`
	MealTag    *string          `json:"meal_tag"`
	Name       string           `json:"name"`
	FoodID     *uuid.UUID       `json:"food_id"`
	FoodRef    *string          `json:"food_ref"`
	FoodName   *string          `json:"food_name"` // 引用食品目前的名稱；沒有 food_id 時為 null
	Quantity   *decimal.Decimal `json:"quantity"`
	Unit       *string          `json:"unit"`
	Nutrients  Nutrients        `json:"nutrients"`
	Source     string           `json:"source"`
	Note       string           `json:"note"`
	Components []Component      `json:"components"`
}

// NewFood 是 ReadDraft 回傳的一個草稿新食物。
type NewFood struct {
	Ref  string    `json:"ref"`
	Save bool      `json:"save"`
	Food FoodInput `json:"food"`
}

// Content 是 ReadDraft 回傳的飲食內容。
type Content struct {
	Entries  []Entry   `json:"entries"`
	NewFoods []NewFood `json:"new_foods"`
}

func emptyJSON(p json.RawMessage) bool {
	t := bytes.TrimSpace(p)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

// decodeErrorMessage 把 JSON 解碼錯誤轉成簡短、可自行修正的說明：指出型別不符的欄位、
// 未知欄位或無法解析的值；只帶欄位名稱與型別並截短，不回傳使用者填的值或整份內容。
func decodeErrorMessage(err error) string {
	var te *json.UnmarshalTypeError
	var se *json.SyntaxError
	switch {
	case errors.As(err, &te):
		field := te.Field
		if field == "" {
			field = "某個欄位"
		}
		return "飲食內容格式錯誤：" + clip(field, 60) + " 的型別不對（需要" + typeWord(te.Type) + "）；數量與營養數值要用字串，例如 \"100\""
	case errors.As(err, &se), errors.Is(err, io.ErrUnexpectedEOF):
		return "飲食內容格式錯誤：不是合法的 JSON"
	}
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return "飲食內容格式錯誤：未知欄位 " + clip(name, 40) + "（欄位名稱不要加多餘的引號，只能用格式說明列出的欄位）"
	}
	if strings.Contains(err.Error(), "UUID") {
		return "飲食內容格式錯誤：food_id 必須是 UUID；引用新食物請用 food_ref=ref:<ref>"
	}
	return "飲食內容格式錯誤：有欄位的值無法解析，請確認數量與營養是字串數字、時間是 RFC 3339 格式"
}

// typeWord 回傳解碼目標型別的中文說明，不暴露 Go 的型別名稱。
func typeWord(t reflect.Type) string {
	switch {
	case t == nil:
		return "其他型別"
	case t == reflect.TypeOf(uuid.UUID{}):
		return "UUID 字串"
	case t == reflect.TypeOf(decimal.Decimal{}):
		return "數字字串"
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return "陣列"
	case reflect.Struct, reflect.Map:
		return "物件"
	case reflect.String:
		return "字串"
	case reflect.Bool:
		return "布林值"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return "數字"
	}
	return "其他型別"
}

// clip 把字串截成最多 n 個字。
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func decodePayload(payload json.RawMessage) (payloadInput, error) {
	var p payloadInput
	if emptyJSON(payload) {
		return p, nil
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	err := dec.Decode(&p)
	if err == nil && dec.More() {
		return payloadInput{}, apperr.Invalid("payload.diet", "JSON 後面有多餘的內容")
	}
	if err != nil {
		return payloadInput{}, apperr.Invalid("payload.diet", decodeErrorMessage(err))
	}
	if len(p.Entries) > maxEntries {
		return payloadInput{}, apperr.Invalid("entries", "單一事件的飲食紀錄最多 50 筆")
	}
	if len(p.NewFoods) > maxNewFoods {
		return payloadInput{}, apperr.Invalid("new_foods", "單一事件的新食物最多 20 個")
	}
	return p, nil
}

// prefixed 把 invalid 錯誤的欄位加上前綴；其他錯誤原樣回傳。
func prefixed(err error, prefix string) error {
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Code == "invalid" {
		field := prefix
		if ae.Field != "" {
			field = prefix + "." + ae.Field
		}
		return apperr.Invalid(field, ae.Message)
	}
	return err
}

// draftFood 是驗證後的新食物。
type draftFood struct {
	ref     string
	save    bool
	def     FoodInput
	entries []int
}

// parseNewFoods 驗證 new_foods，回傳依輸入順序排列的新食物與 ref 對照。
func parseNewFoods(in []newFoodInput) ([]*draftFood, map[string]*draftFood, error) {
	list := make([]*draftFood, 0, len(in))
	byRef := map[string]*draftFood{}
	for i, nf := range in {
		field := "new_foods[" + itoa(i) + "]"
		ref := strings.TrimSpace(nf.Ref)
		if n := utf8.RuneCountInString(ref); n < 1 || n > maxRefLen {
			return nil, nil, apperr.Invalid(field+".ref", "代稱需為 1 到 50 字")
		}
		if byRef[ref] != nil {
			return nil, nil, apperr.Invalid(field+".ref", "代稱重複")
		}
		def, err := parseFood(nf.Food, field+".food")
		if err != nil {
			return nil, nil, err
		}
		d := &draftFood{ref: ref, save: nf.Save, def: def}
		list = append(list, d)
		byRef[ref] = d
	}
	return list, byRef, nil
}

// parseFood 解碼並驗證一個新食物定義；接受 packaged、dish、food 並統一為 food，且不可有 ingredients。
func parseFood(raw json.RawMessage, field string) (FoodInput, error) {
	if emptyJSON(raw) {
		return FoodInput{}, apperr.Invalid(field, "缺少食物定義")
	}
	in, err := DecodeFoodInput(raw, field)
	if err != nil {
		return FoodInput{}, err
	}
	if in.Ingredients != nil {
		return FoodInput{}, apperr.Invalid(field, "食物定義格式錯誤")
	}
	in.Source = normalizeSource(in.Source)
	if in.Kind = normalizeKind(in.Kind); in.Kind != "food" {
		return FoodInput{}, apperr.Invalid(field+".kind", "草稿只能新增食品（food）")
	}
	in.Name, in.Brand, in.BaseUnit = strings.TrimSpace(in.Name), strings.TrimSpace(in.Brand), strings.TrimSpace(in.BaseUnit)
	for i := range in.Units {
		in.Units[i].Name = strings.TrimSpace(in.Units[i].Name)
	}
	in.LegacySourceURLs = nil
	if in.Units == nil {
		in.Units = []Unit{}
	}
	if err := validateFoodInput(in); err != nil {
		return FoodInput{}, prefixed(err, field)
	}
	return in, nil
}

// entryRow 是驗證後、準備寫入 diet.meal_entries 的一筆紀錄。
type entryRow struct {
	eatenAt   time.Time
	mealTag   *string
	name      string
	foodID    *uuid.UUID
	quantity  *decimal.Decimal
	unit      *string
	nutrients Nutrients
	source    string
	note      *string
	// components 非空時 nutrients 為其加總、source 為 breakdown。
	components []componentRow
}

// buildEntries 驗證紀錄並計算營養。引用的食物一律在使用者的交易內載入（RLS 擋住他人的食物）；
// 已封存的食物不能新引用，但此草稿原本就引用的可以保留。
func buildEntries(ctx context.Context, tx pgx.Tx, in []entryInput, foods map[string]*draftFood, existing map[uuid.UUID]bool) ([]entryRow, error) {
	rows := make([]entryRow, 0, len(in))
	cache := foodCache{} // 同一食品在多筆紀錄與明細中只載入一次
	for i, e := range in {
		field := "entries[" + itoa(i) + "]"
		var r entryRow
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(e.EatenAt))
		if err != nil {
			return nil, apperr.Invalid(field+".eaten_at", "用餐時間必填，格式例如 2026-11-26T12:30:00+08:00")
		}
		r.eatenAt = t
		if e.MealTag != nil && *e.MealTag != "" {
			if !mealTags[*e.MealTag] {
				return nil, apperr.Invalid(field+".meal_tag", "餐別必須是 breakfast、lunch、dinner 或 snack")
			}
			tag := *e.MealTag
			r.mealTag = &tag
		}
		if e.Quantity != nil {
			if !e.Quantity.IsPositive() {
				return nil, apperr.Invalid(field+".quantity", msgQuantityPositive)
			}
			q := *e.Quantity
			r.quantity = &q
		}
		if e.Unit != nil {
			u := strings.TrimSpace(*e.Unit)
			if utf8.RuneCountInString(u) > maxUnitLen {
				return nil, apperr.Invalid(field+".unit", "單位不得超過 20 字")
			}
			if u != "" {
				r.unit = &u
			}
		}
		ref := ""
		if e.FoodRef != nil {
			ref = strings.TrimSpace(*e.FoodRef)
		}
		if e.FoodID != nil && ref != "" {
			return nil, apperr.Invalid(field+".food_ref", "food_id 與 food_ref 只能擇一")
		}
		if len(e.Components) > 0 && (e.FoodID != nil || ref != "") {
			return nil, apperr.Invalid(field+".components", "有明細時不可同時指定 food_id 或 food_ref")
		}

		var food *Food
		switch {
		case e.FoodID != nil:
			f, err := cache.load(ctx, tx, *e.FoodID)
			var ae *apperr.Error
			if errors.As(err, &ae) && ae.Code == "not_found" {
				return nil, apperr.Invalid(field+".food_id", "找不到這個食物")
			}
			if err != nil {
				return nil, err
			}
			if f.Status != "active" && !existing[f.ID] {
				return nil, apperr.Invalid(field+".food_id", "已封存的食物不能新增紀錄")
			}
			id := f.ID
			r.foodID = &id
			food = &f
		case ref != "":
			d := foods[strings.TrimPrefix(ref, refPrefix)]
			if !strings.HasPrefix(ref, refPrefix) || d == nil {
				return nil, apperr.Invalid(field+".food_ref", "food_ref 必須是 ref:<代稱>，且指向同一草稿的 new_foods")
			}
			d.entries = append(d.entries, i)
			f := foodOf(d.def)
			food = &f
		}

		if food != nil {
			if r.quantity == nil {
				return nil, apperr.Invalid(field+".quantity", "引用食物時必須填份量")
			}
			if r.unit == nil {
				return nil, apperr.Invalid(field+".unit", "引用食物時必須填單位")
			}
			n, err := NutrientsFor(*food, *r.quantity, *r.unit)
			if errors.Is(err, ErrUnknownUnit) {
				return nil, apperr.Invalid(field+".unit", "這個食物沒有這個單位")
			}
			if err != nil {
				return nil, err
			}
			r.nutrients = n
		} else if len(e.Components) > 0 {
			cs, total, err := buildComponents(ctx, tx, cache, field+".components", e.Components, componentOpts{existing: existing})
			if err != nil {
				return nil, err
			}
			// 讀出的內容會帶明細加總，原樣帶回可以接受；和加總不同代表想直接改營養，與明細互相矛盾。
			if !emptyJSON(e.Nutrients) {
				n, err := ParseNutrients(e.Nutrients, field+".nutrients")
				if err != nil || !n.Equal(total) {
					return nil, apperr.Invalid(field+".components", "有明細時營養由明細加總，不可另外指定不同的 nutrients；要直接改營養請同時給 components: []")
				}
			}
			r.components, r.nutrients = cs, total
		} else if !emptyJSON(e.Nutrients) {
			n, err := ParseNutrients(e.Nutrients, field+".nutrients")
			if err != nil {
				return nil, err
			}
			r.nutrients = n
		}

		r.name = strings.TrimSpace(e.Name)
		if r.name == "" && food != nil {
			r.name = food.Name
		}
		if n := utf8.RuneCountInString(r.name); n < 1 || n > 100 {
			return nil, apperr.Invalid(field+".name", "名稱需為 1 到 100 字")
		}
		r.source = normalizeSource(e.Source)
		if r.source == "" && food != nil {
			r.source = food.Source
		}
		if len(r.components) > 0 {
			r.source = "breakdown"
		} else if !entrySources[r.source] {
			return nil, apperr.Invalid(field+".source", "來源必須是 label、web、estimate、user 或 tfda")
		} else if err := checkTFDASource(r.source, food, field+".source"); err != nil {
			return nil, err
		}
		note := strings.TrimSpace(e.Note)
		if utf8.RuneCountInString(note) > maxNoteLen {
			return nil, apperr.Invalid(field+".note", "備註不得超過 500 字")
		}
		if note != "" {
			r.note = &note
		}
		rows = append(rows, r)
	}
	return rows, nil
}

// draftFoodIDs 回傳此草稿目前紀錄與明細引用的食物 id。
func draftFoodIDs(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := tx.Query(ctx, `SELECT food_id FROM diet.meal_entries WHERE event_id = $1 AND food_id IS NOT NULL
		UNION SELECT c.food_id FROM diet.meal_entry_components c JOIN diet.meal_entries m ON m.id = c.entry_id
		WHERE m.event_id = $1 AND c.food_id IS NOT NULL AND c.replaced_at IS NULL`, eventID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// deleteDraft 清掉此草稿的飲食紀錄（先刪明細）與新食物（RLS 只允許刪除草稿事件的列）。
func deleteDraft(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `DELETE FROM diet.meal_entry_components
		WHERE entry_id IN (SELECT id FROM diet.meal_entries WHERE event_id = $1)`, eventID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM diet.meal_entries WHERE event_id = $1`, eventID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM diet.meal_amendments WHERE event_id = $1`, eventID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM diet.draft_foods WHERE event_id = $1`, eventID)
	return err
}

// WriteDraft 驗證飲食內容後整份替換該草稿的紀錄與新食物。只有 meal 事件可以有紀錄與新食物；
// 引用食物的紀錄由食物定義計算營養，輸入的 nutrients 會被忽略。
func (Module) WriteDraft(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, kind string, payload json.RawMessage) error {
	p, err := decodePayload(payload)
	if err != nil {
		return err
	}
	if kind == KindAmendment {
		if len(p.Entries) > 0 {
			return apperr.Invalid("entries", "修改提案不可包含飲食紀錄")
		}
		if len(p.NewFoods) > 0 {
			return apperr.Invalid("new_foods", "修改提案不可包含新食物")
		}
		return writeAmendmentDraft(ctx, tx, uid, eventID, p.Amendments)
	}
	if kind != KindMeal {
		if len(p.Entries) > 0 {
			return apperr.Invalid("entries", "只有飲食紀錄（kind=meal）可以包含飲食紀錄")
		}
		if len(p.NewFoods) > 0 {
			return apperr.Invalid("new_foods", "只有飲食紀錄（kind=meal）可以包含新食物")
		}
		if len(p.Amendments) > 0 {
			return apperr.Invalid("amendments", "只有飲食修改提案（kind=meal_amendment）可以包含修改項目")
		}
		return deleteDraft(ctx, tx, eventID)
	}
	if len(p.Amendments) > 0 {
		return apperr.Invalid("amendments", "飲食紀錄不可包含修改項目，請改用飲食修改提案")
	}
	list, byRef, err := parseNewFoods(p.NewFoods)
	if err != nil {
		return err
	}
	// 網路查詢的食品缺查詢日期時，以寫入草稿的時間補上（查詢與寫入草稿在同一次回覆，替換草稿時也是）
	now := time.Now()
	for _, d := range list {
		fillLookedUpAt(&d.def, now)
	}
	existing, err := draftFoodIDs(ctx, tx, eventID)
	if err != nil {
		return err
	}
	rows, err := buildEntries(ctx, tx, p.Entries, byRef, existing)
	if err != nil {
		return err
	}
	if err := deleteDraft(ctx, tx, eventID); err != nil {
		return err
	}
	for i, d := range list {
		entries := d.entries
		if entries == nil {
			entries = []int{}
		}
		def, err := json.Marshal(storedFood{FoodInput: d.def, Position: i, Entries: entries})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO diet.draft_foods (event_id, user_id, ref, save, definition) VALUES ($1, $2, $3, $4, $5)`,
			eventID, uid, d.ref, d.save, def); err != nil {
			return err
		}
	}
	for i, r := range rows {
		args := append([]any{uid, eventID, i, r.eatenAt, r.mealTag, r.name, r.foodID, r.quantity, r.unit}, nutrientValues(r.nutrients)...)
		args = append(args, r.source, r.note)
		var id uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO diet.meal_entries (user_id, event_id, position, eaten_at, meal_tag, name,
			food_id, quantity, unit, energy, protein, fat, saturated_fat, trans_fat, carbohydrate, sugar, sodium, fiber,
			source, note) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20) RETURNING id`,
			args...).Scan(&id); err != nil {
			return err
		}
		if err := insertComponents(ctx, tx, uid, id, r.components); err != nil {
			return err
		}
	}
	return nil
}

// readDraftFoods 依 new_foods 的原順序讀回新食物。
func readDraftFoods(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) ([]NewFood, []storedFood, error) {
	rows, err := tx.Query(ctx, `SELECT ref, save, definition FROM diet.draft_foods WHERE event_id = $1
		ORDER BY (definition->>'_position')::int, ref`, eventID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out, stored := []NewFood{}, []storedFood{}
	for rows.Next() {
		var nf NewFood
		var raw []byte
		if err := rows.Scan(&nf.Ref, &nf.Save, &raw); err != nil {
			return nil, nil, err
		}
		var s storedFood
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, nil, err
		}
		// 較早寫入的定義可能仍是 official、database 並帶 source_urls：讀出時就轉成現行格式，
		// 確認時才會依 web 補查詢日期，讀取草稿也不帶出網址。
		s.Source, s.LegacySourceURLs = normalizeSource(s.Source), nil
		nf.Food = s.FoodInput
		out = append(out, nf)
		stored = append(stored, s)
	}
	return out, stored, rows.Err()
}

// ReadDraft 回傳 meal 事件的紀錄（含計算後的營養）與新食物；其他事件回傳 nil。
// 尚未存入食品資料庫的新食物，引用它的紀錄以 food_ref 表示。
func (Module) ReadDraft(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (json.RawMessage, error) {
	var kind, status string
	err := tx.QueryRow(ctx, `SELECT kind, status FROM core.events WHERE id = $1`, eventID).Scan(&kind, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if kind == KindAmendment {
		list, err := readAmendments(ctx, tx, eventID)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"amendments": list})
	}
	if kind != KindMeal {
		return nil, nil
	}
	c := Content{Entries: []Entry{}, NewFoods: []NewFood{}}
	refAt := map[int]string{}
	// 新食物與 food_ref 只在草稿期間輸出；確認後紀錄已指向食品資料庫（或維持自由輸入）。
	if status == "draft" {
		newFoods, stored, err := readDraftFoods(ctx, tx, eventID)
		if err != nil {
			return nil, err
		}
		c.NewFoods = newFoods
		for i, s := range stored {
			for _, pos := range s.Entries {
				refAt[pos] = refPrefix + newFoods[i].Ref
			}
		}
	}
	rows, err := tx.Query(ctx, `SELECT m.id, m.position, m.eaten_at, m.meal_tag, m.name, m.food_id, f.name, m.quantity, m.unit,
		m.energy, m.protein, m.fat, m.saturated_fat, m.trans_fat, m.carbohydrate, m.sugar, m.sodium, m.fiber, m.source, coalesce(m.note, '')
		FROM diet.meal_entries m LEFT JOIN diet.foods f ON f.id = m.food_id
		WHERE m.event_id = $1 AND m.voided_at IS NULL ORDER BY m.position, m.id`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e Entry
		var pos int
		var eatenAt time.Time
		dst := append([]any{&e.ID, &pos, &eatenAt, &e.MealTag, &e.Name, &e.FoodID, &e.FoodName, &e.Quantity, &e.Unit},
			nutrientDests(&e.Nutrients)...)
		dst = append(dst, &e.Source, &e.Note)
		if err := rows.Scan(dst...); err != nil {
			return nil, err
		}
		e.EatenAt = eatenAt.In(clock.Taipei()).Format(time.RFC3339)
		if ref, ok := refAt[pos]; ok && e.FoodID == nil {
			e.FoodRef = &ref
		}
		c.Entries = append(c.Entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	ids := make([]uuid.UUID, len(c.Entries))
	for i, e := range c.Entries {
		ids[i] = e.ID
	}
	comps, err := loadComponents(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	for i := range c.Entries {
		c.Entries[i].Components = componentsOf(comps, c.Entries[i].ID)
	}
	return json.Marshal(c)
}

// Validate 在確認前檢查：meal 事件至少要有一筆紀錄。
func (Module) Validate(ctx context.Context, tx pgx.Tx, _ uuid.UUID, ev events.Event) error {
	if ev.Kind == KindAmendment {
		return validateAmendmentEvent(ctx, tx, ev.ID)
	}
	if ev.Kind != KindMeal {
		return nil
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM diet.meal_entries WHERE event_id = $1 AND voided_at IS NULL`, ev.ID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return apperr.Invalid("entries", "飲食紀錄至少要有一筆")
	}
	return nil
}

// OnConfirm 依序處理新食物：勾選儲存的寫入食品資料庫，並把引用它的紀錄指向新食物；
// 未勾選的不寫入，引用它的紀錄保留份量、單位與營養，food_id 維持空值。
func (Module) OnConfirm(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ev events.Event) error {
	if ev.Kind == KindAmendment {
		return applyAmendments(ctx, tx, uid, ev.ID)
	}
	if ev.Kind != KindMeal {
		return nil
	}
	newFoods, stored, err := readDraftFoods(ctx, tx, ev.ID)
	if err != nil {
		return err
	}
	for i, s := range stored {
		if !newFoods[i].Save {
			continue
		}
		in := s.FoodInput
		// 寫入草稿時已補上查詢日期；這裡只補較早寫入、仍缺日期的草稿
		fillLookedUpAt(&in, ev.CreatedAt)
		id, err := CreateFoodTx(ctx, tx, uid, in)
		if err != nil {
			return prefixed(err, "new_foods["+itoa(i)+"].food")
		}
		if len(s.Entries) == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE diet.meal_entries SET food_id = $1
			WHERE event_id = $2 AND position = ANY($3) AND food_id IS NULL AND voided_at IS NULL`,
			id, ev.ID, s.Entries); err != nil {
			return err
		}
	}
	return nil
}

// msgQuantityPositive 是份量不為正數時的訊息；模型常在無法估計時給 0，所以指示它改給最小合理用量。
const msgQuantityPositive = "份量必須大於 0；無法估計時給最小合理用量（例如調味料 5 g）"

// fillLookedUpAt 在網路查詢的食品（web）沒有查詢日期時補上 at（UTC，截到秒）。
func fillLookedUpAt(in *FoodInput, at time.Time) {
	if in.Source == "web" && in.LookedUpAt == nil {
		t := at.UTC().Truncate(time.Second)
		in.LookedUpAt = &t
	}
}
