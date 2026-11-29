-- +goose Up
-- 附件的儲存 key 改為 <user_id>/<uuid>，既有附件不保留：清空所有訊息的附件引用，再刪除所有附件列。
-- 先清引用，刪除守門 trigger（attachments_referenced_guard）才不會擋下被引用的附件；訊息文字保留。
-- 儲存區裡的舊檔案沒有資料列，由每日對帳在寬限期後刪除。
-- 跨所有使用者：暫時解除 FORCE，讓資料表擁有者略過 RLS，完成後恢復。
ALTER TABLE chat.messages NO FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.attachments NO FORCE ROW LEVEL SECURITY;

UPDATE chat.messages SET attachment_ids = '{}' WHERE attachment_ids <> '{}';
DELETE FROM chat.attachments;

ALTER TABLE chat.messages FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.attachments FORCE ROW LEVEL SECURITY;

-- +goose Down
-- 已刪除的附件與訊息引用無法還原；不執行任何語句。
