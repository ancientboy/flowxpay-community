-- Monetary postings for the sandbox merchant statement, in integer USD cents.
CREATE TABLE IF NOT EXISTS spend_bill_entries (
 seq bigserial PRIMARY KEY, merchant_id text NOT NULL, intent_id text NOT NULL REFERENCES spend_intents(id),
 app_id text, user_ref text, app_name text, order_ref text NOT NULL, account_id text NOT NULL,
 payee text NOT NULL, kind text NOT NULL CHECK(kind IN ('reserve','adjust','release','purchase','refund','opening_hold')),
 booked_at timestamptz, purchase bigint NOT NULL DEFAULT 0, fee bigint NOT NULL DEFAULT 0,
 refund bigint NOT NULL DEFAULT 0, hold_delta bigint NOT NULL DEFAULT 0,
 possible_from timestamptz, possible_until timestamptz, receipt text, source text NOT NULL DEFAULT 'recorded',
 CHECK(purchase>=0 AND fee>=0 AND refund>=0)
);
CREATE INDEX IF NOT EXISTS spend_bill_month ON spend_bill_entries(merchant_id,booked_at,seq);
CREATE INDEX IF NOT EXISTS spend_bill_user ON spend_bill_entries(merchant_id,app_id,user_ref,booked_at,seq);
CREATE UNIQUE INDEX IF NOT EXISTS spend_bill_financial_once ON spend_bill_entries(intent_id,kind) WHERE kind IN ('purchase','refund');
CREATE TABLE IF NOT EXISTS spend_bill_migration (id boolean PRIMARY KEY CHECK(id), started_at timestamptz NOT NULL);

-- The first installation and trigger cutover are atomic. No history is recreated on restart.
DO $$
DECLARE cutover timestamptz;
BEGIN
 LOCK TABLE spend_intents IN SHARE ROW EXCLUSIVE MODE;
 INSERT INTO spend_bill_migration VALUES(true,clock_timestamp()) ON CONFLICT DO NOTHING RETURNING started_at INTO cutover;
 IF cutover IS NULL THEN RETURN; END IF;
 INSERT INTO spend_bill_entries(merchant_id,intent_id,app_id,user_ref,app_name,order_ref,account_id,payee,kind,booked_at,purchase,fee,refund,hold_delta,receipt,source,possible_from,possible_until)
 SELECT i.merchant_id,i.id,c.app_id,c.user_ref,a.name,i.order_ref,i.account_id,q.payee,v.kind,v.at,v.purchase,v.fee,v.refund,v.hold,v.receipt,'legacy',CASE WHEN v.at IS NULL THEN i.created_at END,CASE WHEN v.at IS NULL THEN i.updated_at END
 FROM spend_intents i JOIN spend_quotes q ON q.id=i.quote_id LEFT JOIN spend_consents c ON c.grant_id=i.grant_id LEFT JOIN spend_apps a ON a.id=c.app_id
 CROSS JOIN LATERAL (VALUES
 ('purchase',CASE WHEN i.state='succeeded' AND i.reason='' AND i.refunded_by IS NULL THEN i.updated_at END,q.amount,i.total-q.amount,0::bigint,0::bigint,i.receipt,i.state IN ('succeeded','refunded')),
 ('refund',i.updated_at,0,0,i.total,0,i.refund_receipt,i.state='refunded'),
 ('opening_hold',cutover,0,0,0,i.total,NULL,i.state IN ('awaiting_approval','queued','unknown'))
 ) v(kind,at,purchase,fee,refund,hold,receipt,include) WHERE v.include ORDER BY v.at NULLS FIRST,i.id,v.kind;
END $$;

CREATE OR REPLACE FUNCTION record_spend_bill_entry() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 prior_hold bigint := 0; current_hold bigint := 0; movement text;
 principal bigint:=0; charge_fee bigint:=0; returned bigint:=0; evidence text;
BEGIN
 IF TG_OP='UPDATE' THEN
  IF OLD.state=NEW.state AND OLD.total=NEW.total AND OLD.account_id=NEW.account_id THEN RETURN NEW; END IF;
  IF OLD.state IN ('awaiting_approval','queued','unknown') THEN prior_hold:=OLD.total; END IF;
 END IF;
 IF NEW.state IN ('awaiting_approval','queued','unknown') THEN current_hold:=NEW.total; END IF;
 IF NEW.state='succeeded' AND (TG_OP='INSERT' OR OLD.state<>'succeeded') THEN
  SELECT amount INTO STRICT principal FROM spend_quotes WHERE id=NEW.quote_id;
  charge_fee:=NEW.total-principal; evidence:=NEW.receipt; movement:='purchase';
 ELSIF NEW.state='refunded' AND (TG_OP='INSERT' OR OLD.state<>'refunded') THEN
  returned:=NEW.total; evidence:=NEW.refund_receipt; movement:='refund';
 ELSIF prior_hold=0 AND current_hold>0 THEN movement:='reserve';
 ELSIF prior_hold>0 AND current_hold=0 THEN movement:='release';
 ELSIF current_hold<>prior_hold THEN movement:='adjust';
 ELSE RETURN NEW; END IF;
 PERFORM pg_advisory_xact_lock(980314,hashtext(NEW.merchant_id));
 INSERT INTO spend_bill_entries(merchant_id,intent_id,app_id,user_ref,app_name,order_ref,account_id,payee,kind,booked_at,purchase,fee,refund,hold_delta,receipt)
 SELECT NEW.merchant_id,NEW.id,c.app_id,c.user_ref,a.name,NEW.order_ref,NEW.account_id,q.payee,movement,clock_timestamp(),
        principal,charge_fee,returned,current_hold-prior_hold,evidence
 FROM spend_quotes q LEFT JOIN spend_consents c ON c.grant_id=NEW.grant_id LEFT JOIN spend_apps a ON a.id=c.app_id
 WHERE q.id=NEW.quote_id;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS spend_bill_transition ON spend_intents;
CREATE TRIGGER spend_bill_transition AFTER INSERT OR UPDATE OF state,total,account_id ON spend_intents
 FOR EACH ROW EXECUTE FUNCTION record_spend_bill_entry();
