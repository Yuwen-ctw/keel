-- +goose Up
-- AI 工具輸入輸出改用代號：使用者層級流水號（分類 c、帳戶 a、標的 i）與對話層級的代號登錄表。

-- 流水號計數表：每位使用者、每種類一列，只增不減。分類可硬刪除，所以不能用 max(ref_no)+1，否則刪除最大號後會重用。
CREATE TABLE finance.ref_counters (
    user_id uuid NOT NULL REFERENCES core.users (id),
    kind    text NOT NULL CHECK (kind IN ('c', 'a', 'i')),
    last_no int  NOT NULL CHECK (last_no >= 0),
    PRIMARY KEY (user_id, kind)
);
ALTER TABLE finance.ref_counters ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.ref_counters FORCE ROW LEVEL SECURITY;
CREATE POLICY ref_counters_isolation ON finance.ref_counters
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);
GRANT SELECT, INSERT, UPDATE ON finance.ref_counters TO keel_app;

ALTER TABLE finance.categories ADD COLUMN ref_no int;
ALTER TABLE finance.accounts ADD COLUMN ref_no int;
ALTER TABLE finance.instruments ADD COLUMN ref_no int;

-- 回填跨所有使用者：暫時解除 FORCE，讓資料表擁有者略過 RLS。依 (user_id, created_at, id) 從 1 起編號。
-- 回填路徑由 TestRefNoMigrationBackfill 保證：測試在有資料的資料庫上重跑本檔 Down 與 Up，驗證編號與計數表。
ALTER TABLE finance.categories NO FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.accounts NO FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.instruments NO FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.ref_counters NO FORCE ROW LEVEL SECURITY;

UPDATE finance.categories t SET ref_no = n.rn
FROM (SELECT id, row_number() OVER (PARTITION BY user_id ORDER BY created_at, id) AS rn FROM finance.categories) n
WHERE t.id = n.id;
UPDATE finance.accounts t SET ref_no = n.rn
FROM (SELECT id, row_number() OVER (PARTITION BY user_id ORDER BY created_at, id) AS rn FROM finance.accounts) n
WHERE t.id = n.id;
UPDATE finance.instruments t SET ref_no = n.rn
FROM (SELECT id, row_number() OVER (PARTITION BY user_id ORDER BY created_at, id) AS rn FROM finance.instruments) n
WHERE t.id = n.id;

INSERT INTO finance.ref_counters (user_id, kind, last_no)
SELECT user_id, 'c', max(ref_no) FROM finance.categories GROUP BY user_id
UNION ALL
SELECT user_id, 'a', max(ref_no) FROM finance.accounts GROUP BY user_id
UNION ALL
SELECT user_id, 'i', max(ref_no) FROM finance.instruments GROUP BY user_id;

ALTER TABLE finance.ref_counters FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.instruments FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.accounts FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.categories FORCE ROW LEVEL SECURITY;

ALTER TABLE finance.categories ALTER COLUMN ref_no SET NOT NULL;
ALTER TABLE finance.accounts ALTER COLUMN ref_no SET NOT NULL;
ALTER TABLE finance.instruments ALTER COLUMN ref_no SET NOT NULL;
ALTER TABLE finance.categories ADD CONSTRAINT categories_ref_no_unique UNIQUE (user_id, ref_no);
ALTER TABLE finance.accounts ADD CONSTRAINT accounts_ref_no_unique UNIQUE (user_id, ref_no);
ALTER TABLE finance.instruments ADD CONSTRAINT instruments_ref_no_unique UNIQUE (user_id, ref_no);

-- 新增時一律由計數表配發（忽略傳入值）。INSERT ... ON CONFLICT DO UPDATE 會鎖住該使用者該種類的計數列，
-- 同一使用者的並行新增因此依序配發，不需要 advisory lock；鎖在交易結束時釋放，回滾時計數一併回復。
-- 所有新增路徑（API、設定變更草稿、匯入工具）都適用。
-- +goose StatementBegin
CREATE FUNCTION finance.assign_ref_no() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO finance.ref_counters (user_id, kind, last_no) VALUES (NEW.user_id, TG_ARGV[0], 1)
    ON CONFLICT (user_id, kind) DO UPDATE SET last_no = finance.ref_counters.last_no + 1
    RETURNING last_no INTO NEW.ref_no;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER categories_assign_ref_no BEFORE INSERT ON finance.categories
    FOR EACH ROW EXECUTE FUNCTION finance.assign_ref_no('c');
CREATE TRIGGER accounts_assign_ref_no BEFORE INSERT ON finance.accounts
    FOR EACH ROW EXECUTE FUNCTION finance.assign_ref_no('a');
CREATE TRIGGER instruments_assign_ref_no BEFORE INSERT ON finance.instruments
    FOR EACH ROW EXECUTE FUNCTION finance.assign_ref_no('i');

-- 流水號一經配發不可改：回填完成後才建立此保護，所以不影響上面的回填。
-- +goose StatementBegin
CREATE FUNCTION finance.ref_no_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION '代號流水號不可修改' USING ERRCODE = 'integrity_constraint_violation';
END
$$;
-- +goose StatementEnd
CREATE TRIGGER categories_ref_no_immutable BEFORE UPDATE OF ref_no ON finance.categories
    FOR EACH ROW WHEN (OLD.ref_no IS DISTINCT FROM NEW.ref_no) EXECUTE FUNCTION finance.ref_no_immutable();
CREATE TRIGGER accounts_ref_no_immutable BEFORE UPDATE OF ref_no ON finance.accounts
    FOR EACH ROW WHEN (OLD.ref_no IS DISTINCT FROM NEW.ref_no) EXECUTE FUNCTION finance.ref_no_immutable();
CREATE TRIGGER instruments_ref_no_immutable BEFORE UPDATE OF ref_no ON finance.instruments
    FOR EACH ROW WHEN (OLD.ref_no IS DISTINCT FROM NEW.ref_no) EXECUTE FUNCTION finance.ref_no_immutable();

-- 對話層級的代號登錄：code 在對話內唯一；kind 為代號前綴（c、a、i、e、x、m、f、p、L、r）。
-- 使用者層級代號（c、a、i）在工具輸出時寫一列 shown = true，記錄本對話已輸出。
CREATE TABLE chat.ref_codes (
    conversation_id uuid NOT NULL REFERENCES chat.conversations (id),
    user_id         uuid NOT NULL REFERENCES core.users (id),
    code            text NOT NULL,
    kind            text NOT NULL CHECK (kind IN ('c', 'a', 'i', 'e', 'x', 'm', 'f', 'p', 'L', 'r')),
    target          uuid NOT NULL,
    list_code       text,
    position        int,
    shown           boolean NOT NULL DEFAULT false,
    created_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (conversation_id, code)
);
CREATE INDEX ref_codes_target_idx ON chat.ref_codes (conversation_id, target);

-- 清單代號（L）：記錄清單的種類、篩選條件、總數與已查看的頁。
CREATE TABLE chat.ref_lists (
    conversation_id uuid NOT NULL REFERENCES chat.conversations (id),
    user_id         uuid NOT NULL REFERENCES core.users (id),
    code            text NOT NULL,
    -- 清單成員的種類；分類、帳戶、標的由系統提示列出，不成清單。
    kind            text NOT NULL CHECK (kind IN ('e', 'x', 'm', 'f', 'p', 'r')),
    filter          jsonb,
    total           int,
    pages_shown     int[] NOT NULL DEFAULT '{}',
    created_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (conversation_id, code)
);

ALTER TABLE chat.ref_codes ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat.ref_codes FORCE ROW LEVEL SECURITY;
CREATE POLICY ref_codes_isolation ON chat.ref_codes
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM chat.conversations c WHERE c.id = conversation_id));
ALTER TABLE chat.ref_lists ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat.ref_lists FORCE ROW LEVEL SECURITY;
CREATE POLICY ref_lists_isolation ON chat.ref_lists
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM chat.conversations c WHERE c.id = conversation_id));
GRANT SELECT, INSERT, UPDATE, DELETE ON chat.ref_codes, chat.ref_lists TO keel_app;

-- +goose Down
DROP TABLE chat.ref_lists;
DROP TABLE chat.ref_codes;
DROP TRIGGER instruments_ref_no_immutable ON finance.instruments;
DROP TRIGGER accounts_ref_no_immutable ON finance.accounts;
DROP TRIGGER categories_ref_no_immutable ON finance.categories;
DROP FUNCTION finance.ref_no_immutable();
DROP TRIGGER instruments_assign_ref_no ON finance.instruments;
DROP TRIGGER accounts_assign_ref_no ON finance.accounts;
DROP TRIGGER categories_assign_ref_no ON finance.categories;
DROP FUNCTION finance.assign_ref_no();
ALTER TABLE finance.instruments DROP COLUMN ref_no;
ALTER TABLE finance.accounts DROP COLUMN ref_no;
ALTER TABLE finance.categories DROP COLUMN ref_no;
DROP TABLE finance.ref_counters;
