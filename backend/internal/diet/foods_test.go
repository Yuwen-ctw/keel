package diet_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/diet"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func newFoodEnv(t *testing.T) (*diet.FoodService, uuid.UUID, context.Context, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	return &diet.FoodService{Pool: pool}, testdb.NewUser(t, pool), context.Background(), pool
}

func mustCreate(t *testing.T, s *diet.FoodService, ctx context.Context, uid uuid.UUID, in diet.FoodInput) diet.Food {
	t.Helper()
	f, err := s.Create(ctx, uid, in)
	testdb.Require(t, err == nil, "create %s: %v", in.Name, err)
	return f
}

func canned() diet.FoodInput {
	return diet.FoodInput{
		Kind: "packaged", Name: "肉醬罐頭", Brand: "好食", BaseAmount: dec("100"), BaseUnit: "g",
		Nutrients: diet.Nutrients{Energy: dec("210")}, Source: "label",
		Units: []diet.Unit{{Name: "罐", Amount: dec("170")}, {Name: "份", Amount: dec("85")}},
	}
}

func noodle() diet.FoodInput {
	return diet.FoodInput{
		Kind: "packaged", Name: "麵線", BaseAmount: dec("100"), BaseUnit: "g",
		Nutrients: diet.Nutrients{Energy: dec("350")}, Source: "label",
		Units: []diet.Unit{{Name: "把", Amount: dec("90")}},
	}
}

func recipeIn(name, baseAmount string, ings ...diet.Ingredient) diet.FoodInput {
	return diet.FoodInput{Kind: "recipe", Name: name, BaseAmount: dec(baseAmount), BaseUnit: "碗",
		Source: "user", Ingredients: ings}
}

func invalidField(t *testing.T, err error, field string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid" || ae.Field != field {
		t.Fatalf("want invalid(%s), got %v", field, err)
	}
}

func TestFood_CreatePackagedWithUnits(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	f := mustCreate(t, s, ctx, uid, canned())
	got, err := s.Get(ctx, uid, f.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	if len(got.Units) != 2 || got.Brand != "好食" {
		t.Fatalf("got %+v", got)
	}
	n, err := diet.NutrientsFor(got, dec("1"), "罐")
	testdb.Require(t, err == nil, "nutrients: %v", err)
	if !n.Energy.Equal(dec("357")) {
		t.Fatalf("energy %s", n.Energy)
	}
	base, err := diet.ToBase(got, dec("50"), "g")
	if err != nil || !base.Equal(dec("50")) {
		t.Fatalf("base %s %v", base, err)
	}
}

func TestFood_UnknownUnit(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	f := mustCreate(t, s, ctx, uid, canned())
	_, err := diet.NutrientsFor(f, dec("1"), "盒")
	if !errors.Is(err, diet.ErrUnknownUnit) {
		t.Fatalf("got %v", err)
	}
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid" {
		t.Fatalf("got %v", err)
	}
}

func TestFood_UnitNameEqualsBaseRejected(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	in := canned()
	in.Units = append(in.Units, diet.Unit{Name: "g", Amount: dec("1")})
	_, err := s.Create(ctx, uid, in)
	invalidField(t, err, "units[2].name")
}

func TestFood_ValidationRejects(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	cases := map[string]struct {
		mut   func(*diet.FoodInput)
		field string
	}{
		"kind":        {func(i *diet.FoodInput) { i.Kind = "x" }, "kind"},
		"source":      {func(i *diet.FoodInput) { i.Source = "x" }, "source"},
		"name":        {func(i *diet.FoodInput) { i.Name = "  " }, "name"},
		"base_amount": {func(i *diet.FoodInput) { i.BaseAmount = dec("0") }, "base_amount"},
		"base_unit":   {func(i *diet.FoodInput) { i.BaseUnit = "" }, "base_unit"},
		"unit amount": {func(i *diet.FoodInput) { i.Units[0].Amount = dec("0") }, "units[0].amount"},
		"unit empty":  {func(i *diet.FoodInput) { i.Units[0].Name = "" }, "units[0].name"},
		"unit dup":    {func(i *diet.FoodInput) { i.Units[1].Name = "罐" }, "units[1].name"},
		"ingredients on packaged": {func(i *diet.FoodInput) {
			i.Ingredients = []diet.Ingredient{{FoodID: uuid.New(), Quantity: dec("1"), Unit: "g"}}
		}, "ingredients"},
	}
	for name, c := range cases {
		in := canned()
		c.mut(&in)
		_, err := s.Create(ctx, uid, in)
		if err == nil {
			t.Fatalf("%s: should fail", name)
		}
		invalidField(t, err, c.field)
	}
	_, err := s.Create(ctx, uid, recipeIn("空料理", "1"))
	invalidField(t, err, "ingredients")
	var ae *apperr.Error
	if errors.As(err, &ae); ae.Message != "組合至少要有一項食材" {
		t.Fatalf("message %q", ae.Message)
	}
}

func mustSpaghetti(t *testing.T, s *diet.FoodService, ctx context.Context, uid uuid.UUID, base string) (diet.Food, diet.Food, diet.Food) {
	can := mustCreate(t, s, ctx, uid, canned())
	nd := mustCreate(t, s, ctx, uid, noodle())
	r := mustCreate(t, s, ctx, uid, recipeIn("肉醬麵", base,
		diet.Ingredient{FoodID: can.ID, Quantity: dec("0.5"), Unit: "罐"},
		diet.Ingredient{FoodID: nd.ID, Quantity: dec("1"), Unit: "把"}))
	return can, nd, r
}

func TestRecipe_Nutrients(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	_, _, r := mustSpaghetti(t, s, ctx, uid, "1")
	got, err := s.Get(ctx, uid, r.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	if !got.Nutrients.Energy.Equal(dec("493.5")) {
		t.Fatalf("energy %s", got.Nutrients.Energy)
	}
	if len(got.Ingredients) != 2 || got.Ingredients[0].Name != "肉醬罐頭" {
		t.Fatalf("ingredients %+v", got.Ingredients)
	}
}

func TestRecipe_YieldDividesTotal(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	_, _, r := mustSpaghetti(t, s, ctx, uid, "4")
	got, err := s.Get(ctx, uid, r.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	if !got.Nutrients.Energy.Equal(dec("493.5")) {
		t.Fatalf("total %s", got.Nutrients.Energy)
	}
	n, err := diet.NutrientsFor(got, dec("1"), "碗")
	testdb.Require(t, err == nil, "nutrients: %v", err)
	if !n.Energy.Equal(dec("123.375")) {
		t.Fatalf("energy %s", n.Energy)
	}
}

func TestRecipe_NestedNutrients(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	can := mustCreate(t, s, ctx, uid, canned())
	nd := mustCreate(t, s, ctx, uid, noodle())
	sauce := mustCreate(t, s, ctx, uid, recipeIn("自製肉醬", "2",
		diet.Ingredient{FoodID: can.ID, Quantity: dec("1"), Unit: "罐"})) // 357 / 2 份
	main := mustCreate(t, s, ctx, uid, recipeIn("肉醬麵", "1",
		diet.Ingredient{FoodID: sauce.ID, Quantity: dec("1"), Unit: "碗"},
		diet.Ingredient{FoodID: nd.ID, Quantity: dec("1"), Unit: "把"}))
	got, err := s.Get(ctx, uid, main.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	if !got.Nutrients.Energy.Equal(dec("493.5")) { // 178.5 + 315
		t.Fatalf("energy %s", got.Nutrients.Energy)
	}
}

func TestRecipe_RejectsCycle(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	can := mustCreate(t, s, ctx, uid, canned())
	a := mustCreate(t, s, ctx, uid, recipeIn("A", "1", diet.Ingredient{FoodID: can.ID, Quantity: dec("1"), Unit: "罐"}))
	b := mustCreate(t, s, ctx, uid, recipeIn("B", "1", diet.Ingredient{FoodID: a.ID, Quantity: dec("1"), Unit: "碗"}))
	// A 改成含 B：A -> B -> A
	_, err := s.Update(ctx, uid, a.ID, recipeIn("A", "1", diet.Ingredient{FoodID: b.ID, Quantity: dec("1"), Unit: "碗"}))
	invalidField(t, err, "ingredients")
	// 直接包含自己
	_, err = s.Update(ctx, uid, a.ID, recipeIn("A", "1", diet.Ingredient{FoodID: a.ID, Quantity: dec("1"), Unit: "碗"}))
	invalidField(t, err, "ingredients")
}

func TestRecipe_IngredientChangeReflects(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	_, nd, r := mustSpaghetti(t, s, ctx, uid, "1")
	in := noodle()
	in.Nutrients.Energy = dec("400")
	_, err := s.Update(ctx, uid, nd.ID, in)
	testdb.Require(t, err == nil, "update: %v", err)
	got, err := s.Get(ctx, uid, r.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	if !got.Nutrients.Energy.Equal(dec("538.5")) { // 178.5 + 360
		t.Fatalf("energy %s", got.Nutrients.Energy)
	}
}

func TestRecipe_IngredientRules(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	can := mustCreate(t, s, ctx, uid, canned())
	// 單位對食材無效
	_, err := s.Create(ctx, uid, recipeIn("R", "1", diet.Ingredient{FoodID: can.ID, Quantity: dec("1"), Unit: "盒"}))
	invalidField(t, err, "ingredients[0].unit")
	// 數量需大於 0
	_, err = s.Create(ctx, uid, recipeIn("R", "1", diet.Ingredient{FoodID: can.ID, Quantity: dec("0"), Unit: "罐"}))
	invalidField(t, err, "ingredients[0].quantity")
	// 他人的食物
	other := testdb.NewUser(t, pool)
	theirs := mustCreate(t, s, ctx, other, canned())
	_, err = s.Create(ctx, uid, recipeIn("R", "1", diet.Ingredient{FoodID: theirs.ID, Quantity: dec("1"), Unit: "罐"}))
	invalidField(t, err, "ingredients[0].food_id")
	// 不存在
	_, err = s.Create(ctx, uid, recipeIn("R", "1", diet.Ingredient{FoodID: uuid.New(), Quantity: dec("1"), Unit: "罐"}))
	invalidField(t, err, "ingredients[0].food_id")
	// 已封存
	testdb.Require(t, s.Archive(ctx, uid, can.ID) == nil, "archive")
	_, err = s.Create(ctx, uid, recipeIn("R", "1", diet.Ingredient{FoodID: can.ID, Quantity: dec("1"), Unit: "罐"}))
	invalidField(t, err, "ingredients[0].food_id")
}

func TestFood_UpdateMarksUserSource(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	f := mustCreate(t, s, ctx, uid, canned())
	in := canned()
	in.Nutrients.Energy = dec("200")
	in.Units = []diet.Unit{{Name: "盒", Amount: dec("300")}}
	got, err := s.Update(ctx, uid, f.ID, in)
	testdb.Require(t, err == nil, "update: %v", err)
	if got.Source != "user" || !got.Nutrients.Energy.Equal(dec("200")) || len(got.Units) != 1 || got.Units[0].Name != "盒" {
		t.Fatalf("got %+v", got)
	}
	in.Source = "web"
	got, err = s.UpdateFromLookup(ctx, uid, f.ID, in)
	testdb.Require(t, err == nil, "lookup: %v", err)
	if got.Source != "web" {
		t.Fatalf("source %s", got.Source)
	}
	_, err = s.Update(ctx, uid, uuid.New(), in)
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "not_found" {
		t.Fatalf("got %v", err)
	}
}

func TestFood_SearchByBrand(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	f := mustCreate(t, s, ctx, uid, canned())
	nd := mustCreate(t, s, ctx, uid, noodle())
	res, err := s.Search(ctx, uid, "好食", 10, "mine")
	testdb.Require(t, err == nil, "search: %v", err)
	if len(res) != 1 || res[0].ID != f.ID {
		t.Fatalf("got %+v", res)
	}
	res, _ = s.Search(ctx, uid, "麵", 10, "mine")
	if len(res) != 1 || res[0].ID != nd.ID {
		t.Fatalf("got %+v", res)
	}
	testdb.Require(t, s.Archive(ctx, uid, f.ID) == nil, "archive")
	res, _ = s.Search(ctx, uid, "好食", 10, "mine")
	if len(res) != 0 {
		t.Fatalf("archived should be hidden: %+v", res)
	}
	got, err := s.Get(ctx, uid, f.ID)
	if err != nil || got.Status != "archived" {
		t.Fatalf("get archived: %v %+v", err, got)
	}
}

func TestFood_Isolation(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	f := mustCreate(t, s, ctx, uid, canned())
	other := testdb.NewUser(t, pool)
	_, err := s.Get(ctx, other, f.ID)
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "not_found" {
		t.Fatalf("got %v", err)
	}
	if err := s.Archive(ctx, other, f.ID); err == nil {
		t.Fatal("other user archive should fail")
	}
}

func TestFood_TxVersions(t *testing.T) {
	_, uid, ctx, pool := newFoodEnv(t)
	err := db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		id, err := diet.CreateFoodTx(ctx, tx, uid, canned())
		if err != nil {
			return err
		}
		in := canned()
		in.Name = "改名"
		f, err := diet.UpdateFoodTx(ctx, tx, uid, id, in, false)
		if err != nil || f.Name != "改名" {
			t.Fatalf("update %v %+v", err, f)
		}
		if err := diet.ArchiveFoodTx(ctx, tx, uid, id); err != nil {
			return err
		}
		got, err := diet.LoadFoodTx(ctx, tx, id)
		if err != nil || got.Status != "archived" {
			t.Fatalf("load %v %+v", err, got)
		}
		return nil
	})
	testdb.Require(t, err == nil, "tx: %v", err)
}

func TestFood_UpdateRejectsUnitInUseByRecipe(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	_, nd, _ := mustSpaghetti(t, s, ctx, uid, "1") // 麵線用「把」
	in := noodle()
	in.Units = nil
	_, err := s.Update(ctx, uid, nd.ID, in)
	invalidField(t, err, "units")
	// 改基準單位，且舊基準單位被使用
	can, _ := s.Search(ctx, uid, "肉醬罐頭", 1, "mine")
	in2 := canned()
	in2.BaseUnit = "ml" // 罐頭被用的是「罐」，仍在 units，可以改
	_, err = s.Update(ctx, uid, can[0].ID, in2)
	testdb.Require(t, err == nil, "base change with unit kept: %v", err)
	in3 := noodle()
	in3.BaseUnit = "kg"
	_, err = s.Update(ctx, uid, nd.ID, in3) // 把 仍在，沒被用的 g 不影響
	testdb.Require(t, err == nil, "update: %v", err)
}

func TestFood_UpdateRejectsBaseUnitInUse(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	nd := mustCreate(t, s, ctx, uid, noodle())
	mustCreate(t, s, ctx, uid, recipeIn("麵碗", "1", diet.Ingredient{FoodID: nd.ID, Quantity: dec("100"), Unit: "g"}))
	in := noodle()
	in.BaseUnit = "kg"
	_, err := s.Update(ctx, uid, nd.ID, in)
	invalidField(t, err, "base_unit")
}

func TestRecipe_EditableWithArchivedIngredient(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	can, nd, r := mustSpaghetti(t, s, ctx, uid, "1")
	testdb.Require(t, s.Archive(ctx, uid, nd.ID) == nil, "archive")
	ings := []diet.Ingredient{
		{FoodID: can.ID, Quantity: dec("0.5"), Unit: "罐"},
		{FoodID: nd.ID, Quantity: dec("1"), Unit: "把"},
	}
	got, err := s.Update(ctx, uid, r.ID, recipeIn("肉醬麵改", "1", ings...))
	testdb.Require(t, err == nil, "rename: %v", err)
	if got.Name != "肉醬麵改" || !got.Nutrients.Energy.Equal(dec("493.5")) {
		t.Fatalf("got %+v", got)
	}
	// 另一道原本沒有的料理仍不能新增已封存食材
	_, err = s.Create(ctx, uid, recipeIn("新料理", "1", diet.Ingredient{FoodID: nd.ID, Quantity: dec("1"), Unit: "把"}))
	invalidField(t, err, "ingredients[0].food_id")
}

func TestFood_BrandTrimmed(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	in := canned()
	in.Brand = "  好食 "
	f := mustCreate(t, s, ctx, uid, in)
	testdb.Require(t, f.Brand == "好食", "create brand %q", f.Brand)
	in.Brand = " 新品牌  "
	got, err := s.Update(ctx, uid, f.ID, in)
	testdb.Require(t, err == nil && got.Brand == "新品牌", "update brand %q %v", got.Brand, err)
}

func TestFood_Unarchive(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	f := mustCreate(t, s, ctx, uid, canned())
	keep := mustCreate(t, s, ctx, uid, noodle())
	testdb.Require(t, s.Archive(ctx, uid, f.ID) == nil, "archive")
	arch, err := s.ListArchived(ctx, uid, "", 0)
	testdb.Require(t, err == nil && len(arch) == 1 && arch[0].ID == f.ID, "archived list 應只有已封存: %v %+v", err, arch)
	arch, _ = s.ListArchived(ctx, uid, "不存在的字", 0)
	testdb.Require(t, len(arch) == 0, "archived q filter: %+v", arch)

	testdb.Require(t, s.Unarchive(ctx, uid, f.ID) == nil, "unarchive")
	testdb.Require(t, s.Unarchive(ctx, uid, f.ID) == nil, "unarchive twice")
	got, _ := s.Get(ctx, uid, f.ID)
	testdb.Require(t, got.Status == "active", "status %s", got.Status)
	arch, _ = s.ListArchived(ctx, uid, "", 0)
	testdb.Require(t, len(arch) == 0, "archived after unarchive: %+v", arch)
	res, _ := s.Search(ctx, uid, f.Name, 10, "mine")
	testdb.Require(t, len(res) == 1 && res[0].ID == f.ID, "search after unarchive: %+v", res)
	res, _ = s.Search(ctx, uid, "", 10, "mine")
	testdb.Require(t, len(res) == 2 && (res[0].ID == keep.ID || res[1].ID == keep.ID), "search all: %+v", res)

	other := testdb.NewUser(t, pool)
	var ae *apperr.Error
	err = s.Unarchive(ctx, other, f.ID)
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "not_found", "other user: %v", err)
}

// 關鍵字包含食品名稱也算相符（查「清燉牛肉麵」找到「牛肉麵」）；名稱完全相同優先，其次長度與關鍵字接近者。
func TestFood_SearchReverseContainment(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	dish := func(name string) diet.FoodInput {
		return diet.FoodInput{Kind: "dish", Name: name, BaseAmount: dec("1"), BaseUnit: "碗",
			Nutrients: diet.Nutrients{Energy: dec("500")}, Source: "estimate"}
	}
	for _, n := range []string{"乖乖", "牛肉麵加蛋", "麵", "牛肉麵"} {
		mustCreate(t, s, ctx, uid, dish(n))
	}
	names := func(q string) []string {
		res, err := s.Search(ctx, uid, q, 10, "mine")
		testdb.Require(t, err == nil, "search %s: %v", q, err)
		out := []string{}
		for _, f := range res {
			out = append(out, f.Name)
		}
		return out
	}
	eq := func(got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
	}
	eq(names("清燉牛肉麵"), "牛肉麵", "麵")
	eq(names("牛肉麵"), "牛肉麵", "牛肉麵加蛋", "麵")
	eq(names(""), "乖乖", "牛肉麵", "牛肉麵加蛋", "麵")
}

// 名稱包含關鍵字時，名稱長度與關鍵字越接近越前面（查「雞」：「雞排」在「雞腿便當大份」前）。
func TestFood_SearchCloserLengthFirst(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	for _, n := range []string{"雞腿便當大份", "雞排"} {
		mustCreate(t, s, ctx, uid, diet.FoodInput{Kind: "dish", Name: n, BaseAmount: dec("1"), BaseUnit: "份",
			Nutrients: diet.Nutrients{Energy: dec("500")}, Source: "estimate"})
	}
	res, err := s.Search(ctx, uid, "雞", 10, "mine")
	testdb.Require(t, err == nil && len(res) == 2 && res[0].Name == "雞排", "res %+v %v", res, err)
}

// tfdaFood 以管理者插入一筆衛福部食品（每 100 g），回傳 id。
func tfdaFood(t *testing.T, pool *pgxpool.Pool, name, aliases, energy string) uuid.UUID {
	t.Helper()
	su := testdb.Superuser(t, pool)
	var id uuid.UUID
	err := su.QueryRow(context.Background(), `INSERT INTO diet.foods (user_id, kind, name, aliases, category, description,
		base_amount, base_unit, energy, source, external_id)
		VALUES (NULL, 'food', $1, $2, '蔬菜類', '生鮮', 100, 'g', $3, 'tfda', gen_random_uuid()::text) RETURNING id`,
		name, aliases, energy).Scan(&id)
	testdb.Require(t, err == nil, "insert tfda %s: %v", name, err)
	return id
}

func wantNotFound(t *testing.T, err error, what string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "not_found", "%s: want not_found, got %v", what, err)
}

func searchNames(t *testing.T, s *diet.FoodService, ctx context.Context, uid uuid.UUID, q, scope string) []string {
	t.Helper()
	res, err := s.Search(ctx, uid, q, 20, scope)
	testdb.Require(t, err == nil, "search %s/%s: %v", q, scope, err)
	out := []string{}
	for _, f := range res {
		out = append(out, f.Name)
	}
	return out
}

func TestCreateNormalizesKind(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	f := mustCreate(t, s, ctx, uid, canned()) // Kind: packaged
	testdb.Require(t, f.Kind == "food", "kind %s", f.Kind)
	in := noodle()
	in.Kind = "dish"
	nd := mustCreate(t, s, ctx, uid, in)
	testdb.Require(t, nd.Kind == "food", "dish kind %s", nd.Kind)
	r := mustCreate(t, s, ctx, uid, recipeIn("湯麵", "1", diet.Ingredient{FoodID: nd.ID, Quantity: dec("1"), Unit: "把"}))
	testdb.Require(t, r.Kind == "recipe", "recipe kind %s", r.Kind)
	bad := canned()
	bad.Kind = "xyz"
	_, err := s.Create(ctx, uid, bad)
	invalidField(t, err, "kind")
}

func TestCreateRejectsTFDASource(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	in := canned()
	in.Source = "tfda"
	_, err := s.Create(ctx, uid, in)
	invalidField(t, err, "source")
}

func TestTFDAFoodWritesReturnNotFound(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	id := tfdaFood(t, pool, "甘藍(圓球形)", "高麗菜", "23")

	got, err := s.Get(ctx, uid, id)
	testdb.Require(t, err == nil, "get: %v", err)
	testdb.Require(t, got.Owner == "tfda" && got.Aliases == "高麗菜" && got.Category == "蔬菜類" && got.Description == "生鮮",
		"tfda fields %+v", got)
	mine := mustCreate(t, s, ctx, uid, canned())
	testdb.Require(t, mine.Owner == "me", "mine owner %q", mine.Owner)

	upd := noodle()
	_, err = s.Update(ctx, uid, id, upd)
	wantNotFound(t, err, "update")
	_, err = s.UpdateFromLookup(ctx, uid, id, upd)
	wantNotFound(t, err, "update from lookup")
	wantNotFound(t, s.Archive(ctx, uid, id), "archive")
	wantNotFound(t, s.Unarchive(ctx, uid, id), "unarchive")
	wantNotFound(t, s.Delete(ctx, uid, id), "delete")
	_, err = s.EntriesUsing(ctx, uid, id)
	wantNotFound(t, err, "usage")
	err = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		_, err := diet.ReapplyInput(ctx, tx, id, time.Now())
		return err
	})
	wantNotFound(t, err, "reapply")

	got, err = s.Get(ctx, uid, id)
	testdb.Require(t, err == nil && got.Name == "甘藍(圓球形)" && got.Status == "active", "unchanged: %+v %v", got, err)
}

func TestSearchScopeMineExcludesTFDA(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	tfdaFood(t, pool, "高麗菜乾", "", "200")
	mustCreate(t, s, ctx, uid, diet.FoodInput{Kind: "food", Name: "高麗菜捲", BaseAmount: dec("1"), BaseUnit: "份",
		Nutrients: diet.Nutrients{Energy: dec("150")}, Source: "estimate"})
	for _, scope := range []string{"mine", ""} {
		got := searchNames(t, s, ctx, uid, "高麗菜", scope)
		testdb.Require(t, len(got) == 1 && got[0] == "高麗菜捲", "scope %q: %v", scope, got)
	}
	got := searchNames(t, s, ctx, uid, "", "mine")
	testdb.Require(t, len(got) == 1, "empty q mine: %v", got)
	_, err := s.Search(ctx, uid, "高麗菜", 20, "others")
	invalidField(t, err, "scope")
}

func TestSearchScopeTFDAOnly(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	tfdaFood(t, pool, "甘藍(圓球形)", "高麗菜", "23")
	mustCreate(t, s, ctx, uid, diet.FoodInput{Kind: "food", Name: "高麗菜捲", BaseAmount: dec("1"), BaseUnit: "份",
		Nutrients: diet.Nutrients{Energy: dec("150")}, Source: "estimate"})
	got := searchNames(t, s, ctx, uid, "高麗菜", "tfda")
	testdb.Require(t, len(got) == 1 && got[0] == "甘藍(圓球形)", "tfda: %v", got)
	res, err := s.Search(ctx, uid, "高麗菜", 20, "tfda")
	testdb.Require(t, err == nil && len(res) == 1 && res[0].Owner == "tfda", "owner: %+v %v", res, err)
}

func TestSearchScopeAllMatchesAliases(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	tfdaFood(t, pool, "甘藍(圓球形)", "高麗菜,包心菜", "23")
	tfdaFood(t, pool, "甘藍平均值", "高麗菜", "24")
	mustCreate(t, s, ctx, uid, diet.FoodInput{Kind: "food", Name: "高麗菜捲", BaseAmount: dec("1"), BaseUnit: "份",
		Nutrients: diet.Nutrients{Energy: dec("150")}, Source: "estimate"})
	got := searchNames(t, s, ctx, uid, "高麗菜", "all")
	testdb.Require(t, len(got) == 3 && got[0] == "高麗菜捲" && got[1] == "甘藍平均值" && got[2] == "甘藍(圓球形)", "all: %v", got)
}

// 名稱相近程度相同時，我的在前，衛福部的平均值在個別樣品前。
func TestSearchScopeAllTieBreak(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	tfdaFood(t, pool, "甘藍樣品", "", "23")
	tfdaFood(t, pool, "甘藍(小)", "", "24")
	tfdaFood(t, pool, "甘藍平均值", "", "24")
	mustCreate(t, s, ctx, uid, diet.FoodInput{Kind: "food", Name: "甘藍炒蛋", BaseAmount: dec("1"), BaseUnit: "份",
		Nutrients: diet.Nutrients{Energy: dec("150")}, Source: "estimate"})
	got := searchNames(t, s, ctx, uid, "甘藍", "all")
	// 長度 4：我的「甘藍炒蛋」在衛福部「甘藍樣品」前；長度 5：平均值在個別樣品前。
	want := []string{"甘藍炒蛋", "甘藍樣品", "甘藍平均值", "甘藍(小)"}
	testdb.Require(t, len(got) == len(want), "all: %v", got)
	for i := range want {
		testdb.Require(t, got[i] == want[i], "all: %v, want %v", got, want)
	}
}

func TestRecipeCanUseTFDAIngredient(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	cab := tfdaFood(t, pool, "甘藍(圓球形)", "高麗菜", "23")
	r := mustCreate(t, s, ctx, uid, recipeIn("炒高麗菜", "1", diet.Ingredient{FoodID: cab, Quantity: dec("200"), Unit: "g"}))
	testdb.Require(t, r.Nutrients.Energy.Equal(dec("46")), "energy %s", r.Nutrients.Energy)
	testdb.Require(t, len(r.Ingredients) == 1 && r.Ingredients[0].Name == "甘藍(圓球形)", "ingredients %+v", r.Ingredients)

	old := tfdaFood(t, pool, "甘藍(停用)", "", "20")
	_, err := testdb.Superuser(t, pool).Exec(ctx, `UPDATE diet.foods SET status = 'archived' WHERE id = $1`, old)
	testdb.Require(t, err == nil, "archive tfda: %v", err)
	_, err = s.Create(ctx, uid, recipeIn("炒舊菜", "1", diet.Ingredient{FoodID: old, Quantity: dec("100"), Unit: "g"}))
	invalidField(t, err, "ingredients[0].food_id")
}

func TestFromComponentsMixed(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	cab := tfdaFood(t, pool, "高麗菜", "", "25")
	f, err := s.CreateFromComponents(ctx, uid, diet.FromComponentsInput{
		Name: "炒高麗菜",
		Components: []diet.ComponentInput{
			{FoodID: &cab, Quantity: dec("150"), Unit: "g"},
			{Name: "醬油", Quantity: dec("10"), Unit: "ml", Nutrients: json.RawMessage(`{"energy":"5"}`), Source: "estimate"},
		},
	})
	testdb.Require(t, err == nil, "from components: %v", err)
	testdb.Require(t, f.Kind == "recipe" && f.BaseUnit == "份" && f.BaseAmount.Equal(dec("1")), "recipe %+v", f)
	testdb.Require(t, len(f.Ingredients) == 2, "ingredients %d", len(f.Ingredients))
	testdb.Require(t, f.Ingredients[0].FoodID == cab, "第一項應直接引用衛福部食品")
	soy, err := s.Get(ctx, uid, f.Ingredients[1].FoodID)
	testdb.Require(t, err == nil, "get soy: %v", err)
	testdb.Require(t, soy.Name == "醬油" && soy.Kind == "food" && soy.BaseAmount.Equal(dec("10")) &&
		soy.BaseUnit == "ml" && soy.Source == "estimate" && soy.Owner == "me", "soy %+v", soy)
	// 150 g * 25/100 + 5 = 42.5
	testdb.Require(t, f.Nutrients.Energy.Equal(dec("42.5")), "energy %s", f.Nutrients.Energy)
}

func TestFromComponentsAtomic(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	_, err := s.CreateFromComponents(ctx, uid, diet.FromComponentsInput{
		Name: "壞組合",
		Components: []diet.ComponentInput{
			{Name: "醬油", Quantity: dec("10"), Unit: "ml", Nutrients: json.RawMessage(`{"energy":"5"}`), Source: "estimate"},
			{Name: " ", Quantity: dec("1"), Unit: "g", Nutrients: json.RawMessage(`{"energy":"5"}`), Source: "estimate"},
		},
	})
	invalidField(t, err, "components[1].name")
	got, err := s.Search(ctx, uid, "", 50, "")
	testdb.Require(t, err == nil, "search: %v", err)
	testdb.Require(t, len(got) == 0, "不應留下食品，得到 %d 筆", len(got))
}

func TestFromComponentsRequiresItems(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	_, err := s.CreateFromComponents(ctx, uid, diet.FromComponentsInput{Name: "空組合"})
	invalidField(t, err, "components")
}

func TestFromComponentsRecipeNameInvalid(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	_, err := s.CreateFromComponents(ctx, uid, diet.FromComponentsInput{Name: " ",
		Components: []diet.ComponentInput{{Name: "醬油", Quantity: dec("10"), Unit: "ml", Nutrients: json.RawMessage(`{"energy":"5"}`), Source: "estimate"}}})
	invalidField(t, err, "name")
	got, _ := s.Search(ctx, uid, "", 50, "")
	testdb.Require(t, len(got) == 0, "不應留下食品，得到 %d 筆", len(got))
}

func TestFromComponentsRejectsTFDASourceWithoutFood(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	_, err := s.CreateFromComponents(ctx, uid, diet.FromComponentsInput{Name: "組合",
		Components: []diet.ComponentInput{{Name: "醬油", Quantity: dec("10"), Unit: "ml", Nutrients: json.RawMessage(`{"energy":"5"}`), Source: "tfda"}}})
	invalidField(t, err, "components[0].source")
	got, _ := s.Search(ctx, uid, "", 50, "")
	testdb.Require(t, len(got) == 0, "不應留下食品，得到 %d 筆", len(got))
}

func TestFromComponentsRejectsArchivedFood(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	f := mustCreate(t, s, ctx, uid, noodle())
	testdb.Require(t, s.Archive(ctx, uid, f.ID) == nil, "archive")
	_, err := s.CreateFromComponents(ctx, uid, diet.FromComponentsInput{Name: "組合",
		Components: []diet.ComponentInput{{FoodID: &f.ID, Quantity: dec("100"), Unit: "g"}}})
	invalidMsg(t, err, "components[0].food_id", "已封存的食物不能加入組合")
	got, _ := s.Search(ctx, uid, "", 50, "")
	testdb.Require(t, len(got) == 0, "不應留下食品，得到 %d 筆", len(got))
	arch, _ := s.ListArchived(ctx, uid, "", 50)
	testdb.Require(t, len(arch) == 1, "封存應只有原本 1 筆，得到 %d", len(arch))
}

// 自己的食品名稱含關鍵字時排在衛福部前；衛福部依開頭符合、包含、俗名分層。
func TestFood_SearchOwnFirstThenPrefix(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	tfdaFood(t, pool, "明蝦仁", "", "90")
	tfdaFood(t, pool, "蝦米", "", "300")
	tfdaFood(t, pool, "蛙形蟹", "蝦", "80")
	for _, n := range []string{"生蝦仁（現剝）", "熟蝦仁（現剝）"} {
		mustCreate(t, s, ctx, uid, diet.FoodInput{Kind: "food", Name: n, BaseAmount: dec("100"), BaseUnit: "g",
			Nutrients: diet.Nutrients{Energy: dec("90")}, Source: "user"})
	}
	got := searchNames(t, s, ctx, uid, "蝦", "all")
	want := []string{"熟蝦仁（現剝）", "生蝦仁（現剝）", "蝦米", "明蝦仁", "蛙形蟹"}
	testdb.Require(t, strings.Join(got, ",") == strings.Join(want, ","), "got %v, want %v", got, want)
}

// 名稱完全相同的衛福部食品排在只包含關鍵字的自己的食品前。
func TestFood_SearchExactBeforeOwn(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	tfdaFood(t, pool, "白飯", "", "180")
	mustCreate(t, s, ctx, uid, diet.FoodInput{Kind: "food", Name: "白飯糰", BaseAmount: dec("1"), BaseUnit: "個",
		Nutrients: diet.Nutrients{Energy: dec("250")}, Source: "user"})
	got := searchNames(t, s, ctx, uid, "白飯", "all")
	testdb.Require(t, strings.Join(got, ",") == "白飯,白飯糰", "got %v", got)
}

// has_more：剛好 limit 筆為 false、多一筆為 true；offset 超過總數回空與 false；第二頁接續第一頁。
func TestFood_SearchPage(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	for _, n := range []string{"麵A", "麵B", "麵C"} {
		mustCreate(t, s, ctx, uid, diet.FoodInput{Kind: "food", Name: n, BaseAmount: dec("1"), BaseUnit: "份",
			Nutrients: diet.Nutrients{Energy: dec("400")}, Source: "user"})
	}
	page := func(limit, offset int) (string, bool) {
		t.Helper()
		p, err := s.SearchPage(ctx, uid, "麵", limit, offset, "mine", "")
		testdb.Require(t, err == nil, "page %d/%d: %v", limit, offset, err)
		names := []string{}
		for _, f := range p.Foods {
			names = append(names, f.Name)
		}
		return strings.Join(names, ","), p.HasMore
	}
	check := func(limit, offset int, want string, more bool) {
		t.Helper()
		got, m := page(limit, offset)
		testdb.Require(t, got == want && m == more, "limit %d offset %d: got %q %v, want %q %v", limit, offset, got, m, want, more)
	}
	check(3, 0, "麵A,麵B,麵C", false)
	check(2, 0, "麵A,麵B", true)
	check(2, 2, "麵C", false)
	check(2, 5, "", false)
}

// 第 2 層（我的且名稱包含關鍵字）內，名稱開頭符合的排在長度較接近的前面（與 mine 範圍的排序一致）。
func TestFood_SearchOwnPrefixBeforeLength(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	for _, n := range []string{"明蝦", "蝦米炒飯"} {
		mustCreate(t, s, ctx, uid, diet.FoodInput{Kind: "food", Name: n, BaseAmount: dec("1"), BaseUnit: "份",
			Nutrients: diet.Nutrients{Energy: dec("300")}, Source: "user"})
	}
	for _, scope := range []string{"all", "mine"} {
		got := searchNames(t, s, ctx, uid, "蝦", scope)
		testdb.Require(t, strings.Join(got, ",") == "蝦米炒飯,明蝦", "%s: got %v", scope, got)
	}
}

func tagNames(t *testing.T, s *diet.FoodService, ctx context.Context, uid uuid.UUID, q, scope, tag string) string {
	t.Helper()
	p, err := s.SearchPage(ctx, uid, q, 20, 0, scope, tag)
	testdb.Require(t, err == nil, "tag %s: %v", tag, err)
	names := []string{}
	for _, f := range p.Foods {
		names = append(names, f.Name)
	}
	return strings.Join(names, ",")
}

func sourced(name, source string) diet.FoodInput {
	return diet.FoodInput{Kind: "food", Name: name, BaseAmount: dec("1"), BaseUnit: "份",
		Nutrients: diet.Nutrients{Energy: dec("100")}, Source: source}
}

func TestSearchPage_Tag(t *testing.T) {
	s, uid, ctx, pool := newFoodEnv(t)
	for _, src := range []string{"web", "label", "estimate", "user"} {
		mustCreate(t, s, ctx, uid, sourced("食品_"+src, src))
	}
	mustCreate(t, s, ctx, uid, sourced("估算湯", "estimate"))
	ing := mustCreate(t, s, ctx, uid, sourced("配料", "label"))
	mustCreate(t, s, ctx, uid, recipeIn("組合湯", "1", diet.Ingredient{FoodID: ing.ID, Quantity: dec("1"), Unit: "份"}))
	tfdaFood(t, pool, "食品_衛福部", "", "50")

	check := func(q, scope, tag, want string) {
		t.Helper()
		got := tagNames(t, s, ctx, uid, q, scope, tag)
		testdb.Require(t, got == want, "q=%q scope=%q tag=%q: got %q want %q", q, scope, tag, got, want)
	}
	check("", "", "web", "食品_web")
	check("", "", "user", "食品_user")
	check("", "", "recipe", "組合湯")
	check("", "mine", "tfda", "食品_衛福部")
	check("", "all", "label", "配料,食品_label")
	check("湯", "", "estimate", "估算湯")
	check("食品", "all", "web", "食品_web")
}

func TestSearchPage_TagPaging(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	for i := 0; i < 25; i++ {
		mustCreate(t, s, ctx, uid, sourced(fmt.Sprintf("網路%02d", i), "web"))
	}
	mustCreate(t, s, ctx, uid, sourced("標示", "label"))
	p, err := s.SearchPage(ctx, uid, "", 20, 0, "", "web")
	testdb.Require(t, err == nil && len(p.Foods) == 20 && p.HasMore, "page1 %d %v %v", len(p.Foods), p.HasMore, err)
	p, err = s.SearchPage(ctx, uid, "", 20, 20, "", "web")
	testdb.Require(t, err == nil && len(p.Foods) == 5 && !p.HasMore, "page2 %d %v %v", len(p.Foods), p.HasMore, err)
}

func TestSearchPage_TagInvalid(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	_, err := s.SearchPage(ctx, uid, "", 20, 0, "", "foo")
	invalidField(t, err, "tag")
}

// 舊的網路來源（official、database）一律存成 web；舊草稿或請求帶 source_urls 時忽略，回應也沒有這個欄位。
func TestFood_LegacyWebSource(t *testing.T) {
	s, uid, ctx, _ := newFoodEnv(t)
	for _, src := range []string{"official", "database"} {
		in, err := diet.DecodeFoodInput([]byte(`{"kind":"food","name":"拿鐵`+src+`","base_amount":"1","base_unit":"杯","nutrients":{"energy":"100"},"source":"`+src+`","source_urls":["https://example.com/"]}`), "food")
		testdb.Require(t, err == nil, "decode %s: %v", src, err)
		f := mustCreate(t, s, ctx, uid, in)
		testdb.Require(t, f.Source == "web", "%s stored as %s", src, f.Source)
		raw, _ := json.Marshal(f)
		testdb.Require(t, !strings.Contains(string(raw), "source_urls"), "response %s", raw)
	}
	_, err := s.Create(ctx, uid, sourced("x", "official"))
	testdb.Require(t, err == nil, "official via struct: %v", err)
	_, err = s.Create(ctx, uid, sourced("y", "bogus"))
	invalidField(t, err, "source")
}
