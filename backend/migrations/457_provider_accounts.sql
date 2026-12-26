-- Which provider an account draws its shared concurrency from. A row here wins
-- over the provenance recorded by an import; provider_id NULL means an operator
-- moved the account out (or its provider was deleted) and it stays independent.
CREATE TABLE IF NOT EXISTS provider_accounts (
    account_id BIGINT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    provider_id BIGINT REFERENCES mature_providers(id) ON DELETE SET NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS provider_accounts_provider ON provider_accounts(provider_id) WHERE provider_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS accounts_provider_binding
    ON accounts (provider_profit_positive_id(extra#>>'{provider_binding,provider_id}'))
    WHERE deleted_at IS NULL AND extra ? 'provider_binding';
