-- +goose Up
-- 對話可以刪除（chat.DeleteConversation）：訊息與對話列一併刪除，用量保留。
-- 用量列的三個外鍵改為 ON DELETE SET NULL：外鍵的參照動作由資料庫執行，keel_app 不需要 llm_usage 的 UPDATE 權限。
-- 重建外鍵時的驗證查詢與刪除既有封存對話都需跨所有使用者：暫時解除 FORCE，讓資料表擁有者略過 RLS，完成後恢復。
ALTER TABLE chat.conversations NO FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.messages NO FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.llm_usage NO FORCE ROW LEVEL SECURITY;

ALTER TABLE chat.llm_usage ALTER COLUMN conversation_id DROP NOT NULL;
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_conversation_id_fkey;
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_user_message_id_fkey;
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_assistant_message_id_fkey;
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_conversation_id_fkey
    FOREIGN KEY (conversation_id) REFERENCES chat.conversations (id) ON DELETE SET NULL;
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_user_message_id_fkey
    FOREIGN KEY (user_message_id) REFERENCES chat.messages (id) ON DELETE SET NULL;
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_assistant_message_id_fkey
    FOREIGN KEY (assistant_message_id) REFERENCES chat.messages (id) ON DELETE SET NULL;

-- 對話不再有封存狀態：刪除既有的已封存對話（先刪訊息再刪對話，用量保留，不做草稿檢查，相關事件同樣保留）。
DELETE FROM chat.messages m USING chat.conversations c WHERE m.conversation_id = c.id AND c.archived;
DELETE FROM chat.conversations WHERE archived;

ALTER TABLE chat.conversations FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.messages FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.llm_usage FORCE ROW LEVEL SECURITY;

ALTER TABLE chat.conversations DROP COLUMN archived;

-- 對話刪除後才寫入的用量（背景標題、摘要，或與刪除競爭的回覆）以 NULL 對話 ID 保留，照常計入每日上限；
-- 有對話 ID 時仍須是自己看得到的對話。
DROP POLICY llm_usage_isolation ON chat.llm_usage;
CREATE POLICY llm_usage_isolation ON chat.llm_usage
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND (conversation_id IS NULL
                     OR EXISTS (SELECT 1 FROM chat.conversations c WHERE c.id = conversation_id)));

-- 訊息仍不可修改（不授予 UPDATE）；唯一的刪除入口是 DeleteConversation。
GRANT DELETE ON chat.conversations, chat.messages TO keel_app;

-- +goose Down
REVOKE DELETE ON chat.conversations, chat.messages FROM keel_app;
-- 恢復 0019 的政策（對話 ID 必須指向看得到的對話）。
DROP POLICY llm_usage_isolation ON chat.llm_usage;
CREATE POLICY llm_usage_isolation ON chat.llm_usage
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM chat.conversations c WHERE c.id = conversation_id));
ALTER TABLE chat.conversations ADD COLUMN archived boolean NOT NULL DEFAULT false;

-- 已被清為 NULL 的用量列（所屬對話已刪除）無法還原，刪除；與重建外鍵的驗證查詢同樣需跨所有使用者，暫時解除 FORCE。
ALTER TABLE chat.conversations NO FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.messages NO FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.llm_usage NO FORCE ROW LEVEL SECURITY;
DELETE FROM chat.llm_usage WHERE conversation_id IS NULL;
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_conversation_id_fkey;
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_user_message_id_fkey;
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_assistant_message_id_fkey;
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_conversation_id_fkey
    FOREIGN KEY (conversation_id) REFERENCES chat.conversations (id);
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_user_message_id_fkey
    FOREIGN KEY (user_message_id) REFERENCES chat.messages (id);
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_assistant_message_id_fkey
    FOREIGN KEY (assistant_message_id) REFERENCES chat.messages (id);
ALTER TABLE chat.llm_usage ALTER COLUMN conversation_id SET NOT NULL;
ALTER TABLE chat.conversations FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.messages FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.llm_usage FORCE ROW LEVEL SECURITY;
