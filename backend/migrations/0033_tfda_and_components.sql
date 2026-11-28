-- +goose Up
-- 衛福部食品（所有使用者共用、唯讀的食品，user_id 為空）與飲食紀錄的拆解明細。
-- 暫停 FORCE RLS 以轉換既有資料（migration 以 keel_owner 執行，沒有 app.user_id）；結尾恢復。
ALTER TABLE diet.foods NO FORCE ROW LEVEL SECURITY;

-- 食品種類收斂成 food（食品）與 recipe（組合）；原本的包裝食品與外食一律改為食品。
ALTER TABLE diet.foods DROP CONSTRAINT foods_kind_check;
UPDATE diet.foods SET kind = 'food' WHERE kind IN ('packaged', 'dish');
ALTER TABLE diet.foods ADD CONSTRAINT foods_kind_check CHECK (kind IN ('food', 'recipe'));

-- tfda 為衛福部來源：user_id 為空的列一定是 tfda，使用者的食品不能是 tfda。
ALTER TABLE diet.foods DROP CONSTRAINT foods_source_check;
ALTER TABLE diet.foods ADD CONSTRAINT foods_source_check
    CHECK (source IN ('label', 'official', 'database', 'estimate', 'user', 'tfda'));
ALTER TABLE diet.foods ALTER COLUMN user_id DROP NOT NULL;
ALTER TABLE diet.foods ADD CONSTRAINT foods_source_owner_check CHECK ((user_id IS NULL) = (source = 'tfda'));

-- 衛福部食品專用欄位；使用者的食品維持空字串或空值。
ALTER TABLE diet.foods
    ADD COLUMN external_id text,
    ADD COLUMN aliases     text NOT NULL DEFAULT '',
    ADD COLUMN category    text NOT NULL DEFAULT '',
    ADD COLUMN description text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX foods_external_id_idx ON diet.foods (external_id) WHERE user_id IS NULL;

ALTER TABLE diet.meal_entries DROP CONSTRAINT meal_entries_source_check;
ALTER TABLE diet.meal_entries ADD CONSTRAINT meal_entries_source_check
    CHECK (source IN ('label', 'official', 'database', 'estimate', 'user', 'tfda', 'breakdown'));

-- 食品的 RLS：看得到自己的與共用的，只能寫自己的。
-- 擁有者（keel_owner）不設 app.user_id 就會執行同步，因此條件以 current_setting(..., true) 讀取，
-- 未設定或為空字串時視為沒有使用者。
DROP POLICY foods_isolation ON diet.foods;
CREATE POLICY foods_select ON diet.foods FOR SELECT
    USING (user_id IS NULL OR user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);
CREATE POLICY foods_insert ON diet.foods FOR INSERT
    WITH CHECK (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);
CREATE POLICY foods_update ON diet.foods FOR UPDATE
    USING (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid)
    WITH CHECK (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);
CREATE POLICY foods_delete ON diet.foods FOR DELETE
    USING (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);
-- 只供同步衛福部資料的 keel_owner：只能讀寫共用列，碰不到使用者的列。
CREATE POLICY foods_tfda_sync ON diet.foods TO keel_owner
    USING (user_id IS NULL) WITH CHECK (user_id IS NULL);

ALTER TABLE diet.foods FORCE ROW LEVEL SECURITY;

-- 換算單位與組合的組成只能掛在自己的食品下：外鍵檢查不受 RLS 限制，寫入時要在政策內確認上層食品是自己的。
-- 組成的 ingredient_id 可以指向衛福部食品。
DROP POLICY food_units_isolation ON diet.food_units;
CREATE POLICY food_units_isolation ON diet.food_units
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM diet.foods f
                            WHERE f.id = food_id AND f.user_id = current_setting('app.user_id')::uuid));
DROP POLICY recipe_ingredients_isolation ON diet.recipe_ingredients;
CREATE POLICY recipe_ingredients_isolation ON diet.recipe_ingredients
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM diet.foods f
                            WHERE f.id = recipe_id AND f.user_id = current_setting('app.user_id')::uuid));

-- 拆解明細：一筆飲食紀錄底下的組成清單；已確認紀錄的明細不刪除，
-- 修改提案確認時把舊明細標上 replaced_at，再寫入新明細（目前的明細 replaced_at 為空）。
CREATE TABLE diet.meal_entry_components (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    entry_id      uuid NOT NULL REFERENCES diet.meal_entries (id),
    user_id       uuid NOT NULL REFERENCES core.users (id),
    position      int NOT NULL,
    replaced_at   timestamptz,
    name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    food_id       uuid REFERENCES diet.foods (id),
    quantity      numeric NOT NULL CHECK (quantity > 0),
    unit          text NOT NULL CHECK (char_length(unit) BETWEEN 1 AND 20),
    energy        numeric NOT NULL DEFAULT 0 CHECK (energy >= 0),
    protein       numeric NOT NULL DEFAULT 0 CHECK (protein >= 0),
    fat           numeric NOT NULL DEFAULT 0 CHECK (fat >= 0),
    saturated_fat numeric NOT NULL DEFAULT 0 CHECK (saturated_fat >= 0),
    trans_fat     numeric NOT NULL DEFAULT 0 CHECK (trans_fat >= 0),
    carbohydrate  numeric NOT NULL DEFAULT 0 CHECK (carbohydrate >= 0),
    sugar         numeric NOT NULL DEFAULT 0 CHECK (sugar >= 0),
    sodium        numeric NOT NULL DEFAULT 0 CHECK (sodium >= 0),
    fiber         numeric NOT NULL DEFAULT 0 CHECK (fiber >= 0),
    source        text NOT NULL CHECK (source IN ('label', 'official', 'database', 'estimate', 'user', 'tfda')),
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX meal_entry_components_position_idx ON diet.meal_entry_components (entry_id, position)
    WHERE replaced_at IS NULL;
CREATE INDEX meal_entry_components_entry_idx ON diet.meal_entry_components (entry_id);
CREATE INDEX meal_entry_components_food_idx ON diet.meal_entry_components (food_id) WHERE food_id IS NOT NULL;

-- RLS 同 meal_entries：使用者隔離，寫入時要求所屬紀錄可見；DELETE 只限草稿事件的明細。
ALTER TABLE diet.meal_entry_components ENABLE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_entry_components FORCE ROW LEVEL SECURITY;
CREATE POLICY meal_entry_components_isolation ON diet.meal_entry_components
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM diet.meal_entries m WHERE m.id = entry_id));
CREATE POLICY meal_entry_components_delete_draft_only ON diet.meal_entry_components AS RESTRICTIVE FOR DELETE
    USING (EXISTS (SELECT 1 FROM diet.meal_entries m
                   JOIN core.events e ON e.id = m.event_id
                   WHERE m.id = entry_id AND e.status = 'draft'));
GRANT SELECT, INSERT, UPDATE, DELETE ON diet.meal_entry_components TO keel_app;

-- +goose Down
-- 暫停 FORCE RLS 以轉換與清除資料。
ALTER TABLE diet.foods NO FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_entries NO FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.recipe_ingredients NO FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.food_units NO FORCE ROW LEVEL SECURITY;

DROP TABLE diet.meal_entry_components;

-- 共用的衛福部食品刪除前，先清掉對它們的引用與掛在它們下面的換算單位、組成。
UPDATE diet.meal_entries SET food_id = NULL WHERE food_id IN (SELECT id FROM diet.foods WHERE user_id IS NULL);
DELETE FROM diet.recipe_ingredients
    WHERE ingredient_id IN (SELECT id FROM diet.foods WHERE user_id IS NULL)
       OR recipe_id IN (SELECT id FROM diet.foods WHERE user_id IS NULL);
DELETE FROM diet.food_units WHERE food_id IN (SELECT id FROM diet.foods WHERE user_id IS NULL);
DELETE FROM diet.foods WHERE user_id IS NULL;

DROP POLICY recipe_ingredients_isolation ON diet.recipe_ingredients;
CREATE POLICY recipe_ingredients_isolation ON diet.recipe_ingredients
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);
DROP POLICY food_units_isolation ON diet.food_units;
CREATE POLICY food_units_isolation ON diet.food_units
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

DROP POLICY foods_tfda_sync ON diet.foods;
DROP POLICY foods_delete ON diet.foods;
DROP POLICY foods_update ON diet.foods;
DROP POLICY foods_insert ON diet.foods;
DROP POLICY foods_select ON diet.foods;
CREATE POLICY foods_isolation ON diet.foods
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

DROP INDEX diet.foods_external_id_idx;
ALTER TABLE diet.foods DROP COLUMN external_id, DROP COLUMN aliases, DROP COLUMN category, DROP COLUMN description;
ALTER TABLE diet.foods DROP CONSTRAINT foods_source_owner_check;
ALTER TABLE diet.foods ALTER COLUMN user_id SET NOT NULL;

UPDATE diet.meal_entries SET source = 'database' WHERE source = 'tfda';
UPDATE diet.meal_entries SET source = 'estimate' WHERE source = 'breakdown';
ALTER TABLE diet.meal_entries DROP CONSTRAINT meal_entries_source_check;
ALTER TABLE diet.meal_entries ADD CONSTRAINT meal_entries_source_check
    CHECK (source IN ('label', 'official', 'database', 'estimate', 'user'));

ALTER TABLE diet.foods DROP CONSTRAINT foods_source_check;
ALTER TABLE diet.foods ADD CONSTRAINT foods_source_check
    CHECK (source IN ('label', 'official', 'database', 'estimate', 'user'));

-- 降版時食品一律還原為 dish（原本的 packaged 與 dish 已無法區分）。
ALTER TABLE diet.foods DROP CONSTRAINT foods_kind_check;
UPDATE diet.foods SET kind = 'dish' WHERE kind = 'food';
ALTER TABLE diet.foods ADD CONSTRAINT foods_kind_check CHECK (kind IN ('packaged', 'recipe', 'dish'));

ALTER TABLE diet.food_units FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.recipe_ingredients FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_entries FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.foods FORCE ROW LEVEL SECURITY;
