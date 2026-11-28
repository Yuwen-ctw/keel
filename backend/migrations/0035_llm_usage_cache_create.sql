-- +goose Up
-- 建立顯式快取（cachedContents）的用量種類 cache_create：prompt_tokens 為建立的 token 數，計入每日上限。
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_kind_check;
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_kind_check
    CHECK (kind IN ('reply', 'title', 'summary', 'food_lookup', 'image_note', 'cache_create'));

-- +goose Down
-- 以擁有者身分執行，暫時取消 FORCE RLS，讓刪除涵蓋所有使用者的快取建立用量。
ALTER TABLE chat.llm_usage NO FORCE ROW LEVEL SECURITY;
DELETE FROM chat.llm_usage WHERE kind = 'cache_create';
ALTER TABLE chat.llm_usage FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.llm_usage DROP CONSTRAINT llm_usage_kind_check;
ALTER TABLE chat.llm_usage ADD CONSTRAINT llm_usage_kind_check
    CHECK (kind IN ('reply', 'title', 'summary', 'food_lookup', 'image_note'));
