-- +goose Up
-- 對話保存目前使用的模型。既有對話以最新一筆回覆用量的模型回填，沒有回覆用量的用預設模型。
ALTER TABLE chat.conversations ADD COLUMN model text;

-- 回填需讀取 llm_usage 並更新所有使用者的對話：暫時解除 FORCE，讓資料表擁有者略過 RLS，完成後恢復。
ALTER TABLE chat.conversations NO FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.llm_usage NO FORCE ROW LEVEL SECURITY;
UPDATE chat.conversations c
SET model = coalesce(
    (SELECT u.model FROM chat.llm_usage u
     WHERE u.conversation_id = c.id AND u.kind = 'reply'
     ORDER BY u.created_at DESC, u.id DESC LIMIT 1),
    'gemini-3.5-flash-lite');
ALTER TABLE chat.conversations FORCE ROW LEVEL SECURITY;
ALTER TABLE chat.llm_usage FORCE ROW LEVEL SECURITY;

ALTER TABLE chat.conversations ALTER COLUMN model SET NOT NULL;
ALTER TABLE chat.conversations ADD CONSTRAINT conversations_model_len
    CHECK (char_length(model) BETWEEN 1 AND 100);

-- +goose Down
ALTER TABLE chat.conversations DROP COLUMN model;
