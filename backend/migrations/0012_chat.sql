-- +goose Up
CREATE SCHEMA chat;

CREATE TABLE chat.conversations (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id        uuid NOT NULL REFERENCES core.users (id),
    title          text NOT NULL DEFAULT '' CHECK (char_length(title) <= 60),
    summary        text NOT NULL DEFAULT '',
    -- summary 已涵蓋到的訊息 seq（含）；之後的訊息尚未濃縮。
    summary_upto_seq bigint NOT NULL DEFAULT 0 CHECK (summary_upto_seq >= 0),
    archived       boolean NOT NULL DEFAULT false,
    created_at     timestamptz NOT NULL DEFAULT now(),
    last_active_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX conversations_user_active_idx ON chat.conversations (user_id, last_active_at DESC);

-- 訊息只能新增：keel_app 沒有 UPDATE／DELETE 權限。
CREATE TABLE chat.messages (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         uuid NOT NULL REFERENCES core.users (id),
    conversation_id uuid NOT NULL REFERENCES chat.conversations (id),
    seq             bigint NOT NULL,
    role            text NOT NULL CHECK (role IN ('user', 'assistant')),
    content         text NOT NULL,
    attachment_ids  uuid[] NOT NULL DEFAULT '{}',
    event_ids       uuid[] NOT NULL DEFAULT '{}',
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (conversation_id, seq)
);

-- 附件只能新增；內容存在 blob，這裡只留中繼資料。
CREATE TABLE chat.attachments (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES core.users (id),
    content_type text NOT NULL CHECK (content_type IN ('image/jpeg', 'image/png', 'image/webp')),
    size_bytes   int NOT NULL CHECK (size_bytes BETWEEN 1 AND 10485760),
    sha256       text NOT NULL,
    storage_key  text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE chat.user_instructions (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES core.users (id),
    text       text NOT NULL CHECK (char_length(text) BETWEEN 1 AND 500),
    status     text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX user_instructions_user_idx ON chat.user_instructions (user_id, created_at);

ALTER TABLE chat.conversations ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat.conversations FORCE ROW LEVEL SECURITY;
CREATE POLICY conversations_isolation ON chat.conversations
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

ALTER TABLE chat.messages ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat.messages FORCE ROW LEVEL SECURITY;
CREATE POLICY messages_isolation ON chat.messages
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM chat.conversations c WHERE c.id = conversation_id));

ALTER TABLE chat.attachments ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat.attachments FORCE ROW LEVEL SECURITY;
CREATE POLICY attachments_isolation ON chat.attachments
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

ALTER TABLE chat.user_instructions ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat.user_instructions FORCE ROW LEVEL SECURITY;
CREATE POLICY user_instructions_isolation ON chat.user_instructions
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

GRANT USAGE ON SCHEMA chat TO keel_app;
GRANT SELECT, INSERT, UPDATE ON chat.conversations TO keel_app;
GRANT SELECT, INSERT ON chat.messages TO keel_app;
GRANT SELECT, INSERT ON chat.attachments TO keel_app;
GRANT SELECT, INSERT, UPDATE ON chat.user_instructions TO keel_app;

-- +goose Down
DROP TABLE chat.user_instructions;
DROP TABLE chat.attachments;
DROP TABLE chat.messages;
DROP TABLE chat.conversations;
DROP SCHEMA chat;
