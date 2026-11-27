-- +goose Up
-- 營養查詢（工具內另外呼叫一次模型並開啟 Google 搜尋）的用量記為 food_lookup，同樣計入每日上限。
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_kind_check;
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_kind_check
    CHECK (kind IN ('reply', 'title', 'summary', 'food_lookup'));

-- +goose Down
-- 以擁有者身分執行，暫時取消 FORCE RLS，讓刪除涵蓋所有使用者的營養查詢用量。
ALTER TABLE chat.llm_usage NO FORCE ROW LEVEL SECURITY;
DELETE FROM chat.llm_usage WHERE kind = 'food_lookup';
ALTER TABLE chat.llm_usage FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_kind_check;
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_kind_check
    CHECK (kind IN ('reply', 'title', 'summary'));
