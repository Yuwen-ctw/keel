-- +goose Up
ALTER TABLE core.events ADD CONSTRAINT events_source_type_check
    CHECK (source_type IN ('chat', 'upload', 'manual', 'import', 'recurring'));
CREATE INDEX events_user_created_idx ON core.events (user_id, created_at DESC, id DESC);

-- 財務明細：每列都屬於一個事件；position 保留輸入順序；已入帳的資料以 voided_at 作廢。
CREATE TABLE finance.expense_lines (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            uuid NOT NULL REFERENCES core.users (id),
    event_id           uuid NOT NULL REFERENCES core.events (id),
    position           int NOT NULL DEFAULT 0,
    amount             numeric(18,4) NOT NULL CHECK (amount <> 0),
    merchant           text NOT NULL DEFAULT '',
    item               text NOT NULL DEFAULT '',
    note               text NOT NULL DEFAULT '',
    category_id        uuid NOT NULL REFERENCES finance.categories (id),
    budget_override_id uuid REFERENCES finance.categories (id),
    voided_at          timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX expense_lines_event_idx ON finance.expense_lines (event_id);

CREATE TABLE finance.expense_line_tags (
    user_id         uuid NOT NULL REFERENCES core.users (id),
    event_id        uuid NOT NULL REFERENCES core.events (id),
    expense_line_id uuid NOT NULL REFERENCES finance.expense_lines (id),
    tag_id          uuid NOT NULL REFERENCES finance.categories (id),
    position        int NOT NULL DEFAULT 0,
    voided_at       timestamptz,
    PRIMARY KEY (expense_line_id, tag_id)
);
CREATE INDEX expense_line_tags_event_idx ON finance.expense_line_tags (event_id);

CREATE TABLE finance.income_lines (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES core.users (id),
    event_id    uuid NOT NULL REFERENCES core.events (id),
    position    int NOT NULL DEFAULT 0,
    amount      numeric(18,4) NOT NULL CHECK (amount > 0),
    category_id uuid NOT NULL REFERENCES finance.categories (id),
    account_id  uuid REFERENCES finance.accounts (id),
    note        text NOT NULL DEFAULT '',
    voided_at   timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX income_lines_event_idx ON finance.income_lines (event_id);

-- rule_id 對應預算規則（之後的 migration 補上外鍵）。
CREATE TABLE finance.budget_entries (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         uuid NOT NULL REFERENCES core.users (id),
    event_id        uuid NOT NULL REFERENCES core.events (id),
    position        int NOT NULL DEFAULT 0,
    budget_id       uuid NOT NULL REFERENCES finance.categories (id),
    amount          numeric(18,4) NOT NULL CHECK (amount <> 0),
    kind            text NOT NULL CHECK (kind IN ('allocation', 'withdrawal', 'move', 'auto_deduction')),
    expense_line_id uuid REFERENCES finance.expense_lines (id),
    rule_id         uuid,
    note            text NOT NULL DEFAULT '',
    voided_at       timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    CHECK (kind <> 'allocation' OR amount > 0),
    CHECK (kind <> 'withdrawal' OR amount < 0)
);
CREATE INDEX budget_entries_event_idx ON finance.budget_entries (event_id);
CREATE INDEX budget_entries_budget_idx ON finance.budget_entries (budget_id);

CREATE TABLE finance.transfers (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         uuid NOT NULL REFERENCES core.users (id),
    event_id        uuid NOT NULL REFERENCES core.events (id),
    position        int NOT NULL DEFAULT 0,
    from_account_id uuid NOT NULL REFERENCES finance.accounts (id),
    to_account_id   uuid NOT NULL REFERENCES finance.accounts (id),
    amount_from     numeric(18,4) NOT NULL CHECK (amount_from > 0),
    amount_to       numeric(18,4) NOT NULL CHECK (amount_to > 0),
    fx_rate         numeric(18,8) CHECK (fx_rate > 0),
    note            text NOT NULL DEFAULT '',
    voided_at       timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    CHECK (from_account_id <> to_account_id)
);
CREATE INDEX transfers_event_idx ON finance.transfers (event_id);

CREATE TABLE finance.balance_snapshots (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES core.users (id),
    event_id   uuid NOT NULL REFERENCES core.events (id),
    position   int NOT NULL DEFAULT 0,
    account_id uuid NOT NULL REFERENCES finance.accounts (id),
    amount     numeric(18,4) NOT NULL,
    voided_at  timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX balance_snapshots_event_idx ON finance.balance_snapshots (event_id);
CREATE INDEX balance_snapshots_account_idx ON finance.balance_snapshots (account_id);

-- RLS：一般政策限定使用者（寫入時另要求所屬事件對此使用者可見）；
-- 另以 RESTRICTIVE 政策限制 DELETE 只能刪除草稿事件的明細。
-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['expense_lines', 'expense_line_tags', 'income_lines',
                             'budget_entries', 'transfers', 'balance_snapshots'] LOOP
        EXECUTE format('ALTER TABLE finance.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE finance.%I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$
            CREATE POLICY %I ON finance.%I
            USING (user_id = current_setting('app.user_id')::uuid)
            WITH CHECK (user_id = current_setting('app.user_id')::uuid
                        AND EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id))
        $p$, t || '_isolation', t);
        EXECUTE format($p$
            CREATE POLICY %I ON finance.%I AS RESTRICTIVE FOR DELETE
            USING (EXISTS (SELECT 1 FROM core.events e WHERE e.id = event_id AND e.status = 'draft'))
        $p$, t || '_delete_draft_only', t);
        EXECUTE format('GRANT DELETE ON finance.%I TO keel_app', t);
    END LOOP;
END;
$$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE finance.balance_snapshots;
DROP TABLE finance.transfers;
DROP TABLE finance.budget_entries;
DROP TABLE finance.income_lines;
DROP TABLE finance.expense_line_tags;
DROP TABLE finance.expense_lines;
DROP INDEX core.events_user_created_idx;
ALTER TABLE core.events DROP CONSTRAINT events_source_type_check;
