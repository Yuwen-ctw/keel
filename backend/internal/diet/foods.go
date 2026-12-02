package diet

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// ErrUnknownUnit 表示食物沒有這個單位。呼叫端以 errors.Is 判斷後，可改用自己的欄位路徑回報。
var ErrUnknownUnit = apperr.Invalid("unit", "這個食物沒有這個單位")

// 料理巢狀層數上限；寫入時已擋循環，這裡只是讀取時防止壞資料造成無窮遞迴。
const maxRecipeDepth = 32

// Unit 是換算單位：Name 等於 Amount 個基準單位。
type Unit struct {
	Name   string          `json:"name"`
	Amount decimal.Decimal `json:"amount"`
}

// Ingredient 是料理的食材：Quantity 個 Unit 的 FoodID。
type Ingredient struct {
	FoodID   uuid.UUID       `json:"food_id"`
	Quantity decimal.Decimal `json:"quantity"`
	Unit     string          `json:"unit"`
}

// IngredientView 是讀取時的食材，另帶食材名稱。
type IngredientView struct {
	FoodID   uuid.UUID       `json:"food_id"`
	Name     string          `json:"name"`
	Quantity decimal.Decimal `json:"quantity"`
	Unit     string          `json:"unit"`
}

// FoodInput 是新增或修改食物的輸入。Ingredients 只有 recipe 可有且至少一項；recipe 的 Nutrients 會被忽略。
// JSON 格式即 API 與草稿 new_foods[].food 的格式，以 DecodeFoodInput 解碼。
type FoodInput struct {
	Kind        string          `json:"kind"`
	Name        string          `json:"name"`
	Brand       string          `json:"brand"`
	BaseAmount  decimal.Decimal `json:"base_amount"`
	BaseUnit    string          `json:"base_unit"`
	Nutrients   Nutrients       `json:"nutrients"`
	Source      string          `json:"source"`
	SourceURLs  []string        `json:"source_urls"`
	LookedUpAt  *time.Time      `json:"looked_up_at"`
	Units       []Unit          `json:"units"`
	Ingredients []Ingredient    `json:"ingredients,omitempty"`
}

// Food 是食品資料庫的一筆食物；料理的 Nutrients 為即時計算值（對應 BaseAmount 個 BaseUnit）。
// Owner 為 me（我的食品）或 tfda（衛福部食品，唯讀）；Aliases、Category、Description 只有衛福部食品有值。
type Food struct {
	ID          uuid.UUID        `json:"id"`
	Kind        string           `json:"kind"`
	Name        string           `json:"name"`
	Brand       string           `json:"brand"`
	BaseAmount  decimal.Decimal  `json:"base_amount"`
	BaseUnit    string           `json:"base_unit"`
	Nutrients   Nutrients        `json:"nutrients"`
	Source      string           `json:"source"`
	SourceURLs  []string         `json:"source_urls"`
	LookedUpAt  *time.Time       `json:"looked_up_at"`
	Status      string           `json:"status"`
	Owner       string           `json:"owner"`
	Aliases     string           `json:"aliases"`
	Category    string           `json:"category"`
	Description string           `json:"description"`
	Units       []Unit           `json:"units"`
	Ingredients []IngredientView `json:"ingredients"`
}

// FoodService 管理食品資料庫。
type FoodService struct{ Pool *pgxpool.Pool }

// ToBase 把 qty 個 unit 換成基準單位數量。
func ToBase(f Food, qty decimal.Decimal, unit string) (decimal.Decimal, error) {
	if unit == f.BaseUnit {
		return qty, nil
	}
	for _, u := range f.Units {
		if u.Name == unit {
			return qty.Mul(u.Amount), nil
		}
	}
	return decimal.Zero, ErrUnknownUnit
}

// NutrientsFor 回傳 qty 個 unit 的營養素。
func NutrientsFor(f Food, qty decimal.Decimal, unit string) (Nutrients, error) {
	base, err := ToBase(f, qty, unit)
	if err != nil {
		return Nutrients{}, err
	}
	return f.Nutrients.ScaleRatio(base, f.BaseAmount), nil
}

var (
	foodKinds   = map[string]bool{"food": true, "recipe": true}
	foodSources = map[string]bool{"label": true, "official": true, "database": true, "estimate": true, "user": true}
)

// normalizeKind 把舊的種類（packaged 包裝食品、dish 外食）轉成 food，其餘原樣回傳。
func normalizeKind(k string) string {
	if k == "packaged" || k == "dish" {
		return "food"
	}
	return k
}

var errCycle = func() error { return apperr.Invalid("ingredients", "組合不能直接或間接包含自己") }

// validateFoodInput 檢查不需要資料庫的欄位規則。
func validateFoodInput(in FoodInput) error {
	if !foodKinds[in.Kind] {
		return apperr.Invalid("kind", "種類必須是 food 或 recipe")
	}
	if !foodSources[in.Source] {
		return apperr.Invalid("source", "來源不正確")
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(in.Name)); n < 1 || n > 100 {
		return apperr.Invalid("name", "名稱需為 1 到 100 字")
	}
	if !in.BaseAmount.IsPositive() {
		return apperr.Invalid("base_amount", "基準份量必須大於 0")
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(in.BaseUnit)); n < 1 || n > 20 {
		return apperr.Invalid("base_unit", "基準單位需為 1 到 20 字")
	}
	for i, u := range in.SourceURLs {
		// 參考網址會在食品頁渲染成連結，只接受 http、https
		if p, err := url.Parse(u); err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" || len(u) > 2048 {
			return apperr.Invalid("source_urls["+itoa(i)+"]", "參考網址必須是 http 或 https 網址")
		}
	}
	seen := map[string]bool{}
	for i, u := range in.Units {
		field := "units[" + itoa(i) + "]"
		name := strings.TrimSpace(u.Name)
		if n := utf8.RuneCountInString(name); n < 1 || n > 20 {
			return apperr.Invalid(field+".name", "單位名稱需為 1 到 20 字")
		}
		if name == strings.TrimSpace(in.BaseUnit) {
			return apperr.Invalid(field+".name", "換算單位不可與基準單位同名")
		}
		if seen[name] {
			return apperr.Invalid(field+".name", "換算單位名稱重複")
		}
		seen[name] = true
		if !u.Amount.IsPositive() {
			return apperr.Invalid(field+".amount", "換算數量必須大於 0")
		}
	}
	if in.Kind == "recipe" {
		if len(in.Ingredients) == 0 {
			return apperr.Invalid("ingredients", "組合至少要有一項食材")
		}
	} else if len(in.Ingredients) > 0 {
		return apperr.Invalid("ingredients", "只有組合可以有食材")
	}
	for i, g := range in.Ingredients {
		if !g.Quantity.IsPositive() {
			return apperr.Invalid("ingredients["+itoa(i)+"].quantity", "食材數量必須大於 0")
		}
	}
	return nil
}

func itoa(i int) string { return strconv.Itoa(i) }

// loadFood 載入食物；path 為目前遞迴路徑，用來防止壞資料造成循環。
func loadFood(ctx context.Context, tx pgx.Tx, id uuid.UUID, path map[uuid.UUID]bool) (Food, error) {
	if path[id] || len(path) >= maxRecipeDepth {
		return Food{}, errCycle()
	}
	f := Food{ID: id}
	n := &f.Nutrients
	dst := append([]any{&f.Kind, &f.Name, &f.Brand, &f.BaseAmount, &f.BaseUnit}, nutrientDests(n)...)
	var shared bool
	dst = append(dst, &f.Source, &f.SourceURLs, &f.LookedUpAt, &f.Status, &shared, &f.Aliases, &f.Category, &f.Description)
	err := tx.QueryRow(ctx, `SELECT kind, name, brand, base_amount, base_unit,
		energy, protein, fat, saturated_fat, trans_fat, carbohydrate, sugar, sodium, fiber,
		source, source_urls, looked_up_at, status, user_id IS NULL, aliases, category, description
		FROM diet.foods WHERE id = $1`, id).Scan(dst...)
	if errors.Is(err, pgx.ErrNoRows) {
		return Food{}, apperr.NotFound("找不到這個食物")
	}
	if err != nil {
		return Food{}, err
	}
	f.Owner = "me"
	if shared {
		f.Owner = "tfda"
	}
	rows, err := tx.Query(ctx, `SELECT name, amount FROM diet.food_units WHERE food_id = $1 ORDER BY name`, id)
	if err != nil {
		return Food{}, err
	}
	f.Units, f.Ingredients = []Unit{}, []IngredientView{} // JSON 一律輸出陣列
	for rows.Next() {
		var u Unit
		if err := rows.Scan(&u.Name, &u.Amount); err != nil {
			rows.Close()
			return Food{}, err
		}
		f.Units = append(f.Units, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Food{}, err
	}
	if f.Kind != "recipe" {
		return f, nil
	}

	rows, err = tx.Query(ctx, `SELECT i.ingredient_id, g.name, i.quantity, i.unit
		FROM diet.recipe_ingredients i JOIN diet.foods g ON g.id = i.ingredient_id
		WHERE i.recipe_id = $1 ORDER BY i.position`, id)
	if err != nil {
		return Food{}, err
	}
	for rows.Next() {
		var v IngredientView
		if err := rows.Scan(&v.FoodID, &v.Name, &v.Quantity, &v.Unit); err != nil {
			rows.Close()
			return Food{}, err
		}
		f.Ingredients = append(f.Ingredients, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Food{}, err
	}

	// 料理營養 = 食材加總，對應 BaseAmount 個 BaseUnit。
	path[id] = true
	defer delete(path, id)
	var total Nutrients
	for _, v := range f.Ingredients {
		sub, err := loadFood(ctx, tx, v.FoodID, path)
		if err != nil {
			return Food{}, err
		}
		nu, err := NutrientsFor(sub, v.Quantity, v.Unit)
		if err != nil {
			return Food{}, err
		}
		total = total.Add(nu)
	}
	f.Nutrients = total
	return f, nil
}

func nutrientDests(n *Nutrients) []any {
	ps := n.Fields()
	out := make([]any, len(ps))
	for i, p := range ps {
		out[i] = p
	}
	return out
}

// LoadFoodTx 在交易內載入食物（含換算單位與食材；料理的營養為即時計算）。
func LoadFoodTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Food, error) {
	return loadFood(ctx, tx, id, map[uuid.UUID]bool{})
}

// checkIngredients 在使用者的交易內逐一確認食材：必須是自己的或衛福部的（RLS 只看得到這兩種）、使用中，且單位有效。
func checkIngredients(ctx context.Context, tx pgx.Tx, selfID uuid.UUID, in FoodInput, existing map[uuid.UUID]bool) error {
	for i, g := range in.Ingredients {
		field := "ingredients[" + itoa(i) + "]"
		food, err := LoadFoodTx(ctx, tx, g.FoodID)
		var ae *apperr.Error
		if errors.As(err, &ae) && ae.Code == "not_found" {
			return apperr.Invalid(field+".food_id", "找不到這個食材")
		}
		if errors.Is(err, ErrUnknownUnit) {
			return apperr.Invalid(field+".unit", "這個食材沒有這個單位")
		}
		if err != nil {
			return err
		}
		if food.Status != "active" && !existing[g.FoodID] {
			return apperr.Invalid(field+".food_id", "已封存的食物不能當食材")
		}
		if _, err := ToBase(food, g.Quantity, g.Unit); err != nil {
			return apperr.Invalid(field+".unit", "這個食材沒有這個單位")
		}
	}
	return checkNoCycle(ctx, tx, selfID, in.Ingredients)
}

// checkNoCycle 從各食材沿料理關係往下走，走到 selfID 就是循環。
func checkNoCycle(ctx context.Context, tx pgx.Tx, selfID uuid.UUID, ings []Ingredient) error {
	visited := map[uuid.UUID]bool{}
	stack := make([]uuid.UUID, 0, len(ings))
	for _, g := range ings {
		stack = append(stack, g.FoodID)
	}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == selfID {
			return errCycle()
		}
		if visited[cur] {
			continue
		}
		visited[cur] = true
		rows, err := tx.Query(ctx, `SELECT ingredient_id FROM diet.recipe_ingredients WHERE recipe_id = $1`, cur)
		if err != nil {
			return err
		}
		for rows.Next() {
			var next uuid.UUID
			if err := rows.Scan(&next); err != nil {
				rows.Close()
				return err
			}
			stack = append(stack, next)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// deleteChildren 清掉換算單位與食材，之後由 insertChildren 重寫。
func deleteChildren(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if _, err := tx.Exec(ctx, `DELETE FROM diet.food_units WHERE food_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM diet.recipe_ingredients WHERE recipe_id = $1`, id); err != nil {
		return err
	}
	return nil
}

func insertChildren(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID, in FoodInput) error {
	for _, u := range in.Units {
		if _, err := tx.Exec(ctx, `INSERT INTO diet.food_units (food_id, user_id, name, amount) VALUES ($1, $2, $3, $4)`,
			id, uid, strings.TrimSpace(u.Name), u.Amount); err != nil {
			return err
		}
	}
	for i, g := range in.Ingredients {
		if _, err := tx.Exec(ctx, `INSERT INTO diet.recipe_ingredients (recipe_id, user_id, position, ingredient_id, quantity, unit)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, uid, i, g.FoodID, g.Quantity, g.Unit); err != nil {
			return err
		}
	}
	return nil
}

// foodNutrients 料理的營養素欄位維持 0。
func foodNutrients(in FoodInput) Nutrients {
	if in.Kind == "recipe" {
		return Nutrients{}
	}
	return in.Nutrients
}

func urls(in FoodInput) []string {
	if in.SourceURLs == nil {
		return []string{}
	}
	return in.SourceURLs
}

// CreateFoodTx 在交易內新增食物並回傳 id。
func CreateFoodTx(ctx context.Context, tx pgx.Tx, uid uuid.UUID, in FoodInput) (uuid.UUID, error) {
	in.Kind = normalizeKind(in.Kind)
	if err := validateFoodInput(in); err != nil {
		return uuid.Nil, err
	}
	if err := checkIngredients(ctx, tx, uuid.Nil, in, nil); err != nil {
		return uuid.Nil, err
	}
	n := foodNutrients(in)
	args := append([]any{uid, in.Kind, strings.TrimSpace(in.Name), strings.TrimSpace(in.Brand), in.BaseAmount, strings.TrimSpace(in.BaseUnit)}, nutrientValues(n)...)
	args = append(args, in.Source, urls(in), in.LookedUpAt)
	var id uuid.UUID
	err := tx.QueryRow(ctx, `INSERT INTO diet.foods (user_id, kind, name, brand, base_amount, base_unit,
		energy, protein, fat, saturated_fat, trans_fat, carbohydrate, sugar, sodium, fiber,
		source, source_urls, looked_up_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18) RETURNING id`, args...).Scan(&id)
	if err != nil {
		return uuid.Nil, err
	}
	if err := insertChildren(ctx, tx, uid, id, in); err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

func nutrientValues(n Nutrients) []any {
	ps := n.Fields()
	out := make([]any, len(ps))
	for i, p := range ps {
		out[i] = *p
	}
	return out
}

// UpdateFoodTx 在交易內整筆取代食物（換算單位與食材也整批取代）。
// fromLookup 為 false 時來源一律設為 user；為 true 時保留輸入的來源。
func UpdateFoodTx(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID, in FoodInput, fromLookup bool) (Food, error) {
	if !fromLookup {
		in.Source = "user"
	}
	in.Kind = normalizeKind(in.Kind)
	if err := validateFoodInput(in); err != nil {
		return Food{}, err
	}
	var oldBase string
	err := tx.QueryRow(ctx, `SELECT base_unit FROM diet.foods WHERE id = $1 AND user_id IS NOT NULL`, id).Scan(&oldBase)
	if errors.Is(err, pgx.ErrNoRows) {
		return Food{}, apperr.NotFound("找不到這個食物")
	}
	if err != nil {
		return Food{}, err
	}
	if err := checkUnitsStillUsable(ctx, tx, id, oldBase, in); err != nil {
		return Food{}, err
	}
	existing, err := existingIngredientIDs(ctx, tx, id)
	if err != nil {
		return Food{}, err
	}
	if err := checkIngredients(ctx, tx, id, in, existing); err != nil {
		return Food{}, err
	}
	// 先清掉換算單位，避免新的基準單位與舊單位同名時觸發檢查。
	if err := deleteChildren(ctx, tx, id); err != nil {
		return Food{}, err
	}
	n := foodNutrients(in)
	args := append([]any{id, in.Kind, strings.TrimSpace(in.Name), strings.TrimSpace(in.Brand), in.BaseAmount, strings.TrimSpace(in.BaseUnit)}, nutrientValues(n)...)
	args = append(args, in.Source, urls(in), in.LookedUpAt)
	if _, err := tx.Exec(ctx, `UPDATE diet.foods SET kind=$2, name=$3, brand=$4, base_amount=$5, base_unit=$6,
		energy=$7, protein=$8, fat=$9, saturated_fat=$10, trans_fat=$11, carbohydrate=$12, sugar=$13, sodium=$14, fiber=$15,
		source=$16, source_urls=$17, looked_up_at=$18, updated_at=now() WHERE id=$1`, args...); err != nil {
		return Food{}, err
	}
	if err := insertChildren(ctx, tx, uid, id, in); err != nil {
		return Food{}, err
	}
	return LoadFoodTx(ctx, tx, id)
}

// ArchiveFoodTx 在交易內封存食物；已封存的重複封存不報錯。
func ArchiveFoodTx(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID) error {
	tag, err := tx.Exec(ctx, `UPDATE diet.foods SET status = 'archived', updated_at = now() WHERE id = $1 AND user_id IS NOT NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound("找不到這個食物")
	}
	return nil
}

// Create 新增食物。
func (s *FoodService) Create(ctx context.Context, uid uuid.UUID, in FoodInput) (Food, error) {
	var out Food
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		id, err := CreateFoodTx(ctx, tx, uid, in)
		if err != nil {
			return err
		}
		out, err = LoadFoodTx(ctx, tx, id)
		return err
	})
	return out, err
}

// Update 整筆取代食物，來源設為 user。
func (s *FoodService) Update(ctx context.Context, uid, id uuid.UUID, in FoodInput) (Food, error) {
	return s.update(ctx, uid, id, in, false)
}

// UpdateFromLookup 同 Update，但保留輸入的來源（重新查詢營養資料時使用）。
func (s *FoodService) UpdateFromLookup(ctx context.Context, uid, id uuid.UUID, in FoodInput) (Food, error) {
	return s.update(ctx, uid, id, in, true)
}

func (s *FoodService) update(ctx context.Context, uid, id uuid.UUID, in FoodInput, fromLookup bool) (Food, error) {
	var out Food
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		out, err = UpdateFoodTx(ctx, tx, uid, id, in, fromLookup)
		return err
	})
	return out, err
}

// foodDeleteChecks 依序檢查食物是否仍被使用；已捨棄草稿的紀錄不算（刪除時 food_id 設為空）。
var foodDeleteChecks = []struct{ sql, msg string }{
	{`SELECT EXISTS (SELECT 1 FROM diet.recipe_ingredients WHERE ingredient_id = $1)`, "有組合使用此食物，無法刪除"},
	{`SELECT EXISTS (SELECT 1 FROM diet.meal_entries m JOIN core.events e ON e.id = m.event_id
		WHERE m.food_id = $1 AND e.status = 'confirmed')`, "已有紀錄使用此食物，無法刪除"},
	{`SELECT EXISTS (SELECT 1 FROM diet.meal_entries m JOIN core.events e ON e.id = m.event_id
		WHERE m.food_id = $1 AND e.status = 'draft')`, "有草稿使用此食物，請先確認或捨棄草稿"},
	{`SELECT EXISTS (SELECT 1 FROM diet.meal_entry_components c
		JOIN diet.meal_entries m ON m.id = c.entry_id JOIN core.events e ON e.id = m.event_id
		WHERE c.food_id = $1 AND e.status <> 'discarded')`, "此食物正在被飲食紀錄的明細使用，無法刪除"},
}

// Delete 刪除沒有被使用的食物，連同它的換算單位與（料理的）食材。
func (s *FoodService) Delete(ctx context.Context, uid, id uuid.UUID) error {
	return db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM diet.foods WHERE id = $1 AND user_id IS NOT NULL FOR UPDATE)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return apperr.NotFound("找不到這個食物")
		}
		for _, c := range foodDeleteChecks {
			var used bool
			if err := tx.QueryRow(ctx, c.sql, id).Scan(&used); err != nil {
				return err
			}
			if used {
				return apperr.Conflict(c.msg)
			}
		}
		for _, q := range []string{
			`UPDATE diet.meal_entries m SET food_id = NULL FROM core.events e
				WHERE e.id = m.event_id AND e.status = 'discarded' AND m.food_id = $1`,
			`UPDATE diet.meal_entry_components c SET food_id = NULL FROM diet.meal_entries m JOIN core.events e ON e.id = m.event_id
				WHERE m.id = c.entry_id AND e.status = 'discarded' AND c.food_id = $1`,
			`DELETE FROM diet.food_units WHERE food_id = $1`,
			`DELETE FROM diet.recipe_ingredients WHERE recipe_id = $1`,
			`DELETE FROM diet.foods WHERE id = $1`,
		} {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				var pe *pgconn.PgError
				if errors.As(err, &pe) && pe.Code == "23503" {
					return apperr.Conflict("此食物正在使用中，無法刪除")
				}
				return err
			}
		}
		return nil
	})
}

// UnarchiveFoodTx 在交易內解除封存食物；使用中的重複解封不報錯。
func UnarchiveFoodTx(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID) error {
	tag, err := tx.Exec(ctx, `UPDATE diet.foods SET status = 'active', updated_at = now() WHERE id = $1 AND user_id IS NOT NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound("找不到這個食物")
	}
	return nil
}

// Unarchive 解除封存食物。
func (s *FoodService) Unarchive(ctx context.Context, uid, id uuid.UUID) error {
	return db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return UnarchiveFoodTx(ctx, tx, uid, id)
	})
}

// Archive 封存食物。
func (s *FoodService) Archive(ctx context.Context, uid, id uuid.UUID) error {
	return db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return ArchiveFoodTx(ctx, tx, uid, id)
	})
}

// Get 取得一筆食物（含已封存）。
func (s *FoodService) Get(ctx context.Context, uid, id uuid.UUID) (Food, error) {
	var out Food
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		out, err = LoadFoodTx(ctx, tx, id)
		return err
	})
	return out, err
}

var searchScopes = map[string]bool{"mine": true, "all": true, "tfda": true}

// FoodPage 是一頁搜尋結果；HasMore 表示之後還有符合的食物。
type FoodPage struct {
	Foods   []Food
	HasMore bool
}

// Search 依關鍵字搜尋使用中的食物（不分大小寫）：名稱或品牌包含關鍵字，或關鍵字包含名稱（查「清燉牛肉麵」找到「牛肉麵」）；
// 範圍含衛福部食品時，俗名包含關鍵字也算相符。
// 排序分層：名稱與關鍵字完全相同 → 我的且名稱包含關鍵字 → 名稱以關鍵字開頭 → 名稱包含關鍵字 → 其他符合；
// 同層內我的在前、名稱長度與關鍵字越接近越前面、衛福部平均值在個別樣品前，再依名稱；
// 第 2 層內名稱開頭符合的排在其他之前（與 mine 範圍一致）。
// q 為空則依名稱列出全部。scope 為 mine（預設，我的食品與組合）、all（含衛福部）或 tfda（只查衛福部）。
func (s *FoodService) Search(ctx context.Context, uid uuid.UUID, q string, limit int, scope string) ([]Food, error) {
	p, err := s.SearchPage(ctx, uid, q, limit, 0, scope, "")
	return p.Foods, err
}

// foodTags 是食品列表的來源標籤；web 為網路查詢（official、database），recipe 為組合，其他對應 source。
var foodTags = map[string]bool{"web": true, "label": true, "estimate": true, "user": true, "tfda": true, "recipe": true}

// SearchPage 同 Search，從第 offset 筆起取一頁。tag 為來源標籤（空字串不篩選）：
// tfda 等同 scope=tfda；其他標籤只查我的食品（忽略 scope），recipe 只比對組合，其餘只比對 kind=food。
func (s *FoodService) SearchPage(ctx context.Context, uid uuid.UUID, q string, limit, offset int, scope, tag string) (FoodPage, error) {
	if scope == "" {
		scope = "mine"
	}
	if !searchScopes[scope] {
		return FoodPage{Foods: []Food{}}, apperr.Invalid("scope", "scope 必須是 mine、all 或 tfda")
	}
	if tag != "" && !foodTags[tag] {
		return FoodPage{Foods: []Food{}}, apperr.Invalid("tag", "tag 必須是 web、label、estimate、user、tfda 或 recipe")
	}
	switch tag {
	case "":
	case "tfda":
		scope, tag = "tfda", ""
	default:
		scope = "mine"
	}
	return s.search(ctx, uid, "active", scope, tag, q, limit, offset)
}

// ListArchived 同 Search（範圍 mine），但只列已封存的食物。
func (s *FoodService) ListArchived(ctx context.Context, uid uuid.UUID, q string, limit int) ([]Food, error) {
	p, err := s.ListArchivedPage(ctx, uid, q, limit, 0)
	return p.Foods, err
}

// ListArchivedPage 同 ListArchived，從第 offset 筆起取一頁。
func (s *FoodService) ListArchivedPage(ctx context.Context, uid uuid.UUID, q string, limit, offset int) (FoodPage, error) {
	return s.search(ctx, uid, "archived", "mine", "", q, limit, offset)
}

func (s *FoodService) search(ctx context.Context, uid uuid.UUID, status, scope, tag, q string, limit, offset int) (FoodPage, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	q = strings.TrimSpace(q)
	page := FoodPage{Foods: []Food{}}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		// 多取一筆只用來判斷 HasMore。
		rows, err := tx.Query(ctx, `SELECT id FROM diet.foods
			WHERE status = $3
			  AND CASE $4 WHEN 'mine' THEN user_id IS NOT NULL WHEN 'tfda' THEN user_id IS NULL ELSE true END
			  AND ($6 = '' OR ($6 = 'recipe' AND kind = 'recipe')
			       OR ($6 = 'web' AND kind = 'food' AND source IN ('official', 'database'))
			       OR (kind = 'food' AND source = $6))
			  AND ($1 = '' OR strpos(lower(name), lower($1)) > 0 OR strpos(lower(brand), lower($1)) > 0
			       OR strpos(lower($1), lower(name)) > 0
			       OR ($4 <> 'mine' AND strpos(lower(aliases), lower($1)) > 0))
			ORDER BY lower(name) = lower($1) DESC,
			  ($1 <> '' AND user_id IS NOT NULL AND strpos(lower(name), lower($1)) > 0) DESC,
			  ($1 <> '' AND starts_with(lower(name), lower($1))) DESC,
			  ($1 <> '' AND strpos(lower(name), lower($1)) > 0) DESC,
			  user_id IS NULL,
			  CASE WHEN $1 = '' THEN 0 ELSE abs(length(name) - length($1)) END,
			  name LIKE '%平均值' DESC, name, id
			LIMIT $2 + 1 OFFSET $5`, q, limit, status, scope, offset, tag)
		if err != nil {
			return err
		}
		var ids []uuid.UUID
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(ids) > limit {
			page.HasMore = true
			ids = ids[:limit]
		}
		for _, id := range ids {
			f, err := LoadFoodTx(ctx, tx, id)
			if err != nil {
				return err
			}
			page.Foods = append(page.Foods, f)
		}
		return nil
	})
	return page, err
}

// existingIngredientIDs 回傳料理目前已有的食材 id；已封存的舊食材修改料理時不必重新檢查。
func existingIngredientIDs(ctx context.Context, tx pgx.Tx, recipeID uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := tx.Query(ctx, `SELECT ingredient_id FROM diet.recipe_ingredients WHERE recipe_id = $1`, recipeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// checkUnitsStillUsable 確認料理與飲食紀錄正在使用的單位，在新的基準單位與換算單位中仍然存在。
func checkUnitsStillUsable(ctx context.Context, tx pgx.Tx, id uuid.UUID, oldBase string, in FoodInput) error {
	valid := map[string]bool{strings.TrimSpace(in.BaseUnit): true}
	for _, u := range in.Units {
		valid[strings.TrimSpace(u.Name)] = true
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT ri.unit, r.name FROM diet.recipe_ingredients ri
		JOIN diet.foods r ON r.id = ri.recipe_id WHERE ri.ingredient_id = $1 ORDER BY r.name`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var unit, recipe string
		if err := rows.Scan(&unit, &recipe); err != nil {
			return err
		}
		if !valid[unit] {
			field := "units"
			if unit == oldBase {
				field = "base_unit"
			}
			return apperr.Invalid(field, "此單位「"+unit+"」已被組合「"+recipe+"」使用")
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	// 引用此食物、未作廢的飲食紀錄（含草稿，確認時會依食品資料庫重算）使用的單位也必須保留。
	mrows, err := tx.Query(ctx, `SELECT m.unit, count(*) FROM diet.meal_entries m
		JOIN core.events ev ON ev.id = m.event_id
		WHERE m.food_id = $1 AND m.voided_at IS NULL AND m.unit IS NOT NULL AND ev.status IN ('draft', 'confirmed')
		GROUP BY m.unit ORDER BY m.unit`, id)
	if err != nil {
		return err
	}
	defer mrows.Close()
	for mrows.Next() {
		var unit string
		var n int
		if err := mrows.Scan(&unit, &n); err != nil {
			return err
		}
		if !valid[unit] {
			field := "units"
			if unit == oldBase {
				field = "base_unit"
			}
			return apperr.Invalid(field, "此單位「"+unit+"」已被 "+itoa(n)+" 筆飲食紀錄使用")
		}
	}
	return mrows.Err()
}

// requireOwnFoodTx 確認食物存在且是自己的；衛福部食品與他人的食品都回 not_found。供寫入與用量相關的操作使用。
func requireOwnFoodTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM diet.foods WHERE id = $1 AND user_id IS NOT NULL)`, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return apperr.NotFound("找不到這個食物")
	}
	return nil
}

// FromComponentsInput 是把拆解明細存成組合的輸入；base_amount 省略為 1、base_unit 省略為「份」。
type FromComponentsInput struct {
	Name       string           `json:"name"`
	BaseAmount decimal.Decimal  `json:"base_amount"`
	BaseUnit   string           `json:"base_unit"`
	Components []ComponentInput `json:"components"`
}

// CreateFromComponents 在同一個交易內把明細存成組合：有 food_id 的項目直接成為食材；
// 沒有 food_id 的項目先建立為我的食品（基準份量與單位等於該項用量），再成為食材。任一步失敗都不留下資料。
func (s *FoodService) CreateFromComponents(ctx context.Context, uid uuid.UUID, in FromComponentsInput) (Food, error) {
	if len(in.Components) == 0 {
		return Food{}, apperr.Invalid("components", "至少要有一項明細")
	}
	if in.BaseAmount.IsZero() {
		in.BaseAmount = decimal.NewFromInt(1)
	}
	if strings.TrimSpace(in.BaseUnit) == "" {
		in.BaseUnit = "份"
	}
	var out Food
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		// 先整批驗證明細（欄位錯誤指向 components[i].<field>），通過後才寫入。
		rows, _, err := buildComponents(ctx, tx, foodCache{}, "components", in.Components, componentOpts{archivedMsg: "已封存的食物不能加入組合"})
		if err != nil {
			return err
		}
		ings := make([]Ingredient, 0, len(rows))
		for _, r := range rows {
			if r.foodID != nil {
				ings = append(ings, Ingredient{FoodID: *r.foodID, Quantity: r.quantity, Unit: r.unit})
				continue
			}
			id, err := CreateFoodTx(ctx, tx, uid, FoodInput{Kind: "food", Name: r.name, BaseAmount: r.quantity,
				BaseUnit: r.unit, Nutrients: r.nutrients, Source: r.source})
			if err != nil {
				return err
			}
			ings = append(ings, Ingredient{FoodID: id, Quantity: r.quantity, Unit: r.unit})
		}
		id, err := CreateFoodTx(ctx, tx, uid, FoodInput{Kind: "recipe", Name: in.Name, BaseAmount: in.BaseAmount,
			BaseUnit: in.BaseUnit, Source: "user", Ingredients: ings})
		if err != nil {
			return err
		}
		out, err = LoadFoodTx(ctx, tx, id)
		return err
	})
	return out, err
}
