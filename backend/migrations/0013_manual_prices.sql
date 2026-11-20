-- +goose Up
-- 每位使用者自行輸入的價格與匯率；查詢時與 market 的自動資料合併（較新者勝出，同日手動優先）。
CREATE TABLE finance.manual_prices (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES core.users (id),
    kind       text NOT NULL CHECK (kind IN ('price', 'fx')),
    market     text CHECK (market IN ('TW', 'US')),
    symbol     text NOT NULL CHECK (symbol ~ '^[A-Z0-9.-]{1,12}$'),
    date       date NOT NULL,
    value      numeric(18, 6) NOT NULL CHECK (value > 0),
    note       text,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((kind = 'price') = (market IS NOT NULL)),
    CHECK (kind <> 'fx' OR symbol = 'USDTWD'),
    CONSTRAINT manual_prices_unique UNIQUE NULLS NOT DISTINCT (user_id, kind, market, symbol, date)
);

ALTER TABLE finance.manual_prices ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.manual_prices FORCE ROW LEVEL SECURITY;
CREATE POLICY manual_prices_isolation ON finance.manual_prices
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

REVOKE ALL ON finance.manual_prices FROM keel_app;
GRANT SELECT, INSERT, DELETE ON finance.manual_prices TO keel_app;

-- +goose Down
DROP TABLE finance.manual_prices;
