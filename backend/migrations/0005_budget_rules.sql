-- +goose Up
-- 預算對應規則：某個消費類型從 effective_from 起扣哪一個預算。
CREATE TABLE finance.budget_rules (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             uuid NOT NULL REFERENCES core.users (id),
    expense_category_id uuid NOT NULL REFERENCES finance.categories (id),
    budget_id           uuid NOT NULL REFERENCES finance.categories (id),
    effective_from      date NOT NULL,
    created_at          timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT budget_rules_unique UNIQUE (user_id, expense_category_id, effective_from)
);

-- 驗證外鍵時會以擁有者身分查詢兩張表：budget_rules 此時尚未啟用 RLS，budget_entries 則在同一交易內
-- 暫時取消 FORCE RLS，讓驗證涵蓋所有使用者的既有資料。
ALTER TABLE finance.budget_entries NO FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.budget_entries
    ADD CONSTRAINT budget_entries_rule_fk FOREIGN KEY (rule_id) REFERENCES finance.budget_rules (id);
ALTER TABLE finance.budget_entries FORCE ROW LEVEL SECURITY;

ALTER TABLE finance.budget_rules ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.budget_rules FORCE ROW LEVEL SECURITY;
CREATE POLICY budget_rules_isolation ON finance.budget_rules
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

-- 自動扣款一定對應一筆支出，且每筆支出最多只有一筆有效的自動扣款。
ALTER TABLE finance.budget_entries
    ADD CONSTRAINT budget_entries_auto_deduction_line
    CHECK ((kind = 'auto_deduction') = (expense_line_id IS NOT NULL));
CREATE UNIQUE INDEX budget_entries_one_auto_deduction ON finance.budget_entries (expense_line_id)
    WHERE kind = 'auto_deduction' AND voided_at IS NULL;

-- +goose Down
DROP INDEX finance.budget_entries_one_auto_deduction;
ALTER TABLE finance.budget_entries DROP CONSTRAINT budget_entries_auto_deduction_line;
ALTER TABLE finance.budget_entries DROP CONSTRAINT budget_entries_rule_fk;
DROP TABLE finance.budget_rules;
