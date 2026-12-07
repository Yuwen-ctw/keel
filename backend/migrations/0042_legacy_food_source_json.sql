-- +goose Up
-- 食品來源只剩 label、web、estimate、user：JSON 裡的舊來源 official、database 改為 web，並刪除已停用的 source_urls。
-- 涵蓋四處：飲食草稿的新食品定義（diet.draft_foods.definition）、設定變更事件內容中的食品
-- （core.events.content 的 ops[*].food，含已確認與已捨棄）、修改提案的 set 與確認後的 before 快照
-- （含明細 components 的 source）。
-- 跨所有使用者更新：暫時解除 FORCE，讓資料表擁有者略過 RLS；已確認、已捨棄的事件受狀態保護 trigger 擋住，
-- 暫時停用後恢復。

-- +goose StatementBegin
CREATE FUNCTION pg_temp.legacy_food_fix(j jsonb) RETURNS jsonb
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE
        WHEN jsonb_typeof(j) <> 'object' THEN j
        WHEN j->>'source' IN ('official', 'database') THEN jsonb_set(j - 'source_urls', '{source}', '"web"')
        ELSE j - 'source_urls'
    END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION pg_temp.legacy_entry_fix(j jsonb) RETURNS jsonb
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE
        WHEN jsonb_typeof(pg_temp.legacy_food_fix(j)->'components') = 'array' THEN
            jsonb_set(pg_temp.legacy_food_fix(j), '{components}',
                coalesce((SELECT jsonb_agg(pg_temp.legacy_food_fix(c) ORDER BY ord)
                          FROM jsonb_array_elements(pg_temp.legacy_food_fix(j)->'components') WITH ORDINALITY AS t(c, ord)),
                         '[]'::jsonb))
        ELSE pg_temp.legacy_food_fix(j)
    END
$$;
-- +goose StatementEnd

ALTER TABLE diet.draft_foods NO FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_amendments NO FORCE ROW LEVEL SECURITY;
ALTER TABLE core.events NO FORCE ROW LEVEL SECURITY;
ALTER TABLE core.events DISABLE TRIGGER events_guard_update;

UPDATE diet.draft_foods SET definition = pg_temp.legacy_food_fix(definition)
WHERE definition ? 'source_urls' OR definition->>'source' IN ('official', 'database');

UPDATE core.events e SET content = jsonb_set(e.content, '{ops}', (
    SELECT jsonb_agg(CASE WHEN o ? 'food' THEN jsonb_set(o, '{food}', pg_temp.legacy_food_fix(o->'food')) ELSE o END ORDER BY ord)
    FROM jsonb_array_elements(e.content->'ops') WITH ORDINALITY AS t(o, ord)))
WHERE e.kind = 'settings_change'
  AND jsonb_typeof(e.content->'ops') = 'array'
  AND e.content->'ops' @? '$[*] ? (@.food.source == "official" || @.food.source == "database" || exists(@.food.source_urls))';

UPDATE diet.meal_amendments SET
    set = pg_temp.legacy_entry_fix(set),
    before = CASE WHEN before IS NULL THEN NULL ELSE before
        || CASE WHEN before ? 'before' THEN jsonb_build_object('before', pg_temp.legacy_entry_fix(before->'before')) ELSE '{}'::jsonb END
        || CASE WHEN before ? 'after' THEN jsonb_build_object('after', pg_temp.legacy_entry_fix(before->'after')) ELSE '{}'::jsonb END
    END
WHERE set IS DISTINCT FROM pg_temp.legacy_entry_fix(set)
   OR (before IS NOT NULL AND (
        before->'before' IS DISTINCT FROM pg_temp.legacy_entry_fix(before->'before')
     OR before->'after' IS DISTINCT FROM pg_temp.legacy_entry_fix(before->'after')));

ALTER TABLE core.events ENABLE TRIGGER events_guard_update;
ALTER TABLE core.events FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_amendments FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.draft_foods FORCE ROW LEVEL SECURITY;

DROP FUNCTION pg_temp.legacy_entry_fix(jsonb);
DROP FUNCTION pg_temp.legacy_food_fix(jsonb);

-- +goose Down
-- 不還原：改成 web 的資料已無法區分原本是 official 或 database，刪除的 source_urls 也無法復原。
-- 程式在降版後仍可讀取 web，所以不需要任何結構變更。
SELECT 1;
