-- +goose Up
-- 分類的自訂順序：排序單位是同層兄弟（user_id, kind, parent_id），數字只看相對大小。
-- 既有資料依目前設定頁的順序（created_at, id）在每組兄弟內編號 1、2、3…。
-- 跨所有使用者回填：暫時解除 FORCE，讓資料表擁有者略過 RLS，完成後恢復。
ALTER TABLE finance.categories ADD COLUMN sort_order integer;
ALTER TABLE finance.categories NO FORCE ROW LEVEL SECURITY;
UPDATE finance.categories c SET sort_order = o.n
FROM (
    SELECT id, row_number() OVER (PARTITION BY user_id, kind, parent_id ORDER BY created_at, id) AS n
    FROM finance.categories
) o
WHERE o.id = c.id;
ALTER TABLE finance.categories FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.categories ALTER COLUMN sort_order SET NOT NULL;

-- 新增時未指定順序就排在同層最後；所有新增路徑（API、設定變更草稿、匯入工具）都適用。
-- +goose StatementBegin
CREATE FUNCTION finance.categories_append_sort_order() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.sort_order IS NULL THEN
        SELECT coalesce(max(sort_order), 0) + 1 INTO NEW.sort_order
        FROM finance.categories
        WHERE user_id = NEW.user_id AND kind = NEW.kind AND parent_id IS NOT DISTINCT FROM NEW.parent_id;
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER categories_append_sort_order BEFORE INSERT ON finance.categories
    FOR EACH ROW EXECUTE FUNCTION finance.categories_append_sort_order();

-- +goose Down
DROP TRIGGER categories_append_sort_order ON finance.categories;
DROP FUNCTION finance.categories_append_sort_order();
ALTER TABLE finance.categories DROP COLUMN sort_order;
