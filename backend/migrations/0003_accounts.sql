-- +goose Up
CREATE TABLE finance.accounts (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES core.users (id),
    name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 50),
    institution text NOT NULL DEFAULT '' CHECK (char_length(institution) <= 50),
    type        text NOT NULL CHECK (type IN ('cash', 'brokerage', 'valued_asset', 'loan', 'credit_card')),
    currency    text NOT NULL CHECK (currency IN ('TWD', 'USD')),
    status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'closed')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT accounts_unique_name UNIQUE (user_id, name)
);

ALTER TABLE finance.accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE finance.accounts FORCE ROW LEVEL SECURITY;
CREATE POLICY accounts_isolation ON finance.accounts
    USING (user_id = current_setting('app.user_id')::uuid)
    WITH CHECK (user_id = current_setting('app.user_id')::uuid);

-- +goose Down
DROP TABLE finance.accounts;
