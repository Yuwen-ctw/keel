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

-- +goose Down
DROP FUNCTION finance.active_symbols(text);
DROP TABLE finance.instruments;
ALTER TABLE finance.accounts DROP CONSTRAINT accounts_basket_mode_brokerage;
ALTER TABLE finance.accounts DROP COLUMN basket_mode;
