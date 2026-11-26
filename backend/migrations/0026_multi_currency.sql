-- +goose Up
-- 多幣別：預算有幣別（必填），支出與收入明細有幣別，其他分類沒有幣別。
-- 回填以擁有者身分更新所有使用者的資料，因此暫時取消 FORCE RLS（比照 0005）。
ALTER TABLE finance.categories NO FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.expense_lines NO FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.income_lines NO FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.accounts NO FORCE ROW LEVEL SECURITY;

ALTER TABLE finance.categories ADD COLUMN currency text CHECK (currency IN ('TWD', 'USD'));
UPDATE finance.categories SET currency = 'TWD' WHERE kind = 'budget';
ALTER TABLE finance.categories
    ADD CONSTRAINT categories_currency_budget CHECK ((kind = 'budget') = (currency IS NOT NULL));

ALTER TABLE finance.expense_lines ADD COLUMN currency text NOT NULL DEFAULT 'TWD' CHECK (currency IN ('TWD', 'USD'));
ALTER TABLE finance.income_lines ADD COLUMN currency text NOT NULL DEFAULT 'TWD' CHECK (currency IN ('TWD', 'USD'));
UPDATE finance.income_lines SET currency = a.currency FROM finance.accounts a WHERE a.id = account_id;

ALTER TABLE finance.categories FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.expense_lines FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.income_lines FORCE ROW LEVEL SECURITY;
ALTER TABLE finance.accounts FORCE ROW LEVEL SECURITY;

-- posted_* 與 draft_* 以 x.* 定義，欄位在建立時就固定；先依相依順序刪除，再重建以納入 currency。
DROP VIEW finance.draft_expense_line_tags;
DROP VIEW finance.draft_income_lines;
DROP VIEW finance.draft_expense_lines;
DROP VIEW finance.posted_expense_line_tags;
DROP VIEW finance.posted_income_lines;
DROP VIEW finance.posted_expense_lines;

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

CREATE VIEW finance.posted_expense_line_tags WITH (security_invoker = true) AS
SELECT t.*
FROM finance.expense_line_tags t
JOIN finance.posted_expense_lines l ON l.id = t.expense_line_id
WHERE t.voided_at IS NULL;
GRANT SELECT ON finance.posted_expense_line_tags TO keel_app;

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

-- 生效匯率：自動匯率與使用者手動匯率合併，每個 (pair, date) 一列。
-- 同日以寫入時間較晚者為準（自動用 fetched_at、手動用 created_at），完全相同取手動。
CREATE VIEW finance.fx_rates_effective WITH (security_invoker = true) AS
SELECT DISTINCT ON (pair, date) pair, date, rate, written_at, source
FROM (
    SELECT pair, date, rate, fetched_at AS written_at, source, 0 AS src
    FROM market.fx_rates
    UNION ALL
    SELECT symbol AS pair, date, value AS rate, created_at AS written_at, 'manual' AS source, 1 AS src
    FROM finance.manual_prices
    WHERE kind = 'fx'
) r
ORDER BY pair, date, written_at DESC, src DESC;
GRANT SELECT ON finance.fx_rates_effective TO keel_app;

-- +goose Down
DROP VIEW finance.fx_rates_effective;

DROP VIEW finance.draft_expense_line_tags;
DROP VIEW finance.draft_income_lines;
DROP VIEW finance.draft_expense_lines;
DROP VIEW finance.posted_expense_line_tags;
DROP VIEW finance.posted_income_lines;
DROP VIEW finance.posted_expense_lines;

ALTER TABLE finance.income_lines DROP COLUMN currency;
ALTER TABLE finance.expense_lines DROP COLUMN currency;
ALTER TABLE finance.categories DROP CONSTRAINT categories_currency_budget;
ALTER TABLE finance.categories DROP COLUMN currency;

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

CREATE VIEW finance.posted_expense_line_tags WITH (security_invoker = true) AS
SELECT t.*
FROM finance.expense_line_tags t
JOIN finance.posted_expense_lines l ON l.id = t.expense_line_id
WHERE t.voided_at IS NULL;
GRANT SELECT ON finance.posted_expense_line_tags TO keel_app;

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
