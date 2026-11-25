-- +goose Up

-- 每日清理分批刪除：一次刪太多列時，每列在 trigger 取的 advisory lock 會撐爆共享記憶體，
-- 整批回滾後每天都失敗，孤兒永遠清不掉。改為每次最多 max_rows 筆，由呼叫端重複呼叫到刪完。
DROP FUNCTION chat.delete_stale_attachments(timestamptz);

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
        WHERE s.created_at < older_than
          AND NOT EXISTS (SELECT 1 FROM chat.messages m WHERE s.id = ANY (m.attachment_ids))
        ORDER BY s.created_at, s.id
        LIMIT max_rows
    )
    RETURNING a.storage_key;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION chat.delete_stale_attachments(timestamptz, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION chat.delete_stale_attachments(timestamptz, integer) TO keel_app;

-- +goose Down
DROP FUNCTION chat.delete_stale_attachments(timestamptz, integer);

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
