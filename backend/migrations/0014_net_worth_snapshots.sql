-- +goose Up
-- 匯入的歷史月底淨值；報表在最新快照日（含）之前讀此表，之後即時計算。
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

ALTER TABLE finance.net_worth_snapshots ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.net_worth_snapshots FORCE ROW LEVEL SECURITY;
CREATE POLICY net_worth_snapshots_isolation ON finance.net_worth_snapshots
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

-- 參考值而非帳務紀錄：匯入程式需刪除已不在 Excel 的快照。
REVOKE ALL ON finance.net_worth_snapshots FROM keel_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON finance.net_worth_snapshots TO keel_app;

-- 讓匯入程式能檢查 migration 版本。
GRANT SELECT ON public.goose_db_version TO keel_app;

-- +goose Down
REVOKE SELECT ON public.goose_db_version FROM keel_app;
DROP TABLE finance.net_worth_snapshots;
