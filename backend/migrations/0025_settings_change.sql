-- +goose Up
-- 設定變更草稿：AI 提出分類、預算規則、指標的變更，使用者確認後一次套用。
ALTER TABLE core.events DROP CONSTRAINT events_kind_check;
ALTER TABLE core.events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('general', 'salary', 'amendment', 'snapshot_revision', 'settings_change'));

-- 給沒有自己明細表的模組存放草稿內容（目前只有 settings_change 使用）。
-- 既有的狀態保護 trigger 讓已確認、已捨棄事件的整列（含 content）不可再改。
ALTER TABLE core.events ADD COLUMN content jsonb
    CHECK (content IS NULL OR jsonb_typeof(content) = 'object');

-- +goose Down
ALTER TABLE core.events DROP COLUMN content;
-- 已有設定變更事件時降版會失敗：事件是使用者紀錄，不在降版時刪除。
ALTER TABLE core.events DROP CONSTRAINT events_kind_check;
ALTER TABLE core.events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('general', 'salary', 'amendment', 'snapshot_revision'));
