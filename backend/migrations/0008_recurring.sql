-- +goose Up
-- 週期性範本：到期時由排程工作產生草稿（不自動入帳）。
CREATE TABLE core.recurring_templates (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES core.users (id),
    name         text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 50),
    event_kind   text NOT NULL CHECK (event_kind IN ('general', 'salary')),
    payload      jsonb NOT NULL DEFAULT '{}',
    every_months int NOT NULL CHECK (every_months BETWEEN 1 AND 12),
    day_of_month int NOT NULL CHECK (day_of_month BETWEEN 1 AND 31),
    next_on      date NOT NULL,
    status       text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX recurring_templates_user_idx ON core.recurring_templates (user_id, created_at);
CREATE INDEX recurring_templates_due_idx ON core.recurring_templates (next_on) WHERE status = 'active';

ALTER TABLE core.recurring_templates ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.recurring_templates FORCE ROW LEVEL SECURITY;
CREATE POLICY recurring_templates_isolation ON core.recurring_templates
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);
-- 只供 core.recurring_due（SECURITY DEFINER，擁有者 keel_owner）跨使用者讀取到期範本。
CREATE POLICY recurring_templates_owner_read ON core.recurring_templates
    FOR SELECT TO keel_owner
    USING (true);

-- 同一範本的同一期只會有一筆事件（source_ref = '<template_id>:<next_on>'），
-- 即使 next_on 被整份取代的 Update 改回已產生過的日期也不會重複。
CREATE UNIQUE INDEX events_recurring_ref_uniq ON core.events (user_id, source_ref)
    WHERE source_type = 'recurring';

-- +goose StatementBegin
CREATE FUNCTION core.recurring_due(p_today date)
RETURNS TABLE (user_id uuid, template_id uuid)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, core
AS $$
    SELECT t.user_id, t.id
    FROM core.recurring_templates t
    WHERE t.status = 'active' AND t.next_on <= p_today
    ORDER BY t.next_on, t.id;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION core.recurring_due(date) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.recurring_due(date) TO keel_app;

-- 範本以 paused 停用，不刪除：只給 SELECT、INSERT、UPDATE。
REVOKE ALL ON core.recurring_templates FROM keel_app;
GRANT SELECT, INSERT, UPDATE ON core.recurring_templates TO keel_app;

-- +goose Down
DROP FUNCTION core.recurring_due(date);
DROP INDEX core.events_recurring_ref_uniq;
DROP TABLE core.recurring_templates;
