-- +goose Up
-- 扣款快照：delta 是相對於前一筆餘額的變動量（不為 0），prev_amount 是扣款當下的原本餘額。
-- balance_on 只給扣款快照使用（沒有 delta 就不能有 balance_on），表示這筆餘額實際生效的日期；
-- 舊資料不回填，一般快照仍以事件日期為準。
ALTER TABLE finance.balance_snapshots
    ADD COLUMN delta       numeric(18,4),
    ADD COLUMN balance_on  date,
    ADD COLUMN prev_amount numeric(18,4),
    ADD CONSTRAINT balance_snapshots_delta_nonzero CHECK (delta IS NULL OR delta <> 0),
    ADD CONSTRAINT balance_snapshots_balance_on_needs_delta CHECK (balance_on IS NULL OR delta IS NOT NULL);

-- 檢視表改為明確欄位，occurred_on 優先採用 balance_on。
DROP VIEW finance.posted_balance_snapshots;
CREATE VIEW finance.posted_balance_snapshots WITH (security_invoker = true) AS
SELECT x.id, x.user_id, x.event_id, x.position, x.account_id, x.amount, x.voided_at, x.created_at,
       x.delta, x.balance_on, x.prev_amount,
       coalesce(x.balance_on, e.occurred_on) AS occurred_on, e.confirmed_at
FROM finance.balance_snapshots x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'confirmed' AND x.voided_at IS NULL;
GRANT SELECT ON finance.posted_balance_snapshots TO keel_app;

-- +goose Down
-- 先移除欄位再重建 0009 版本的檢視表；若先重建，x.* 會展開成包含新欄位而擋住 DROP COLUMN。
DROP VIEW finance.posted_balance_snapshots;
ALTER TABLE finance.balance_snapshots
    DROP CONSTRAINT balance_snapshots_balance_on_needs_delta,
    DROP CONSTRAINT balance_snapshots_delta_nonzero,
    DROP COLUMN prev_amount,
    DROP COLUMN balance_on,
    DROP COLUMN delta;
CREATE VIEW finance.posted_balance_snapshots WITH (security_invoker = true) AS
SELECT x.*, e.occurred_on, e.confirmed_at
FROM finance.balance_snapshots x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'confirmed' AND x.voided_at IS NULL;
GRANT SELECT ON finance.posted_balance_snapshots TO keel_app;
