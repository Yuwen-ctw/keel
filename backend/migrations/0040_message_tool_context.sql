-- +goose Up
-- 回覆中查詢類工具的參數與結果，供後續回合沿用；只在新增訊息時寫入，不提供更新。
ALTER TABLE chat.messages ADD COLUMN tool_context text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE chat.messages DROP COLUMN tool_context;
