-- +goose Up
-- 網路查詢的來源統一為 web：模型無法可靠區分品牌官網（official）與其他網站（database），程式也無法驗證。
-- 不再保留參考網址：Google 搜尋回傳的是轉址連結，看不出參考了哪個網站，也可能失效。
-- 跨所有使用者更新：暫時解除 FORCE，讓資料表擁有者略過 RLS，完成後恢復。
ALTER TABLE diet.foods DROP CONSTRAINT foods_source_check;
ALTER TABLE diet.meal_entries DROP CONSTRAINT meal_entries_source_check;
ALTER TABLE diet.meal_entry_components DROP CONSTRAINT meal_entry_components_source_check;

ALTER TABLE diet.foods NO FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_entries NO FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_entry_components NO FORCE ROW LEVEL SECURITY;
UPDATE diet.foods SET source = 'web' WHERE source IN ('official', 'database');
UPDATE diet.meal_entries SET source = 'web' WHERE source IN ('official', 'database');
UPDATE diet.meal_entry_components SET source = 'web' WHERE source IN ('official', 'database');
ALTER TABLE diet.foods FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_entries FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_entry_components FORCE ROW LEVEL SECURITY;

ALTER TABLE diet.foods ADD CONSTRAINT foods_source_check
    CHECK (source IN ('label', 'web', 'estimate', 'user', 'tfda'));
ALTER TABLE diet.meal_entries ADD CONSTRAINT meal_entries_source_check
    CHECK (source IN ('label', 'web', 'estimate', 'user', 'tfda', 'breakdown'));
ALTER TABLE diet.meal_entry_components ADD CONSTRAINT meal_entry_components_source_check
    CHECK (source IN ('label', 'web', 'estimate', 'user', 'tfda'));

ALTER TABLE diet.foods DROP COLUMN source_urls;

-- +goose Down
-- 降版時 web 一律還原為 database（原本的 official 與 database 已無法區分），參考網址加回為空陣列。
ALTER TABLE diet.foods ADD COLUMN source_urls text[] NOT NULL DEFAULT '{}';

ALTER TABLE diet.foods DROP CONSTRAINT foods_source_check;
ALTER TABLE diet.meal_entries DROP CONSTRAINT meal_entries_source_check;
ALTER TABLE diet.meal_entry_components DROP CONSTRAINT meal_entry_components_source_check;

ALTER TABLE diet.foods NO FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_entries NO FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_entry_components NO FORCE ROW LEVEL SECURITY;
UPDATE diet.foods SET source = 'database' WHERE source = 'web';
UPDATE diet.meal_entries SET source = 'database' WHERE source = 'web';
UPDATE diet.meal_entry_components SET source = 'database' WHERE source = 'web';
ALTER TABLE diet.foods FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_entries FORCE ROW LEVEL SECURITY;
ALTER TABLE diet.meal_entry_components FORCE ROW LEVEL SECURITY;

ALTER TABLE diet.foods ADD CONSTRAINT foods_source_check
    CHECK (source IN ('label', 'official', 'database', 'estimate', 'user', 'tfda'));
ALTER TABLE diet.meal_entries ADD CONSTRAINT meal_entries_source_check
    CHECK (source IN ('label', 'official', 'database', 'estimate', 'user', 'tfda', 'breakdown'));
ALTER TABLE diet.meal_entry_components ADD CONSTRAINT meal_entry_components_source_check
    CHECK (source IN ('label', 'official', 'database', 'estimate', 'user', 'tfda'));
