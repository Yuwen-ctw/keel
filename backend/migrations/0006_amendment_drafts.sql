-- +goose Up
-- 修改提案的內容：每一列是一項修改（針對一筆已確認入帳的明細，修改白名單欄位或作廢）。
-- 草稿階段可整份替換（DELETE 後重新寫入）；確認後成為提案的永久紀錄，不可修改或刪除。
CREATE TABLE finance.amendment_drafts (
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
CREATE INDEX amendment_drafts_event_idx ON finance.amendment_drafts (event_id);
CREATE INDEX amendment_drafts_target_idx ON finance.amendment_drafts (target_id);

ALTER TABLE finance.amendment_drafts ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.amendment_drafts FORCE ROW LEVEL SECURITY;
CREATE POLICY amendment_drafts_isolation ON finance.amendment_drafts
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id));
CREATE POLICY amendment_drafts_delete_draft_only ON finance.amendment_drafts AS RESTRICTIVE FOR DELETE
    USING (EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id AND e.status = 'draft'));
GRANT DELETE ON finance.amendment_drafts TO keel_app;
REVOKE UPDATE ON finance.amendment_drafts FROM keel_app;

-- +goose Down
DROP TABLE finance.amendment_drafts;
