-- +goose Up
-- 「已入帳」= 所屬事件已確認、且明細未作廢。報表與計算一律透過這些 view 查詢。
-- security_invoker 讓底層表的 RLS 以呼叫者身分生效。
CREATE VIEW finance.posted_expense_lines WITH (security_invoker = true) AS
SELECT x.*, e.occurred_on, e.confirmed_at
FROM finance.expense_lines x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'confirmed' AND x.voided_at IS NULL;
GRANT SELECT ON finance.posted_expense_lines TO keel_app;

CREATE VIEW finance.posted_income_lines WITH (security_invoker = true) AS
SELECT x.*, e.occurred_on, e.confirmed_at
FROM finance.income_lines x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'confirmed' AND x.voided_at IS NULL;
GRANT SELECT ON finance.posted_income_lines TO keel_app;

CREATE VIEW finance.posted_budget_entries WITH (security_invoker = true) AS
SELECT x.*, e.occurred_on, e.confirmed_at
FROM finance.budget_entries x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'confirmed' AND x.voided_at IS NULL;
GRANT SELECT ON finance.posted_budget_entries TO keel_app;

CREATE VIEW finance.posted_transfers WITH (security_invoker = true) AS
SELECT x.*, e.occurred_on, e.confirmed_at
FROM finance.transfers x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'confirmed' AND x.voided_at IS NULL;
GRANT SELECT ON finance.posted_transfers TO keel_app;

CREATE VIEW finance.posted_balance_snapshots WITH (security_invoker = true) AS
SELECT x.*, e.occurred_on, e.confirmed_at
FROM finance.balance_snapshots x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'confirmed' AND x.voided_at IS NULL;
GRANT SELECT ON finance.posted_balance_snapshots TO keel_app;

-- 未作廢、且所屬支出為已入帳的標籤列。
CREATE VIEW finance.posted_expense_line_tags WITH (security_invoker = true) AS
SELECT t.*
FROM finance.expense_line_tags t
JOIN finance.posted_expense_lines l ON l.id = t.expense_line_id
WHERE t.voided_at IS NULL;
GRANT SELECT ON finance.posted_expense_line_tags TO keel_app;

-- +goose Down
DROP VIEW finance.posted_expense_line_tags;
DROP VIEW finance.posted_balance_snapshots;
DROP VIEW finance.posted_transfers;
DROP VIEW finance.posted_budget_entries;
DROP VIEW finance.posted_income_lines;
DROP VIEW finance.posted_expense_lines;
