CREATE TABLE IF NOT EXISTS sandbox_balance_journal (
 seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 merchant_id text NOT NULL, account_id text NOT NULL, currency text NOT NULL,
 kind text NOT NULL, reference text NOT NULL,
 available_delta bigint NOT NULL DEFAULT 0, reserved_delta bigint NOT NULL DEFAULT 0,
 settlement_held_delta bigint NOT NULL DEFAULT 0, recorded_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS journal_account_seq ON sandbox_balance_journal(merchant_id,account_id,currency,seq);
CREATE UNIQUE INDEX IF NOT EXISTS journal_opening ON sandbox_balance_journal(merchant_id,account_id,currency,kind)
 WHERE kind IN ('pool_opening','settlement_opening');
-- Initialization runs in one migration transaction. Lock both sources before taking their opening balances.
LOCK TABLE sandbox_payout_accounts, sandbox_settlement_requests IN SHARE ROW EXCLUSIVE MODE;
INSERT INTO sandbox_balance_journal(merchant_id,account_id,currency,kind,reference,available_delta,reserved_delta)
 SELECT merchant_id,account_id,currency,'pool_opening',account_id,available_minor,reserved_minor FROM sandbox_payout_accounts
 ON CONFLICT DO NOTHING;
-- Existing accounts with orders created after the upgrade already have a live journal.
INSERT INTO sandbox_balance_journal(merchant_id,account_id,currency,kind,reference,settlement_held_delta)
 SELECT r.merchant_id,r.account_id,r.currency,'settlement_opening',r.account_id,sum(r.source_minor)
 FROM sandbox_settlement_requests r WHERE r.phase NOT IN ('cancelled','confirmed')
 AND NOT EXISTS(SELECT FROM sandbox_balance_journal j WHERE (j.merchant_id,j.account_id,j.currency)=(r.merchant_id,r.account_id,r.currency)
 AND j.kind IN ('settlement_opening','settlement_requested'))
 GROUP BY r.merchant_id,r.account_id,r.currency ON CONFLICT DO NOTHING;

CREATE OR REPLACE FUNCTION flowx_journal_pool() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE kind text; ref text; a bigint; b bigint;
BEGIN
 IF TG_OP='INSERT' THEN
    kind:='pool_opening'; ref:=NEW.account_id; a:=NEW.available_minor; b:=NEW.reserved_minor;
 ELSE
    a:=NEW.available_minor-OLD.available_minor; b:=NEW.reserved_minor-OLD.reserved_minor;
    IF a=0 AND b=0 THEN RETURN NEW; END IF;
    kind:=coalesce(nullif(current_setting('flowx.reason',true),''),'account_adjustment');
    ref:=coalesce(nullif(current_setting('flowx.reference',true),''),NEW.account_id);
 END IF;
 -- Serialize sequence allocation and commit order within this account for keyset readers.
 PERFORM pg_advisory_xact_lock(hashtextextended(NEW.merchant_id||'/'||NEW.account_id||'/'||NEW.currency,923));
 INSERT INTO sandbox_balance_journal(merchant_id,account_id,currency,kind,reference,available_delta,reserved_delta)
 VALUES(NEW.merchant_id,NEW.account_id,NEW.currency,kind,ref,a,b);
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER journal_pool AFTER INSERT OR UPDATE OF available_minor,reserved_minor ON sandbox_payout_accounts
 FOR EACH ROW EXECUTE FUNCTION flowx_journal_pool();

CREATE OR REPLACE FUNCTION flowx_journal_settlement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE amount bigint; kind text;
BEGIN
 IF TG_OP='INSERT' AND NEW.phase NOT IN ('cancelled','confirmed') THEN
    amount:=NEW.source_minor; kind:='settlement_requested';
 ELSIF TG_OP='UPDATE' AND OLD.phase NOT IN ('cancelled','confirmed') AND NEW.phase IN ('cancelled','confirmed') THEN
    amount:=-NEW.source_minor; kind:='settlement_'||NEW.phase;
 ELSE RETURN NEW;
 END IF;
 -- Serialize sequence allocation and commit order within this account for keyset readers.
 PERFORM pg_advisory_xact_lock(hashtextextended(NEW.merchant_id||'/'||NEW.account_id||'/'||NEW.currency,923));
 INSERT INTO sandbox_balance_journal(merchant_id,account_id,currency,kind,reference,settlement_held_delta)
 VALUES(NEW.merchant_id,NEW.account_id,NEW.currency,kind,NEW.id::text,amount);
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER journal_settlement AFTER INSERT OR UPDATE OF phase ON sandbox_settlement_requests
 FOR EACH ROW EXECUTE FUNCTION flowx_journal_settlement();

ALTER TABLE payments ADD COLUMN IF NOT EXISTS last_check_at timestamptz, ADD COLUMN IF NOT EXISTS check_stop_reason text;
ALTER TABLE sandbox_refunds ADD COLUMN IF NOT EXISTS last_check_at timestamptz;
ALTER TABLE sandbox_payouts ADD COLUMN IF NOT EXISTS last_check_at timestamptz;

CREATE TABLE IF NOT EXISTS sandbox_recovery_logs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, merchant_id text NOT NULL REFERENCES merchants(id),
 direction text NOT NULL CHECK(direction IN ('collection','refund','payout')), subject_id text NOT NULL,
 actor text NOT NULL, action text NOT NULL CHECK(action IN ('claim','note','release')), note text NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS recovery_log_subject ON sandbox_recovery_logs(merchant_id,direction,subject_id,id DESC);
CREATE OR REPLACE VIEW sandbox_recovery_orders AS
 SELECT merchant_id,'collection'::text AS direction,id AS subject_id,id AS order_id,status,currency,amount_minor,check_attempts,last_check_at,next_check_at,check_stop_reason FROM payments
 UNION ALL SELECT merchant_id,'refund',id,payment_id,status,currency,amount_minor,check_attempts,last_check_at,next_check_at,NULL FROM sandbox_refunds
 UNION ALL SELECT merchant_id,'payout',id,id,status,currency,amount_minor,check_attempts,last_check_at,next_check_at,NULL FROM sandbox_payouts;

CREATE TABLE IF NOT EXISTS sandbox_insight_keys (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), key_hash bytea NOT NULL UNIQUE, merchant_id text NOT NULL REFERENCES merchants(id),
 label text NOT NULL, created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),revoked_at timestamptz,revoked_by text,
 FOREIGN KEY(merchant_id,created_by) REFERENCES merchant_members(merchant_id,id)
);
ALTER TABLE sandbox_recovery_logs ADD COLUMN IF NOT EXISTS request_id uuid NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS recovery_request_once ON sandbox_recovery_logs(merchant_id,request_id);
