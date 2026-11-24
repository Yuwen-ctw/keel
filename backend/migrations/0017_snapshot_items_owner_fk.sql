-- +goose Up
-- 組成項目只能掛在同一位使用者的快照上：外鍵改為（快照 id, 使用者 id）。
-- RLS 只檢查項目本身的 user_id，外鍵檢查不受 RLS 限制，單靠 snapshot_id 無法擋下跨使用者的掛載。
-- 驗證外鍵時以擁有者身分查詢兩張表：在同一交易內暫時取消 FORCE RLS，讓驗證涵蓋所有使用者的既有資料。
ALTER TABLE analytics.net_worth_snapshots NO FORCE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshot_items NO FORCE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshots
    ADD CONSTRAINT net_worth_snapshots_id_user_key UNIQUE (id, user_id);
ALTER TABLE analytics.net_worth_snapshot_items
    DROP CONSTRAINT net_worth_snapshot_items_snapshot_id_fkey;
ALTER TABLE analytics.net_worth_snapshot_items
    ADD CONSTRAINT net_worth_snapshot_items_snapshot_fkey
    FOREIGN KEY (snapshot_id, user_id) REFERENCES analytics.net_worth_snapshots (id, user_id);
ALTER TABLE analytics.net_worth_snapshots FORCE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshot_items FORCE ROW LEVEL SECURITY;

-- +goose Down
ALTER TABLE analytics.net_worth_snapshots NO FORCE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshot_items NO FORCE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshot_items
    DROP CONSTRAINT net_worth_snapshot_items_snapshot_fkey;
ALTER TABLE analytics.net_worth_snapshot_items
    ADD CONSTRAINT net_worth_snapshot_items_snapshot_id_fkey
    FOREIGN KEY (snapshot_id) REFERENCES analytics.net_worth_snapshots (id);
ALTER TABLE analytics.net_worth_snapshots
    DROP CONSTRAINT net_worth_snapshots_id_user_key;
ALTER TABLE analytics.net_worth_snapshots FORCE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshot_items FORCE ROW LEVEL SECURITY;
