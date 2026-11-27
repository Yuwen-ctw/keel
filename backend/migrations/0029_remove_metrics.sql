-- +goose Up
-- 移除指標功能：仍為草稿且含 metric_ 操作的設定變更改為已捨棄（已確認、已捨棄的事件依狀態保護不動），再刪除兩張指標表。
-- 以擁有者身分執行，暫時取消 FORCE RLS，讓更新涵蓋所有使用者的草稿。
ALTER TABLE core.events NO FORCE ROW LEVEL SECURITY;
UPDATE core.events SET status = 'discarded'
WHERE kind = 'settings_change' AND status = 'draft'
  AND content->'ops' @? '$[*] ? (@.op like_regex "^metric_")';
ALTER TABLE core.events FORCE ROW LEVEL SECURITY;

DROP TABLE analytics.metric_definition_changes;
DROP TABLE analytics.metric_definitions;

-- +goose Down
-- 重建空表（結構同移除前），不還原資料與事件狀態。
CREATE TABLE analytics.metric_definitions (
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

CREATE TABLE analytics.metric_definition_changes (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES core.users (id),
    definition_id uuid NOT NULL REFERENCES analytics.metric_definitions (id),
    action        text NOT NULL CHECK (action IN ('create', 'update', 'archive')),
    before        jsonb,
    after         jsonb,
    changed_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX metric_definition_changes_definition_idx ON analytics.metric_definition_changes (definition_id);

ALTER TABLE analytics.metric_definitions ENABLE ROW LEVEL SECURITY;
ALTER TABLE analytics.metric_definitions FORCE ROW LEVEL SECURITY;
CREATE POLICY metric_definitions_isolation ON analytics.metric_definitions
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

ALTER TABLE analytics.metric_definition_changes ENABLE ROW LEVEL SECURITY;
ALTER TABLE analytics.metric_definition_changes FORCE ROW LEVEL SECURITY;
CREATE POLICY metric_definition_changes_isolation ON analytics.metric_definition_changes
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

GRANT SELECT, INSERT, UPDATE ON analytics.metric_definitions TO keel_app;
GRANT SELECT, INSERT ON analytics.metric_definition_changes TO keel_app;
