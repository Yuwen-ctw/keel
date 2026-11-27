-- +goose Up
-- 未使用的分類與食物可以刪除：分類的變更紀錄隨分類刪除（加外鍵時暫停 FORCE RLS，檢查既有資料）；
-- 刪除分類時要清掉已捨棄草稿的明細，刪除限制放寬為草稿或已捨棄。
-- 注意：0002 的「稽核紀錄不可刪除」只限 App 直接刪除；分類本身被刪除時，它的變更紀錄隨之刪除。
ALTER TABLE finance.category_changes NO FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.categories NO FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.category_changes DROP CONSTRAINT category_changes_category_id_fkey;
ALTER TABLE finance.category_changes ADD CONSTRAINT category_changes_category_id_fkey
    FOREIGN KEY (category_id) REFERENCES finance.categories (id) ON DELETE CASCADE;
ALTER TABLE finance.categories FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.category_changes FORCE ROW LEVEL SECURITY;
GRANT DELETE ON finance.categories, diet.foods TO keel_app;

-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['expense_lines', 'expense_line_tags', 'income_lines', 'budget_entries'] LOOP
        EXECUTE format('DROP POLICY %I ON finance.%I', t || '_delete_draft_only', t);
        EXECUTE format($p$
            CREATE POLICY %I ON finance.%I AS RESTRICTIVE FOR DELETE
            USING (EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id AND e.status IN ('draft', 'discarded')))
        $p$, t || '_delete_unconfirmed_only', t);
    END LOOP;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['expense_lines', 'expense_line_tags', 'income_lines', 'budget_entries'] LOOP
        EXECUTE format('DROP POLICY %I ON finance.%I', t || '_delete_unconfirmed_only', t);
        EXECUTE format($p$
            CREATE POLICY %I ON finance.%I AS RESTRICTIVE FOR DELETE
            USING (EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id AND e.status = 'draft'))
        $p$, t || '_delete_draft_only', t);
    END LOOP;
END;
$$;
-- +goose StatementEnd
REVOKE DELETE ON finance.categories, diet.foods FROM keel_app;
ALTER TABLE finance.category_changes NO FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.categories NO FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.category_changes DROP CONSTRAINT category_changes_category_id_fkey;
ALTER TABLE finance.category_changes ADD CONSTRAINT category_changes_category_id_fkey
    FOREIGN KEY (category_id) REFERENCES finance.categories (id);
ALTER TABLE finance.categories FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.category_changes FORCE ROW LEVEL SECURITY;
