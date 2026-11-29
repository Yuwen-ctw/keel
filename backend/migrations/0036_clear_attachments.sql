-- +goose Up
-- 附件的儲存 key 改為 <user_id>/<uuid>，既有附件不保留：清空所有訊息的附件引用，再刪除所有附件列。訊息文字保留。
-- 儲存區裡的舊檔案沒有資料列，由每日對帳在寬限期後刪除。
-- 先以與送出訊息相同的順序（附件 → 訊息）鎖住兩張表，交易期間沒有並行寫入，也不會與 AppendMessage 互相等待而死結。
LOCK TABLE chat.attachments, chat.messages IN ACCESS EXCLUSIVE MODE;

-- 跨所有使用者更新訊息：暫時解除 FORCE，讓資料表擁有者略過 RLS，完成後恢復。
ALTER TABLE chat.messages NO FORCE ROW LEVEL SECURITY;
UPDATE chat.messages SET attachment_ids = '{}' WHERE attachment_ids <> '{}';
ALTER TABLE chat.messages FORCE ROW LEVEL SECURITY;

-- TRUNCATE 不受 RLS 影響，也不逐列觸發刪除守門 trigger（每列一個 advisory lock，附件多時會耗盡共享鎖表）；
-- 引用已在上面清空，不需要守門檢查。
TRUNCATE chat.attachments;

-- +goose Down
-- 已刪除的附件與訊息引用無法還原；不執行任何語句。
