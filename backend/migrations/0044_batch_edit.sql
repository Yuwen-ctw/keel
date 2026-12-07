-- +goose Up
-- 批次修改草稿：一組已入帳支出套用同一組變更（消費類型、加上或移除標籤），使用者在卡片勾選後確認。
ALTER TABLE core.events DROP CONSTRAINT events_kind_check;
ALTER TABLE core.events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('general', 'salary', 'amendment', 'snapshot_revision', 'settings_change', 'meal', 'meal_amendment', 'batch_edit'));

-- 每個批次修改事件一列：變更與候選清單（[{line_id, selected}]，依清單順序）。
-- 草稿階段可整份替換（DELETE 後重新寫入），讀取時把不能套用的列取消勾選（只能改 candidates）；
-- 確認後成為永久紀錄，不可修改或刪除。
-- 明細不設外鍵：候選只是指向已入帳支出的清單，能否套用在讀取與確認時逐筆檢查。
CREATE TABLE finance.batch_edits (
    event_id   uuid PRIMARY KEY REFERENCES core.events (id),
    user_id    uuid NOT NULL REFERENCES core.users (id),
    target     text NOT NULL CHECK (target IN ('expense_line')),
    changes    jsonb NOT NULL CHECK (jsonb_typeof(changes) = 'object'),
    candidates jsonb NOT NULL CHECK (jsonb_typeof(candidates) = 'array'),
    created_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE finance.batch_edits ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.batch_edits FORCE ROW LEVEL SECURITY;
CREATE POLICY batch_edits_isolation ON finance.batch_edits
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id));
CREATE POLICY batch_edits_delete_draft_only ON finance.batch_edits AS RESTRICTIVE FOR DELETE
    USING (EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id AND e.status = 'draft'));
CREATE POLICY batch_edits_update_draft_only ON finance.batch_edits AS RESTRICTIVE FOR UPDATE
    USING (EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id AND e.status = 'draft'));
GRANT DELETE ON finance.batch_edits TO keel_app;
REVOKE UPDATE ON finance.batch_edits FROM keel_app;
GRANT UPDATE (candidates) ON finance.batch_edits TO keel_app;

-- +goose Down
DROP TABLE finance.batch_edits;
-- 已有批次修改事件時降版會失敗：事件是使用者紀錄，不在降版時刪除。
ALTER TABLE core.events DROP CONSTRAINT events_kind_check;
ALTER TABLE core.events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('general', 'salary', 'amendment', 'snapshot_revision', 'settings_change', 'meal', 'meal_amendment'));
