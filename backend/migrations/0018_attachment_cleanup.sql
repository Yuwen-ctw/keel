-- +goose Up

-- 未送出的附件可以刪除（使用者移除或每日對帳）；已被訊息引用的附件由下方 trigger 保證不可刪除。
GRANT DELETE ON chat.attachments TO keel_app;

-- +goose StatementBegin
CREATE FUNCTION chat.attachments_referenced_guard() RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    -- 與送出訊息（chat.AppendMessage 取同 key 的共享鎖）互斥：送出中的訊息提交後才檢查引用，
    -- 檢查用的查詢在鎖取得後才建立快照，因此看得到剛提交的訊息。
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

-- 擁有者也受 FORCE RLS 約束：以下政策只供下方 SECURITY DEFINER 函式（擁有者 keel_owner）跨使用者對帳。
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

-- 儲存區歸屬識別：每個資料庫套用 migration 時各自產生一個 uuid，寫進儲存區的歸屬標記。
CREATE TABLE chat.storage_owner (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid()
);
INSERT INTO chat.storage_owner DEFAULT VALUES;
REVOKE ALL ON chat.storage_owner FROM keel_app;
GRANT SELECT ON chat.storage_owner TO keel_app;

-- 刪除建立時間早於 older_than 且未被任何訊息引用的附件，回傳被刪列的 storage_key。
-- +goose StatementBegin
CREATE FUNCTION chat.delete_stale_attachments(older_than timestamptz) RETURNS SETOF text
LANGUAGE sql
VOLATILE
SECURITY DEFINER
SET search_path = pg_catalog, chat
AS $$
    DELETE FROM chat.attachments a
    WHERE a.created_at < older_than
      AND NOT EXISTS (SELECT 1 FROM chat.messages m WHERE a.id = ANY (m.attachment_ids))
    RETURNING a.storage_key;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION chat.delete_stale_attachments(timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION chat.delete_stale_attachments(timestamptz) TO keel_app;

-- 回傳傳入的 key 中，存在於任何使用者附件的那些。
-- +goose StatementBegin
CREATE FUNCTION chat.storage_keys_exist(keys text[]) RETURNS SETOF text
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, chat
AS $$
    SELECT DISTINCT a.storage_key FROM chat.attachments a WHERE a.storage_key = ANY (keys);
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION chat.storage_keys_exist(text[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION chat.storage_keys_exist(text[]) TO keel_app;

-- +goose Down
DROP FUNCTION chat.storage_keys_exist(text[]);
DROP FUNCTION chat.delete_stale_attachments(timestamptz);
DROP TABLE chat.storage_owner;
DROP POLICY messages_owner_read ON chat.messages;
DROP POLICY attachments_owner_delete ON chat.attachments;
DROP POLICY attachments_owner_read ON chat.attachments;
DROP TRIGGER attachments_referenced_guard ON chat.attachments;
DROP FUNCTION chat.attachments_referenced_guard();
REVOKE DELETE ON chat.attachments FROM keel_app;
