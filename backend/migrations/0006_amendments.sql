-- +goose Up
-- 修改提案的修改項目：每一列是一項修改（針對一筆已確認入帳的明細，修改白名單欄位或作廢）。
-- 草稿階段可整份替換（DELETE 後重新寫入）；確認後成為提案的永久紀錄，不可修改或刪除。
CREATE TABLE finance.amendments (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES core.users (id),
    event_id   uuid NOT NULL REFERENCES core.events (id),
    position   int NOT NULL DEFAULT 0,
    target     text NOT NULL CHECK (target IN ('expense_line', 'income_line', 'budget_entry', 'transfer', 'balance_snapshot')),
    target_id  uuid NOT NULL,
    action     text NOT NULL CHECK (action IN ('update', 'void')),
    set_fields jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(set_fields) = 'object'),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX amendments_event_idx ON finance.amendments (event_id);
CREATE INDEX amendments_target_idx ON finance.amendments (target_id);

ALTER TABLE finance.amendments ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.amendments FORCE ROW LEVEL SECURITY;
CREATE POLICY amendments_isolation ON finance.amendments
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id));
CREATE POLICY amendments_delete_draft_only ON finance.amendments AS RESTRICTIVE FOR DELETE
    USING (EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id AND e.status = 'draft'));
GRANT DELETE ON finance.amendments TO keel_app;
REVOKE UPDATE ON finance.amendments FROM keel_app;

-- +goose Down
DROP TABLE finance.amendments;
