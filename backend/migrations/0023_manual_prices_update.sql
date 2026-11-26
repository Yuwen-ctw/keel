-- +goose Up
-- 手動價格改為每個標的每天一筆、重複寫入時覆寫（ON CONFLICT DO UPDATE），需要 UPDATE 權限。
GRANT UPDATE ON finance.manual_prices TO keel_app;

-- +goose Down
REVOKE UPDATE ON finance.manual_prices FROM keel_app;
