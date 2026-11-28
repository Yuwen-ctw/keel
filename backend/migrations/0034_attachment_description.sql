-- +goose Up
-- 附件描述：模型第一次看到圖片後以 note_images 記錄，之後的對話以描述取代圖片。
ALTER TABLE chat.attachments ADD COLUMN description text CHECK (char_length(description) <= 1000);
GRANT UPDATE (description) ON chat.attachments TO keel_app;

-- 圖片描述的用量種類 image_note 同樣計入每日上限。
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_kind_check;
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_kind_check
    CHECK (kind IN ('reply', 'title', 'summary', 'food_lookup', 'image_note'));

-- +goose Down
-- 以擁有者身分執行，暫時取消 FORCE RLS，讓刪除涵蓋所有使用者的圖片描述用量。
ALTER TABLE chat.llm_usage NO FORCE ROW LEVEL SECURITY;
DELETE FROM chat.llm_usage WHERE kind = 'image_note';
ALTER TABLE chat.llm_usage FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_kind_check;
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_kind_check
    CHECK (kind IN ('reply', 'title', 'summary', 'food_lookup'));
REVOKE UPDATE (description) ON chat.attachments FROM keel_app;
ALTER TABLE chat.attachments DROP COLUMN description;
