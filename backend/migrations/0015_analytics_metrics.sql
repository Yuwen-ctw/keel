-- +goose Up
-- 分析層：只讀交易層公開的 view 與主檔，自己擁有指標定義與月底淨值快照。
CREATE SCHEMA analytics;
GRANT USAGE ON SCHEMA analytics TO keel_app;

-- 權限與 RLS 政策隨表移動。
ALTER TABLE finance.metric_definitions SET SCHEMA analytics;
ALTER TABLE finance.metric_definition_changes SET SCHEMA analytics;

-- 交易層公開給分析層的草稿明細：所屬事件為草稿、明細未作廢。
CREATE VIEW finance.draft_expense_lines WITH (security_invoker = true) AS
SELECT x.*, e.occurred_on
FROM finance.expense_lines x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'draft' AND x.voided_at IS NULL;

CREATE VIEW finance.draft_income_lines WITH (security_invoker = true) AS
SELECT x.*, e.occurred_on
FROM finance.income_lines x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'draft' AND x.voided_at IS NULL;

CREATE VIEW finance.draft_expense_line_tags WITH (security_invoker = true) AS
SELECT t.*
FROM finance.expense_line_tags t
JOIN finance.draft_expense_lines l ON l.id = t.expense_line_id
WHERE t.voided_at IS NULL;

GRANT SELECT ON finance.draft_expense_lines, finance.draft_income_lines, finance.draft_expense_line_tags TO keel_app;

-- +goose Down
DROP VIEW finance.draft_expense_line_tags;
DROP VIEW finance.draft_income_lines;
DROP VIEW finance.draft_expense_lines;
ALTER TABLE analytics.metric_definition_changes SET SCHEMA finance;
ALTER TABLE analytics.metric_definitions SET SCHEMA finance;
DROP SCHEMA analytics;
