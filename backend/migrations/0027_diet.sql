-- +goose Up
-- 飲食模組：食物庫、料理食材、飲食紀錄、修改提案、營養門檻。
ALTER TABLE core.events DROP CONSTRAINT events_kind_check;
ALTER TABLE core.events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('general', 'salary', 'amendment', 'snapshot_revision', 'settings_change', 'meal', 'meal_amendment'));

CREATE SCHEMA diet;

-- 食物庫：packaged 包裝食品、recipe 我的料理、dish 外食或單次估算。
-- 料理的營養由食材即時計算，營養素欄位維持 0、不使用。
CREATE TABLE diet.foods (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES core.users (id),
    kind          text NOT NULL CHECK (kind IN ('packaged', 'recipe', 'dish')),
    name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    brand         text NOT NULL DEFAULT '',
    base_amount   numeric NOT NULL CHECK (base_amount > 0),
    base_unit     text NOT NULL CHECK (char_length(base_unit) BETWEEN 1 AND 20),
    energy        numeric NOT NULL DEFAULT 0 CHECK (energy >= 0),
    protein       numeric NOT NULL DEFAULT 0 CHECK (protein >= 0),
    fat           numeric NOT NULL DEFAULT 0 CHECK (fat >= 0),
    saturated_fat numeric NOT NULL DEFAULT 0 CHECK (saturated_fat >= 0),
    trans_fat     numeric NOT NULL DEFAULT 0 CHECK (trans_fat >= 0),
    carbohydrate  numeric NOT NULL DEFAULT 0 CHECK (carbohydrate >= 0),
    sugar         numeric NOT NULL DEFAULT 0 CHECK (sugar >= 0),
    sodium        numeric NOT NULL DEFAULT 0 CHECK (sodium >= 0),
    fiber         numeric NOT NULL DEFAULT 0 CHECK (fiber >= 0),
    source        text NOT NULL CHECK (source IN ('label', 'official', 'database', 'estimate', 'user')),
    source_urls   text[] NOT NULL DEFAULT '{}',
    looked_up_at  timestamptz,
    status        text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX foods_user_status_name_idx ON diet.foods (user_id, status, name);

-- 換算單位：name 等於 amount 個基準單位；基準單位本身不需要列在這裡。
CREATE TABLE diet.food_units (
    food_id uuid NOT NULL REFERENCES diet.foods (id),
    user_id uuid NOT NULL REFERENCES core.users (id),
    name    text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 20),
    amount  numeric NOT NULL CHECK (amount > 0),
    PRIMARY KEY (food_id, name)
);

-- name 不可等於所屬食物的基準單位。
-- +goose StatementBegin
CREATE FUNCTION diet.food_units_check() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, diet
AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM diet.foods f WHERE f.id = NEW.food_id AND f.base_unit = NEW.name) THEN
        RAISE EXCEPTION 'unit % is the base unit of food %', NEW.name, NEW.food_id
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER food_units_not_base BEFORE INSERT OR UPDATE ON diet.food_units
    FOR EACH ROW EXECUTE FUNCTION diet.food_units_check();

-- 食物改基準單位時，不可與既有換算單位同名。
-- +goose StatementBegin
CREATE FUNCTION diet.foods_base_unit_check() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, diet
AS $$
BEGIN
    IF NEW.base_unit IS DISTINCT FROM OLD.base_unit
       AND EXISTS (SELECT 1 FROM diet.food_units u WHERE u.food_id = NEW.id AND u.name = NEW.base_unit) THEN
        RAISE EXCEPTION 'base unit % conflicts with a unit of food %', NEW.base_unit, NEW.id
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER foods_base_unit_not_unit BEFORE UPDATE ON diet.foods
    FOR EACH ROW EXECUTE FUNCTION diet.foods_base_unit_check();

-- 料理的食材：quantity 個 unit 的 ingredient_id（unit 為該食材的基準單位或換算單位）。
CREATE TABLE diet.recipe_ingredients (
    recipe_id     uuid NOT NULL REFERENCES diet.foods (id),
    user_id       uuid NOT NULL REFERENCES core.users (id),
    position      int NOT NULL,
    ingredient_id uuid NOT NULL REFERENCES diet.foods (id),
    quantity      numeric NOT NULL CHECK (quantity > 0),
    unit          text NOT NULL,
    PRIMARY KEY (recipe_id, position),
    CHECK (recipe_id <> ingredient_id)
);
CREATE INDEX recipe_ingredients_ingredient_idx ON diet.recipe_ingredients (ingredient_id);

-- 飲食紀錄：每列屬於一個事件；營養素為該筆的快照（已乘上份量）。
CREATE TABLE diet.meal_entries (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES core.users (id),
    event_id      uuid NOT NULL REFERENCES core.events (id),
    position      int NOT NULL DEFAULT 0,
    eaten_at      timestamptz NOT NULL,
    meal_tag      text CHECK (meal_tag IN ('breakfast', 'lunch', 'dinner', 'snack')),
    name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    food_id       uuid REFERENCES diet.foods (id),
    quantity      numeric CHECK (quantity > 0),
    unit          text,
    energy        numeric NOT NULL DEFAULT 0 CHECK (energy >= 0),
    protein       numeric NOT NULL DEFAULT 0 CHECK (protein >= 0),
    fat           numeric NOT NULL DEFAULT 0 CHECK (fat >= 0),
    saturated_fat numeric NOT NULL DEFAULT 0 CHECK (saturated_fat >= 0),
    trans_fat     numeric NOT NULL DEFAULT 0 CHECK (trans_fat >= 0),
    carbohydrate  numeric NOT NULL DEFAULT 0 CHECK (carbohydrate >= 0),
    sugar         numeric NOT NULL DEFAULT 0 CHECK (sugar >= 0),
    sodium        numeric NOT NULL DEFAULT 0 CHECK (sodium >= 0),
    fiber         numeric NOT NULL DEFAULT 0 CHECK (fiber >= 0),
    source        text NOT NULL CHECK (source IN ('label', 'official', 'database', 'estimate', 'user')),
    note          text,
    voided_at     timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX meal_entries_event_idx ON diet.meal_entries (event_id);
CREATE INDEX meal_entries_user_eaten_idx ON diet.meal_entries (user_id, eaten_at);
CREATE INDEX meal_entries_food_idx ON diet.meal_entries (food_id) WHERE food_id IS NOT NULL;

-- 草稿提出的新食物：save 為 true 的才在確認時寫入食物庫。
CREATE TABLE diet.draft_foods (
    event_id   uuid NOT NULL REFERENCES core.events (id),
    user_id    uuid NOT NULL REFERENCES core.users (id),
    ref        text NOT NULL,
    save       boolean NOT NULL DEFAULT false,
    definition jsonb NOT NULL CHECK (jsonb_typeof(definition) = 'object'),
    PRIMARY KEY (event_id, ref)
);

-- 修改提案：before 在確認時寫入修改前的內容。
CREATE TABLE diet.meal_amendments (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES core.users (id),
    event_id   uuid NOT NULL REFERENCES core.events (id),
    position   int NOT NULL DEFAULT 0,
    target_id  uuid NOT NULL,
    set        jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(set) = 'object'),
    void       boolean NOT NULL DEFAULT false,
    before     jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX meal_amendments_event_idx ON diet.meal_amendments (event_id);
CREATE INDEX meal_amendments_target_idx ON diet.meal_amendments (target_id);

-- 營養門檻：上限、下限各自可選，至少設一個。
CREATE TABLE diet.nutrient_targets (
    user_id  uuid NOT NULL REFERENCES core.users (id),
    nutrient text NOT NULL CHECK (nutrient IN ('energy', 'protein', 'fat', 'saturated_fat', 'trans_fat',
                                               'carbohydrate', 'sugar', 'sodium', 'fiber')),
    min      numeric CHECK (min >= 0),
    max      numeric CHECK (max >= 0),
    PRIMARY KEY (user_id, nutrient),
    CHECK (min IS NOT NULL OR max IS NOT NULL),
    CHECK (min IS NULL OR max IS NULL OR min <= max)
);

-- 已入帳（事件已確認）且未作廢的紀錄；日期以台北時間判斷。分析層只讀這個 view。
CREATE VIEW diet.posted_meal_entries WITH (security_invoker = true) AS
SELECT m.user_id, m.id, m.event_id,
       (m.eaten_at AT TIME ZONE 'Asia/Taipei')::date AS eaten_on,
       m.eaten_at, m.meal_tag, m.name, m.food_id, m.quantity, m.unit,
       m.energy, m.protein, m.fat, m.saturated_fat, m.trans_fat,
       m.carbohydrate, m.sugar, m.sodium, m.fiber, m.source
FROM diet.meal_entries m
JOIN core.events e ON e.id = m.event_id
WHERE e.status = 'confirmed' AND m.voided_at IS NULL;

-- RLS：一般政策限定使用者；有 event_id 的表寫入時另要求所屬事件對此使用者可見，
-- 且 DELETE 以 RESTRICTIVE 政策限制只能刪除草稿事件的列（已確認的列只能經修改提案更新）。
-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['meal_entries', 'draft_foods', 'meal_amendments'] LOOP
        EXECUTE format('ALTER TABLE diet.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE diet.%I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$
            CREATE POLICY %I ON diet.%I
            USING (user_id = current_setting('app.user_id')::uuid)
            WITH CHECK (user_id = current_setting('app.user_id')::uuid
                        AND EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id))
        $p$, t || '_isolation', t);
        EXECUTE format($p$
            CREATE POLICY %I ON diet.%I AS RESTRICTIVE FOR DELETE
            USING (EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id AND e.status = 'draft'))
        $p$, t || '_delete_draft_only', t);
        EXECUTE format('GRANT DELETE ON diet.%I TO keel_app', t);
    END LOOP;
    FOREACH t IN ARRAY ARRAY['foods', 'food_units', 'recipe_ingredients', 'nutrient_targets'] LOOP
        EXECUTE format('ALTER TABLE diet.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE diet.%I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$
            CREATE POLICY %I ON diet.%I
            USING (user_id = current_setting('app.user_id')::uuid)
            WITH CHECK (user_id = current_setting('app.user_id')::uuid)
        $p$, t || '_isolation', t);
    END LOOP;
END;
$$;
-- +goose StatementEnd

GRANT USAGE ON SCHEMA diet TO keel_app;
GRANT SELECT, INSERT, UPDATE ON ALL TABLES IN SCHEMA diet TO keel_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA diet GRANT SELECT, INSERT, UPDATE ON TABLES TO keel_app;
GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA diet TO keel_app;
-- 換算單位、料理食材、門檻會整批取代，需要刪除；食物庫只封存不刪除。
GRANT DELETE ON diet.food_units, diet.recipe_ingredients, diet.nutrient_targets TO keel_app;

-- +goose Down
-- 已有飲食事件時降版會失敗：事件是使用者紀錄，不在降版時刪除。
ALTER TABLE core.events DROP CONSTRAINT events_kind_check;
ALTER TABLE core.events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('general', 'salary', 'amendment', 'snapshot_revision', 'settings_change'));
DROP SCHEMA diet CASCADE;
