-- +goose Up
-- 模型呼叫用量：每次模型呼叫一列，只新增不修改。只存 token，金額由後端價格表換算。
-- user_message_id / assistant_message_id：回覆用的呼叫連到觸發的使用者訊息與保存的 AI 回覆；
-- 回覆失敗而沒有保存 AI 回覆時 assistant_message_id 為空；標題與摘要兩者皆為空。
CREATE TABLE chat.llm_usage (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id              uuid NOT NULL REFERENCES core.users (id),
    conversation_id      uuid NOT NULL REFERENCES chat.conversations (id),
    user_message_id      uuid REFERENCES chat.messages (id),
    assistant_message_id uuid REFERENCES chat.messages (id),
    kind                 text NOT NULL CHECK (kind IN ('reply', 'title', 'summary')),
    model                text NOT NULL,
    prompt_tokens        integer NOT NULL DEFAULT 0 CHECK (prompt_tokens >= 0),
    cached_tokens        integer NOT NULL DEFAULT 0 CHECK (cached_tokens >= 0),
    output_tokens        integer NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    thinking_tokens      integer NOT NULL DEFAULT 0 CHECK (thinking_tokens >= 0),
    tool_prompt_tokens   integer NOT NULL DEFAULT 0 CHECK (tool_prompt_tokens >= 0),
    created_at           timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX llm_usage_assistant_message_idx ON chat.llm_usage (assistant_message_id);
CREATE INDEX llm_usage_user_created_idx ON chat.llm_usage (user_id, created_at);

ALTER TABLE chat.llm_usage ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat.llm_usage FORCE ROW LEVEL SECURITY;
CREATE POLICY llm_usage_isolation ON chat.llm_usage
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM chat.conversations c WHERE c.id = conversation_id));
REVOKE ALL ON chat.llm_usage FROM keel_app;
GRANT SELECT, INSERT ON chat.llm_usage TO keel_app;

-- +goose Down
DROP TABLE chat.llm_usage;
