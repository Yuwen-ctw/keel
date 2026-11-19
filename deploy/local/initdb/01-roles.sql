-- 本機開發用角色。migration 以 ledger_owner 執行；執行期間以 ledger_app 連線（受 RLS 約束）。
CREATE ROLE ledger_owner LOGIN PASSWORD 'ledger_owner' CREATEDB;
CREATE ROLE ledger_app LOGIN PASSWORD 'ledger_app' NOBYPASSRLS;
