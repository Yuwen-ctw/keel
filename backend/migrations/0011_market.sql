-- +goose Up
-- 共用參考資料：所有使用者共享的每日收盤價與 USD/TWD 匯率，不含 user_id、不設 RLS。
CREATE SCHEMA market;

CREATE TABLE market.prices (
    market     text          NOT NULL CHECK (market IN ('TW', 'US')),
    symbol     text          NOT NULL,
    date       date          NOT NULL,
    close      numeric(18,6) NOT NULL CHECK (close > 0),
    source     text          NOT NULL,
    fetched_at timestamptz   NOT NULL DEFAULT now(),
    PRIMARY KEY (market, symbol, date)
);

CREATE TABLE market.fx_rates (
    pair       text          NOT NULL CHECK (pair = 'USDTWD'),
    date       date          NOT NULL,
    rate       numeric(18,8) NOT NULL CHECK (rate > 0),
    source     text          NOT NULL,
    fetched_at timestamptz   NOT NULL DEFAULT now(),
    PRIMARY KEY (pair, date)
);

GRANT USAGE ON SCHEMA market TO keel_app;
GRANT SELECT, INSERT, UPDATE ON market.prices, market.fx_rates TO keel_app;

-- +goose Down
DROP TABLE market.fx_rates;
DROP TABLE market.prices;
DROP SCHEMA market;
