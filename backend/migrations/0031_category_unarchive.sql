-- +goose Up
-- 分類可以解除封存，變更紀錄新增 unarchive。
ALTER TABLE finance.category_changes DROP CONSTRAINT category_changes_action_check;
ALTER TABLE finance.category_changes ADD CONSTRAINT category_changes_action_check
    CHECK (action IN ('create', 'rename', 'archive', 'unarchive', 'merge', 'unmerge', 'set_nature'));

-- +goose Down
ALTER TABLE finance.category_changes NO FORCE ROW LEVEL SECURITY;
DELETE FROM finance.category_changes WHERE action = 'unarchive';
ALTER TABLE finance.category_changes FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.category_changes DROP CONSTRAINT category_changes_action_check;
ALTER TABLE finance.category_changes ADD CONSTRAINT category_changes_action_check
    CHECK (action IN ('create', 'rename', 'archive', 'merge', 'unmerge', 'set_nature'));
