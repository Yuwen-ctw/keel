-- 本機開發用角色與資料庫。migration 以 keel_owner 執行；執行期間以 keel_app 連線（受 RLS 約束）。
-- 只在 volume 為空、第一次初始化時執行。
CREATE ROLE keel_owner LOGIN PASSWORD 'keel_owner' CREATEDB;
CREATE ROLE keel_app LOGIN PASSWORD 'keel_app' NOBYPASSRLS;
CREATE DATABASE keel OWNER keel_owner;
