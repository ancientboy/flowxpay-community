-- Dedicated sandbox payer accounts. Available funds never include merchant settlement balances.
CREATE TABLE IF NOT EXISTS spend_accounts (
 id text PRIMARY KEY, merchant_id text NOT NULL REFERENCES merchants(id), provider text NOT NULL,
 enabled boolean NOT NULL DEFAULT true, behavior text NOT NULL DEFAULT 'normal',
 opening_minor bigint NOT NULL CHECK(opening_minor >= 0), created_by text NOT NULL,
 UNIQUE(merchant_id,provider), UNIQUE(merchant_id,id)
);
CREATE TABLE IF NOT EXISTS spend_grants (
 id text PRIMARY KEY, merchant_id text NOT NULL REFERENCES merchants(id), label text NOT NULL, issue_key text NOT NULL, UNIQUE(merchant_id,issue_key),
 key_hash bytea NOT NULL UNIQUE, accounts text[] NOT NULL, payees text[] NOT NULL,
 per_order bigint NOT NULL CHECK(per_order>0), monthly bigint NOT NULL CHECK(monthly>=per_order),
 approval_above bigint NOT NULL CHECK(approval_above>=0), can_pay boolean NOT NULL,
 expires_at timestamptz NOT NULL, created_by text NOT NULL, approver text NOT NULL DEFAULT '',
 revoked_by text, revoked_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(merchant_id,id)
);
CREATE TABLE IF NOT EXISTS spend_quotes (
 id text PRIMARY KEY, grant_id text NOT NULL REFERENCES spend_grants(id), request_key text NOT NULL,
 request_hash text NOT NULL, offer text NOT NULL, payee text NOT NULL, destination text NOT NULL,
 rail text NOT NULL, amount bigint NOT NULL CHECK(amount>0), candidates jsonb NOT NULL, policy text NOT NULL,
 expires_at timestamptz NOT NULL, UNIQUE(grant_id,request_key), UNIQUE(grant_id,id)
);
CREATE TABLE IF NOT EXISTS spend_intents (
 id text PRIMARY KEY, merchant_id text NOT NULL, grant_id text NOT NULL, quote_id text NOT NULL UNIQUE,
 order_ref text NOT NULL, request_key text NOT NULL, state text NOT NULL CHECK(state IN
 ('awaiting_approval','queued','unknown','succeeded','failed','cancelled','refunded')),
 account_id text NOT NULL, total bigint NOT NULL CHECK(total>0), period date NOT NULL,
 approved_by text, receipt text, reason text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(), refund_receipt text, refunded_by text,
 FOREIGN KEY (merchant_id,grant_id) REFERENCES spend_grants(merchant_id,id),
 FOREIGN KEY (grant_id,quote_id) REFERENCES spend_quotes(grant_id,id),
 FOREIGN KEY (merchant_id,account_id) REFERENCES spend_accounts(merchant_id,id),
 UNIQUE(merchant_id,order_ref), UNIQUE(grant_id,request_key)
);
CREATE INDEX IF NOT EXISTS spend_work_idx ON spend_intents(created_at) WHERE state IN ('awaiting_approval','queued','unknown');
CREATE INDEX IF NOT EXISTS spend_budget_idx ON spend_intents(grant_id,period);
CREATE INDEX IF NOT EXISTS spend_funding_idx ON spend_intents(account_id);
CREATE TABLE IF NOT EXISTS spend_attempts (
 id text PRIMARY KEY, intent_id text NOT NULL REFERENCES spend_intents(id), account_id text NOT NULL REFERENCES spend_accounts(id),
 outcome text NOT NULL, reason text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), UNIQUE(intent_id,account_id)
);
-- The simulated upstream journal is separate from the orchestrator's reported outcome.
CREATE TABLE IF NOT EXISTS spend_provider_receipts (
 attempt_id text PRIMARY KEY REFERENCES spend_attempts(id), receipt text NOT NULL UNIQUE,
 account_id text NOT NULL, destination text NOT NULL, amount bigint NOT NULL, rail text NOT NULL
);
CREATE TABLE IF NOT EXISTS spend_offers (
 merchant_id text NOT NULL REFERENCES merchants(id), id text NOT NULL, payee text NOT NULL,
 amount bigint NOT NULL CHECK(amount>0), card_destination text NOT NULL DEFAULT '',
 wallet_destination text NOT NULL DEFAULT '', created_by text NOT NULL,
 PRIMARY KEY(merchant_id,id)
);
-- Generated keys below are solely for the isolated simulator, never customer card or wallet secrets.
CREATE TABLE IF NOT EXISTS spend_sim_keys (
 account_id text PRIMARY KEY REFERENCES spend_accounts(id), seed bytea NOT NULL CHECK(octet_length(seed)=32)
);
CREATE TABLE IF NOT EXISTS spend_sim_proofs (
 attempt_id text PRIMARY KEY REFERENCES spend_provider_receipts(attempt_id),
 asset text NOT NULL, network text NOT NULL, atomic_amount bigint NOT NULL, proof bytea NOT NULL
);
CREATE TABLE IF NOT EXISTS spend_provider_refunds (
 receipt text PRIMARY KEY REFERENCES spend_provider_receipts(receipt), refund_receipt text NOT NULL UNIQUE,
 total_usd_minor bigint NOT NULL CHECK(total_usd_minor>0)
);
