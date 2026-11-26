-- +goose Up
CREATE INDEX investment_trades_instrument_idx ON finance.investment_trades (instrument_id);

-- +goose Down
DROP INDEX finance.investment_trades_instrument_idx;
