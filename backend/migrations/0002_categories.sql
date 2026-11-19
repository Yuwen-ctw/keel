-- +goose Up
CREATE SCHEMA finance;

CREATE TABLE finance.categories (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES core.users (id),
    kind        text NOT NULL CHECK (kind IN ('expense', 'budget', 'income', 'tag')),
    name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 50),
    parent_id   uuid REFERENCES finance.categories (id),
    status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    merged_into uuid REFERENCES finance.categories (id),
    nature      text CHECK (nature IN ('consumption', 'business_cost')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    CHECK (nature IS NULL OR kind = 'expense'),
    CHECK (kind <> 'tag' OR parent_id IS NULL),
    CHECK (merged_into IS DISTINCT FROM id),
    CONSTRAINT categories_unique_name UNIQUE NULLS NOT DISTINCT (user_id, kind, parent_id, name)
);

CREATE TABLE finance.category_changes (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES core.users (id),
    category_id uuid NOT NULL REFERENCES finance.categories (id),
    action      text NOT NULL CHECK (action IN ('create', 'rename', 'archive', 'merge', 'unmerge', 'set_nature')),
    before      jsonb,
    after       jsonb,
    changed_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX category_changes_category_idx ON finance.category_changes (category_id);

ALTER TABLE finance.categories ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.categories FORCE ROW LEVEL SECURITY;
CREATE POLICY categories_isolation ON finance.categories
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

ALTER TABLE finance.category_changes ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.category_changes FORCE ROW LEVEL SECURITY;
CREATE POLICY category_changes_isolation ON finance.category_changes
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

-- 沿 merged_into 往上找最終分類（最多 10 層）；SECURITY INVOKER，RLS 照常生效。
-- +goose StatementBegin
CREATE FUNCTION finance.resolve_category(p_id uuid) RETURNS uuid
LANGUAGE sql
STABLE
SET search_path = pg_catalog, finance
AS $$
    WITH RECURSIVE chain (id, merged_into, depth) AS (
        SELECT c.id, c.merged_into, 0 FROM finance.categories c WHERE c.id = p_id
        UNION ALL
        SELECT c.id, c.merged_into, chain.depth + 1
        FROM chain JOIN finance.categories c ON c.id = chain.merged_into
        WHERE chain.depth < 10
    )
    SELECT id FROM chain ORDER BY depth DESC LIMIT 1;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION finance.effective_nature(p_id uuid) RETURNS text
LANGUAGE sql
STABLE
SET search_path = pg_catalog, finance
AS $$
    SELECT coalesce(c.nature, p.nature, 'consumption')
    FROM finance.categories c
    LEFT JOIN finance.categories p ON p.id = finance.resolve_category(c.parent_id)
    WHERE c.id = finance.resolve_category(p_id);
$$;
-- +goose StatementEnd

GRANT USAGE ON SCHEMA finance TO keel_app;
GRANT SELECT, INSERT, UPDATE ON ALL TABLES IN SCHEMA finance TO keel_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA finance GRANT SELECT, INSERT, UPDATE ON TABLES TO keel_app;
GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA finance TO keel_app;
-- 稽核紀錄不可修改、不可刪除。
REVOKE UPDATE ON finance.category_changes FROM keel_app;

-- +goose Down
DROP FUNCTION finance.effective_nature(uuid);
DROP FUNCTION finance.resolve_category(uuid);
DROP TABLE finance.category_changes;
DROP TABLE finance.categories;
DROP SCHEMA finance;
