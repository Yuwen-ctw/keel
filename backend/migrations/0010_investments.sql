-- +goose Up
-- 證券帳戶的籃子邊界：holdings＝只算持有標的、account＝整個帳戶（含現金）算一個籃子。
ALTER TABLE finance.accounts ADD COLUMN basket_mode text
    CONSTRAINT accounts_basket_mode_check CHECK (basket_mode IN ('holdings', 'account'));
ALTER TABLE finance.accounts ADD CONSTRAINT accounts_basket_mode_brokerage
    CHECK ((type = 'brokerage') = (basket_mode IS NOT NULL));

-- 投資標的：以 status='archived' 停用，不刪除。
CREATE TABLE finance.instruments (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES core.users (id),
    symbol      text NOT NULL CHECK (symbol ~ '^[A-Z0-9.-]{1,12}$'),
    market      text NOT NULL CHECK (market IN ('TW', 'US')),
    currency    text NOT NULL CHECK (currency IN ('TWD', 'USD')),
    asset_class text NOT NULL CHECK (asset_class IN ('equity', 'bond')),
    name        text NOT NULL DEFAULT '' CHECK (char_length(name) <= 50),
    status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT instruments_unique_symbol UNIQUE (user_id, market, symbol),
    CONSTRAINT instruments_market_currency CHECK (
        (market = 'TW' AND currency = 'TWD') OR (market = 'US' AND currency = 'USD'))
);

ALTER TABLE finance.instruments ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.instruments FORCE ROW LEVEL SECURITY;
CREATE POLICY instruments_isolation ON finance.instruments
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);
-- 只供 finance.active_symbols（SECURITY DEFINER，擁有者 keel_owner）跨使用者讀取代號。
CREATE POLICY instruments_owner_read ON finance.instruments
    FOR SELECT TO keel_owner
    USING (true);

-- +goose StatementBegin
CREATE FUNCTION finance.active_symbols(p_market text)
RETURNS TABLE (symbol text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, finance
AS $$
    SELECT DISTINCT i.symbol
    FROM finance.instruments i
    WHERE i.market = p_market AND i.status = 'active'
    ORDER BY i.symbol;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION finance.active_symbols(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION finance.active_symbols(text) TO keel_app;

REVOKE ALL ON finance.instruments FROM keel_app;
GRANT SELECT, INSERT, UPDATE ON finance.instruments TO keel_app;

-- 投資交易：股數負數為賣出；幣別跟著證券帳戶（TWD 或 USD）。
CREATE TABLE finance.investment_trades (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES core.users (id),
    event_id      uuid NOT NULL REFERENCES core.events (id),
    position      int NOT NULL DEFAULT 0,
    account_id    uuid NOT NULL REFERENCES finance.accounts (id),
    instrument_id uuid NOT NULL REFERENCES finance.instruments (id),
    quantity      numeric(18,6) NOT NULL CHECK (quantity <> 0),
    price         numeric(18,6) NOT NULL CHECK (price > 0),
    fee           numeric(18,4) NOT NULL DEFAULT 0 CHECK (fee >= 0),
    tax           numeric(18,4) NOT NULL DEFAULT 0 CHECK (tax >= 0),
    note          text NOT NULL DEFAULT '',
    voided_at     timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX investment_trades_event_idx ON finance.investment_trades (event_id);
CREATE INDEX investment_trades_holding_idx ON finance.investment_trades (account_id, instrument_id);

-- RLS 與草稿限定 DELETE 政策同其他明細表。
ALTER TABLE finance.investment_trades ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.investment_trades FORCE ROW LEVEL SECURITY;
CREATE POLICY investment_trades_isolation ON finance.investment_trades
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid
                AND EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id));
CREATE POLICY investment_trades_delete_draft_only ON finance.investment_trades AS RESTRICTIVE FOR DELETE
    USING (EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id AND e.status = 'draft'));
GRANT DELETE ON finance.investment_trades TO keel_app;

CREATE VIEW finance.posted_investment_trades WITH (security_invoker = true) AS
SELECT x.*, e.occurred_on, e.confirmed_at
FROM finance.investment_trades x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'confirmed' AND x.voided_at IS NULL;
GRANT SELECT ON finance.posted_investment_trades TO keel_app;

-- 配息：同時是被動收入與籃子流出；basket_account_id 標記配息來自哪個證券帳戶（holdings 模式）。
-- posted_income_lines 以 x.* 定義，欄位在建立時就固定，因此重建以納入新欄位。
ALTER TABLE finance.income_lines ADD COLUMN basket_account_id uuid REFERENCES finance.accounts (id);
DROP VIEW finance.posted_income_lines;
CREATE VIEW finance.posted_income_lines WITH (security_invoker = true) AS
SELECT x.*, e.occurred_on, e.confirmed_at
FROM finance.income_lines x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'confirmed' AND x.voided_at IS NULL;
GRANT SELECT ON finance.posted_income_lines TO keel_app;

-- 修改提案可以修改投資交易。
ALTER TABLE finance.amendments DROP CONSTRAINT amendments_target_check;
ALTER TABLE finance.amendments ADD CONSTRAINT amendments_target_check
    CHECK (target IN ('expense_line', 'income_line', 'budget_entry', 'transfer', 'balance_snapshot', 'investment_trade'));

-- +goose Down
ALTER TABLE finance.amendments DROP CONSTRAINT amendments_target_check;
ALTER TABLE finance.amendments ADD CONSTRAINT amendments_target_check
    CHECK (target IN ('expense_line', 'income_line', 'budget_entry', 'transfer', 'balance_snapshot'));
DROP VIEW finance.posted_income_lines;
ALTER TABLE finance.income_lines DROP COLUMN basket_account_id;
CREATE VIEW finance.posted_income_lines WITH (security_invoker = true) AS
SELECT x.*, e.occurred_on, e.confirmed_at
FROM finance.income_lines x
JOIN core.events e ON e.id = x.event_id
WHERE e.status = 'confirmed' AND x.voided_at IS NULL;
GRANT SELECT ON finance.posted_income_lines TO keel_app;
DROP VIEW finance.posted_investment_trades;
DROP TABLE finance.investment_trades;
DROP FUNCTION finance.active_symbols(text);
DROP TABLE finance.instruments;
ALTER TABLE finance.accounts DROP CONSTRAINT accounts_basket_mode_brokerage;
ALTER TABLE finance.accounts DROP COLUMN basket_mode;
