ALTER TABLE merchants ADD COLUMN IF NOT EXISTS business_profile text NOT NULL DEFAULT 'combined'
 CHECK(business_profile IN ('agent','payments','combined'));
ALTER TABLE sandbox_merchant_onboardings ALTER COLUMN site_id DROP NOT NULL;
CREATE TABLE IF NOT EXISTS spend_apps (
 id text PRIMARY KEY, merchant_id text NOT NULL REFERENCES merchants(id), name text NOT NULL,
 secret_hash bytea NOT NULL UNIQUE, accounts text[] NOT NULL, payee text NOT NULL,
 per_order bigint NOT NULL CHECK(per_order>0), monthly bigint NOT NULL CHECK(monthly>=per_order),
 created_by text NOT NULL, disabled_at timestamptz, UNIQUE(merchant_id,id), UNIQUE(merchant_id,name)
);
CREATE TABLE IF NOT EXISTS spend_consents (
 id text PRIMARY KEY, merchant_id text NOT NULL, app_id text NOT NULL, user_ref text NOT NULL, agent_name text NOT NULL,
 request_key text NOT NULL, verifier_hash bytea NOT NULL, browser_hash bytea NOT NULL UNIQUE,
 per_order bigint NOT NULL, monthly bigint NOT NULL, expires_at timestamptz NOT NULL,
 decision text NOT NULL DEFAULT 'pending' CHECK(decision IN ('pending','approved','denied','revoked')),
 grant_id text UNIQUE REFERENCES spend_grants(id), grant_expires_at timestamptz NOT NULL,
 FOREIGN KEY(merchant_id,app_id) REFERENCES spend_apps(merchant_id,id), UNIQUE(app_id,request_key)
);
CREATE INDEX IF NOT EXISTS spend_consents_user_idx ON spend_consents(app_id,user_ref);
ALTER TABLE spend_intents ADD COLUMN IF NOT EXISTS application_scope text NOT NULL DEFAULT '';
ALTER TABLE spend_intents DROP CONSTRAINT IF EXISTS spend_intents_merchant_id_order_ref_key;
CREATE UNIQUE INDEX IF NOT EXISTS spend_order_scope_idx ON spend_intents(merchant_id,application_scope,order_ref);
