-- +goose Up
-- 投資標的依交易自動建立：移除封存（status），每日抓價改依交易決定。

-- 只供 finance.active_symbols（SECURITY DEFINER，擁有者 keel_owner）跨使用者讀取交易與事件。
CREATE POLICY investment_trades_owner_read ON finance.investment_trades
    FOR SELECT TO keel_owner
    USING (true);
CREATE POLICY events_owner_read ON core.events
    FOR SELECT TO keel_owner
    USING (true);

-- 需要抓價的代號：目前有持股（已入帳、未作廢的交易股數合計不為 0），或有待確認的交易（草稿、未作廢）。
DROP FUNCTION finance.active_symbols(text);
-- +goose StatementBegin
CREATE FUNCTION finance.active_symbols(p_market text)
RETURNS TABLE (symbol text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, finance, core
AS $$
    SELECT DISTINCT i.symbol
    FROM finance.instruments i
    WHERE i.market = p_market
      AND (
        EXISTS (
            SELECT 1
            FROM finance.investment_trades t
            JOIN core.events e ON e.id = t.event_id
            WHERE t.instrument_id = i.id AND t.voided_at IS NULL AND e.status = 'draft'
        )
        OR (
            SELECT coalesce(sum(t.quantity), 0)
            FROM finance.investment_trades t
            JOIN core.events e ON e.id = t.event_id
            WHERE t.instrument_id = i.id AND t.voided_at IS NULL AND e.status = 'confirmed'
        ) <> 0
      )
    ORDER BY i.symbol;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION finance.active_symbols(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION finance.active_symbols(text) TO keel_app;

ALTER TABLE finance.instruments DROP COLUMN status;

-- +goose Down
ALTER TABLE finance.instruments ADD COLUMN status text NOT NULL DEFAULT 'active'
    CHECK (status IN ('active', 'archived'));

DROP FUNCTION finance.active_symbols(text);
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

DROP POLICY events_owner_read ON core.events;
DROP POLICY investment_trades_owner_read ON finance.investment_trades;
