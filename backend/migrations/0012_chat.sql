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

-- 附件的內容存在 blob，這裡只留中繼資料。未被訊息引用的附件可以刪除（使用者移除或每日清理），
-- 已被引用的由下方 trigger 保證不可刪除。storage_key 與列一對一：刪一列就刪它的檔案。
CREATE TABLE chat.attachments (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES core.users (id),
    content_type text NOT NULL CHECK (content_type IN ('image/jpeg', 'image/png', 'image/webp')),
    size_bytes   int NOT NULL CHECK (size_bytes BETWEEN 1 AND 10485760),
    sha256       text NOT NULL,
    storage_key  text NOT NULL UNIQUE,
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
GRANT SELECT, INSERT, DELETE ON chat.attachments TO keel_app;
GRANT SELECT, INSERT, UPDATE ON chat.user_instructions TO keel_app;

-- 已被訊息引用的附件不可刪除。先取與送出訊息（chat.AppendMessage 取同 key 的共享鎖）互斥的排他鎖：
-- 送出中的訊息提交後才檢查引用；檢查用的查詢在取得鎖後才建立快照，因此看得到剛提交的訊息。
-- +goose StatementBegin
CREATE FUNCTION chat.attachments_referenced_guard() RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended(OLD.id::text, 0));
    IF EXISTS (SELECT 1 FROM chat.messages m WHERE OLD.id = ANY (m.attachment_ids)) THEN
        RAISE EXCEPTION 'attachment is referenced by a message' USING ERRCODE = '23503';
    END IF;
    RETURN OLD;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER attachments_referenced_guard
    BEFORE DELETE ON chat.attachments
    FOR EACH ROW EXECUTE FUNCTION chat.attachments_referenced_guard();

-- 擁有者也受 FORCE RLS 約束：以下政策只供下方 SECURITY DEFINER 函式（擁有者 keel_owner）跨使用者對帳；
-- trigger 在函式內以 keel_owner 身分執行時，也靠 messages 的政策看到引用。
CREATE POLICY attachments_owner_read ON chat.attachments
    FOR SELECT TO keel_owner
    USING (true);
CREATE POLICY attachments_owner_delete ON chat.attachments
    FOR DELETE TO keel_owner
    USING (true);
CREATE POLICY messages_owner_read ON chat.messages
    FOR SELECT TO keel_owner
    USING (true);

-- 儲存區歸屬識別：每個資料庫建立時各自產生一個 uuid，寫進儲存區的歸屬標記 keel-storage-owner。
CREATE TABLE chat.storage_owner (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid()
);
INSERT INTO chat.storage_owner DEFAULT VALUES;
GRANT SELECT ON chat.storage_owner TO keel_app;

-- 每日清理：刪除建立超過 older_than（且一律超過 24 小時寬限期）、未被任何訊息引用的附件，
-- 每次最多 max_rows 筆（每列在 trigger 取一個 advisory lock，一次太多會耗盡共享記憶體），回傳 storage_key。
-- +goose StatementBegin
CREATE FUNCTION chat.delete_stale_attachments(older_than timestamptz, max_rows integer) RETURNS SETOF text
LANGUAGE sql
VOLATILE
SECURITY DEFINER
SET search_path = pg_catalog, chat
AS $$
    DELETE FROM chat.attachments a
    WHERE a.id IN (
        SELECT s.id FROM chat.attachments s
        WHERE s.created_at < LEAST(older_than, now() - interval '24 hours')
          AND NOT EXISTS (SELECT 1 FROM chat.messages m WHERE s.id = ANY (m.attachment_ids))
        ORDER BY s.created_at, s.id
        LIMIT max_rows
    )
    RETURNING a.storage_key;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION chat.delete_stale_attachments(timestamptz, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION chat.delete_stale_attachments(timestamptz, integer) TO keel_app;

-- 回傳傳入的 key 中，存在於任何使用者附件的那些。
-- +goose StatementBegin
CREATE FUNCTION chat.storage_keys_exist(keys text[]) RETURNS SETOF text
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, chat
AS $$
    SELECT a.storage_key FROM chat.attachments a WHERE a.storage_key = ANY (keys);
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION chat.storage_keys_exist(text[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION chat.storage_keys_exist(text[]) TO keel_app;

-- +goose Down
DROP FUNCTION chat.storage_keys_exist(text[]);
DROP FUNCTION chat.delete_stale_attachments(timestamptz, integer);
DROP TABLE chat.storage_owner;
DROP TABLE chat.user_instructions;
DROP TABLE chat.attachments;
DROP FUNCTION chat.attachments_referenced_guard();
DROP TABLE chat.messages;
DROP TABLE chat.conversations;
DROP SCHEMA chat;
