-- +goose Up
-- 月底淨值快照：記錄「那個月底當時的數字」，寫入後不再改寫（只能新增）。
CREATE TABLE analytics.net_worth_snapshots (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES core.users (id),
    date       date NOT NULL,
    net_worth  numeric(18,4) NOT NULL,
    source     text NOT NULL CHECK (source IN ('import', 'computed')),
    source_ref text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, date)
);

-- 組成項目：名稱與台幣金額；account_id 僅供參考、不設外鍵，快照凍結當時的名稱，不依賴 finance。
CREATE TABLE analytics.net_worth_snapshot_items (
    snapshot_id uuid NOT NULL REFERENCES analytics.net_worth_snapshots (id),
    user_id     uuid NOT NULL REFERENCES core.users (id),
    position    int  NOT NULL,
    label       text NOT NULL CHECK (char_length(label) BETWEEN 1 AND 50),
    account_id  uuid,
    amount_twd  numeric(18,4) NOT NULL,
    PRIMARY KEY (snapshot_id, position)
);

ALTER TABLE analytics.net_worth_snapshots ENABLE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshots FORCE ROW LEVEL SECURITY;
CREATE POLICY net_worth_snapshots_isolation ON analytics.net_worth_snapshots
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

ALTER TABLE analytics.net_worth_snapshot_items ENABLE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshot_items FORCE ROW LEVEL SECURITY;
CREATE POLICY net_worth_snapshot_items_isolation ON analytics.net_worth_snapshot_items
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

REVOKE ALL ON analytics.net_worth_snapshots, analytics.net_worth_snapshot_items FROM keel_app;
GRANT SELECT, INSERT ON analytics.net_worth_snapshots, analytics.net_worth_snapshot_items TO keel_app;

-- 搬移既有的匯入快照：每列一筆表頭，非 NULL 的組成欄位依序寫成項目。
-- 以擁有者身分執行，暫時取消 FORCE RLS 讓搬移涵蓋所有使用者。
ALTER TABLE finance.net_worth_snapshots NO FORCE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshots NO FORCE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshot_items NO FORCE ROW LEVEL SECURITY;
INSERT INTO analytics.net_worth_snapshots (id, user_id, date, net_worth, source, source_ref, created_at)
SELECT id, user_id, date, net_worth, 'import', source_ref, created_at FROM finance.net_worth_snapshots;
INSERT INTO analytics.net_worth_snapshot_items (snapshot_id, user_id, position, label, amount_twd)
SELECT s.id, s.user_id, p.position, p.label, p.amount
FROM finance.net_worth_snapshots s
CROSS JOIN LATERAL (VALUES
    (0, '存款', s.deposits),
    (1, '國內證券', s.domestic_securities),
    (2, '國外證券', s.foreign_securities),
    (3, '保險', s.insurance),
    (4, '貸款', s.loans),
    (5, '無波動資產', s.stable_assets)
) AS p (position, label, amount)
WHERE p.amount IS NOT NULL;
ALTER TABLE analytics.net_worth_snapshots FORCE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshot_items FORCE ROW LEVEL SECURITY;
DROP TABLE finance.net_worth_snapshots;

-- 排程跨使用者列出要檢查的使用者；只回傳 id。
-- +goose StatementBegin
CREATE FUNCTION analytics.snapshot_users() RETURNS SETOF uuid
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, core
AS $$
    SELECT id FROM core.users ORDER BY id;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION analytics.snapshot_users() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION analytics.snapshot_users() TO keel_app;

-- +goose Down
DROP FUNCTION analytics.snapshot_users();
CREATE TABLE finance.net_worth_snapshots (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             uuid NOT NULL REFERENCES core.users (id),
    date                date NOT NULL,
    net_worth           numeric(18, 4) NOT NULL,
    deposits            numeric(18, 4),
    domestic_securities numeric(18, 4),
    foreign_securities  numeric(18, 4),
    insurance           numeric(18, 4),
    loans               numeric(18, 4),
    stable_assets       numeric(18, 4),
    source_ref          text NOT NULL,
    created_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, date)
);
ALTER TABLE analytics.net_worth_snapshots NO FORCE ROW LEVEL SECURITY;
ALTER TABLE analytics.net_worth_snapshot_items NO FORCE ROW LEVEL SECURITY;
INSERT INTO finance.net_worth_snapshots (id, user_id, date, net_worth, deposits, domestic_securities, foreign_securities, insurance, loans, stable_assets, source_ref, created_at)
SELECT s.id, s.user_id, s.date, s.net_worth,
       max(i.amount_twd) FILTER (WHERE i.label = '存款'),
       max(i.amount_twd) FILTER (WHERE i.label = '國內證券'),
       max(i.amount_twd) FILTER (WHERE i.label = '國外證券'),
       max(i.amount_twd) FILTER (WHERE i.label = '保險'),
       max(i.amount_twd) FILTER (WHERE i.label = '貸款'),
       max(i.amount_twd) FILTER (WHERE i.label = '無波動資產'),
       s.source_ref, s.created_at
FROM analytics.net_worth_snapshots s
LEFT JOIN analytics.net_worth_snapshot_items i ON i.snapshot_id = s.id
WHERE s.source = 'import'
GROUP BY s.id;
ALTER TABLE finance.net_worth_snapshots ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.net_worth_snapshots FORCE ROW LEVEL SECURITY;
CREATE POLICY net_worth_snapshots_isolation ON finance.net_worth_snapshots
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);
REVOKE ALL ON finance.net_worth_snapshots FROM keel_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON finance.net_worth_snapshots TO keel_app;
DROP TABLE analytics.net_worth_snapshot_items;
DROP TABLE analytics.net_worth_snapshots;
