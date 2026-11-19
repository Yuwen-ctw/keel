-- 本機開發用角色。migration 以 keel_owner 執行；執行期間以 keel_app 連線（受 RLS 約束）。
CREATE ROLE keel_owner LOGIN PASSWORD 'keel_owner' CREATEDB;
CREATE ROLE keel_app LOGIN PASSWORD 'keel_app' NOBYPASSRLS;
