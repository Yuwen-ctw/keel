-- +goose Up
-- 範本改為可真正刪除；舊範本 payload 移除讀回時才有的唯讀欄位（id、current）。
GRANT DELETE ON core.recurring_templates TO keel_app;
ALTER TABLE core.recurring_templates NO FORCE ROW LEVEL SECURITY;
UPDATE core.recurring_templates t
SET payload = jsonb_set(t.payload, '{finance}', (
    SELECT jsonb_object_agg(k, CASE WHEN jsonb_typeof(v) = 'array'
        THEN (SELECT coalesce(jsonb_agg(CASE WHEN jsonb_typeof(e) = 'object' THEN e - 'id' - 'current' ELSE e END ORDER BY n), '[]'::jsonb)
              FROM jsonb_array_elements(v) WITH ORDINALITY AS a(e, n))
        ELSE v END)
    FROM jsonb_each(t.payload->'finance') AS x(k, v)))
WHERE jsonb_typeof(t.payload->'finance') = 'object' AND t.payload->'finance' <> '{}'::jsonb;
ALTER TABLE core.recurring_templates FORCE ROW LEVEL SECURITY;

-- +goose Down
REVOKE DELETE ON core.recurring_templates FROM keel_app;
