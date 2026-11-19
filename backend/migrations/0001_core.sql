-- +goose Up
CREATE SCHEMA core;

CREATE TABLE core.users (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    subject    text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose StatementBegin
CREATE FUNCTION core.ensure_user(p_subject text) RETURNS uuid
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, core
AS $$
DECLARE
    v_id uuid;
BEGIN
    INSERT INTO core.users (subject) VALUES (p_subject)
    ON CONFLICT (subject) DO NOTHING;
    SELECT id INTO v_id FROM core.users WHERE subject = p_subject;
    RETURN v_id;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION core.ensure_user(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION core.ensure_user(text) TO ledger_app;

CREATE TABLE core.events (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES core.users (id),
    kind         text NOT NULL CHECK (kind IN ('general', 'salary', 'amendment')),
    status       text NOT NULL CHECK (status IN ('draft', 'confirmed', 'discarded')),
    occurred_on  date NOT NULL,
    source_type  text,
    source_ref   text,
    note         text,
    created_at   timestamptz NOT NULL DEFAULT now(),
    confirmed_at timestamptz
);
CREATE INDEX events_user_occurred_idx ON core.events (user_id, occurred_on);

CREATE TABLE core.record_changes (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES core.users (id),
    event_id     uuid NOT NULL REFERENCES core.events (id),
    target_table text NOT NULL,
    target_id    uuid NOT NULL,
    before       jsonb,
    after        jsonb,
    changed_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX record_changes_event_idx ON core.record_changes (event_id);

ALTER TABLE core.events ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.events FORCE ROW LEVEL SECURITY;
CREATE POLICY events_isolation ON core.events
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

ALTER TABLE core.record_changes ENABLE ROW LEVEL SECURITY;
ALTER TABLE core.record_changes FORCE ROW LEVEL SECURITY;
CREATE POLICY record_changes_isolation ON core.record_changes
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

-- 權限：不給 DELETE；已入帳資料以 voided_at 作廢。
GRANT USAGE ON SCHEMA core TO ledger_app;
GRANT SELECT, INSERT, UPDATE ON ALL TABLES IN SCHEMA core TO ledger_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA core GRANT SELECT, INSERT, UPDATE ON TABLES TO ledger_app;
-- users 不是使用者資料表，只能經由 core.ensure_user 存取。
REVOKE ALL ON core.users FROM ledger_app;
-- 稽核紀錄不可修改。
REVOKE UPDATE ON core.record_changes FROM ledger_app;

-- +goose Down
DROP TABLE core.record_changes;
DROP TABLE core.events;
DROP FUNCTION core.ensure_user(text);
DROP TABLE core.users;
DROP SCHEMA core;
