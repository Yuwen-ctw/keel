-- +goose Up
-- 帳戶的自訂順序：排序單位是同使用者、同類型（user_id, type），數字只看相對大小。
-- 既有資料依建立順序（created_at, id）在每組內編號 1、2、3…。
-- 跨所有使用者回填：暫時解除 FORCE，讓資料表擁有者略過 RLS，完成後恢復。
ALTER TABLE finance.accounts ADD COLUMN sort_order integer;
ALTER TABLE finance.accounts NO FORCE ROW LEVEL SECURITY;
UPDATE finance.accounts a SET sort_order = o.n
FROM (
    SELECT id, row_number() OVER (PARTITION BY user_id, type ORDER BY created_at, id) AS n
    FROM finance.accounts
) o
WHERE o.id = a.id;
ALTER TABLE finance.accounts FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.accounts ALTER COLUMN sort_order SET NOT NULL;

-- 新增時未指定順序就排在同類型最後；所有新增路徑（API、設定變更草稿、匯入工具）都適用。
-- +goose StatementBegin
CREATE FUNCTION finance.accounts_append_sort_order() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.sort_order IS NULL THEN
        SELECT coalesce(max(sort_order), 0) + 1 INTO NEW.sort_order
        FROM finance.accounts
        WHERE user_id = NEW.user_id AND type = NEW.type;
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER accounts_append_sort_order BEFORE INSERT ON finance.accounts
    FOR EACH ROW EXECUTE FUNCTION finance.accounts_append_sort_order();

-- +goose Down
DROP TRIGGER accounts_append_sort_order ON finance.accounts;
DROP FUNCTION finance.accounts_append_sort_order();
ALTER TABLE finance.accounts DROP COLUMN sort_order;
