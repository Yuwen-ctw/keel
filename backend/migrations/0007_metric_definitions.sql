-- +goose Up
-- 指標與報表定義：計算方式是使用者的資料（spec 為一組有正負號的篩選加總）。
CREATE TABLE finance.metric_definitions (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES core.users (id),
    kind       text NOT NULL CHECK (kind IN ('ratio', 'report')),
    name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 50),
    year       int CHECK (year IS NULL OR (kind = 'report' AND year BETWEEN 1900 AND 9999)),
    spec       jsonb NOT NULL,
    status     text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT metric_definitions_unique_name UNIQUE NULLS NOT DISTINCT (user_id, name, year)
);

CREATE TABLE finance.metric_definition_changes (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES core.users (id),
    definition_id uuid NOT NULL REFERENCES finance.metric_definitions (id),
    action        text NOT NULL CHECK (action IN ('create', 'update', 'archive')),
    before        jsonb,
    after         jsonb,
    changed_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX metric_definition_changes_definition_idx ON finance.metric_definition_changes (definition_id);

ALTER TABLE finance.metric_definitions ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.metric_definitions FORCE ROW LEVEL SECURITY;
CREATE POLICY metric_definitions_isolation ON finance.metric_definitions
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

ALTER TABLE finance.metric_definition_changes ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.metric_definition_changes FORCE ROW LEVEL SECURITY;
CREATE POLICY metric_definition_changes_isolation ON finance.metric_definition_changes
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

-- 權限沿用 finance 的預設（SELECT/INSERT/UPDATE，無 DELETE；定義以封存取代刪除）。
-- 稽核紀錄不可修改、不可刪除。
REVOKE UPDATE ON finance.metric_definition_changes FROM keel_app;

-- +goose Down
DROP TABLE finance.metric_definition_changes;
DROP TABLE finance.metric_definitions;
