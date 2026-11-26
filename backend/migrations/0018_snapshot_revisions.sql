-- +goose Up
-- 快照修正：使用者確認後，以重算結果改寫一筆排程計算的月底淨值快照。
ALTER TABLE core.events DROP CONSTRAINT events_kind_check;
ALTER TABLE core.events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('general', 'salary', 'amendment', 'snapshot_revision'));

-- 每個快照修正事件一列：before 為草稿產生時的快照內容（analytics.snapshot_state），after 為重算結果。
-- 草稿階段可整份替換（DELETE 後重新寫入）；確認後成為修正的永久紀錄。
CREATE TABLE analytics.snapshot_revisions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES core.users (id),
    event_id    uuid NOT NULL UNIQUE REFERENCES core.events (id),
    snapshot_id uuid NOT NULL,
    date        date NOT NULL,
    before      jsonb NOT NULL CHECK (jsonb_typeof(before) = 'object'),
    after       jsonb NOT NULL CHECK (jsonb_typeof(after) = 'object'),
    created_at  timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (snapshot_id, user_id) REFERENCES analytics.net_worth_snapshots (id, user_id)
);
CREATE INDEX snapshot_revisions_snapshot_idx ON analytics.snapshot_revisions (snapshot_id);

ALTER TABLE analytics.snapshot_revisions ENABLE ROW LEVEL SECURITY;
ALTER TABLE analytics.snapshot_revisions FORCE ROW LEVEL SECURITY;
CREATE POLICY snapshot_revisions_isolation ON analytics.snapshot_revisions
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id));
CREATE POLICY snapshot_revisions_delete_draft_only ON analytics.snapshot_revisions AS RESTRICTIVE FOR DELETE
    USING (EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id AND e.status = 'draft'));
REVOKE ALL ON analytics.snapshot_revisions FROM keel_app;
GRANT SELECT, INSERT, DELETE ON analytics.snapshot_revisions TO keel_app;

-- 快照目前的內容：淨值與依 position 排序的組成項目。草稿記下的 before 與確認時的比對都用這個函式，格式一致。
-- +goose StatementBegin
CREATE FUNCTION analytics.snapshot_state(p_snapshot uuid) RETURNS jsonb
LANGUAGE sql
STABLE
SET search_path = pg_catalog, analytics
AS $$
    SELECT jsonb_build_object(
        'net_worth', s.net_worth,
        'items', coalesce((
            SELECT jsonb_agg(jsonb_build_object('label', i.label, 'account_id', i.account_id, 'amount_twd', i.amount_twd)
                             ORDER BY i.position)
            FROM analytics.net_worth_snapshot_items i
            WHERE i.snapshot_id = s.id), '[]'::jsonb))
    FROM analytics.net_worth_snapshots s
    WHERE s.id = p_snapshot;
$$;
-- +goose StatementEnd
GRANT EXECUTE ON FUNCTION analytics.snapshot_state(uuid) TO keel_app;

-- 套用一筆快照修正：App 角色沒有快照的修改與刪除權限，只能經由這個函式改寫。
-- 只接受屬於目前使用者（app.user_id）、所屬事件仍是草稿（確認流程中）的修正；
-- 快照必須是排程計算的（computed），且目前內容等於修正前（before），否則以 55000 拒絕。
-- 以擁有者身分執行：可透過 events_owner_read 政策讀到所有使用者的事件，但仍以 app.user_id 比對修正列，只處理目前使用者的修正。
-- +goose StatementBegin
CREATE FUNCTION analytics.apply_snapshot_revision(p_revision uuid) RETURNS void
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = pg_catalog, analytics
AS $$
DECLARE
    r analytics.snapshot_revisions%ROWTYPE;
    src text;
BEGIN
    SELECT x.* INTO r
    FROM analytics.snapshot_revisions x
    JOIN core.events e ON e.id = x.event_id
    WHERE x.id = p_revision
      AND x.user_id = current_setting('app.user_id')::uuid
      AND e.status = 'draft';
    IF NOT FOUND THEN
        RAISE EXCEPTION 'snapshot revision % not applicable', p_revision
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    SELECT s.source INTO src FROM analytics.net_worth_snapshots s WHERE s.id = r.snapshot_id FOR UPDATE;
    IF src IS DISTINCT FROM 'computed' OR analytics.snapshot_state(r.snapshot_id) <> r.before THEN
        RAISE EXCEPTION 'snapshot % changed or not revisable', r.snapshot_id
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    UPDATE analytics.net_worth_snapshots
    SET net_worth = (r.after ->> 'net_worth')::numeric, source_ref = 'revision:' || r.event_id
    WHERE id = r.snapshot_id;
    DELETE FROM analytics.net_worth_snapshot_items WHERE snapshot_id = r.snapshot_id;
    INSERT INTO analytics.net_worth_snapshot_items (snapshot_id, user_id, position, label, account_id, amount_twd)
    SELECT r.snapshot_id, r.user_id, (t.ord - 1)::int, t.item ->> 'label',
           (t.item ->> 'account_id')::uuid, (t.item ->> 'amount_twd')::numeric
    FROM jsonb_array_elements(r.after -> 'items') WITH ORDINALITY AS t (item, ord);
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION analytics.apply_snapshot_revision(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION analytics.apply_snapshot_revision(uuid) TO keel_app;

-- +goose Down
DROP FUNCTION analytics.apply_snapshot_revision(uuid);
DROP FUNCTION analytics.snapshot_state(uuid);
DROP TABLE analytics.snapshot_revisions;
-- 已有快照修正事件時降版會失敗：事件是使用者紀錄，不在降版時刪除。
ALTER TABLE core.events DROP CONSTRAINT events_kind_check;
ALTER TABLE core.events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('general', 'salary', 'amendment'));
