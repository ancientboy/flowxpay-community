-- One external card per approved attempt. Persist dispatch before sending.
-- Only opaque provider references are retained. PAN and CVV never enter the ledger.
CREATE TABLE IF NOT EXISTS spend_lithic_jobs (
 intent_id text PRIMARY KEY REFERENCES spend_intents(id),
 attempt_id text NOT NULL UNIQUE REFERENCES spend_attempts(id),
 phase text NOT NULL CHECK(phase IN ('issue','find_card','authorize','find_auth','clear','find_clear','seal','find_sealed','paid','refund','find_refund','done','close','find_closed','stopped','review')),
 card_cursor text NOT NULL DEFAULT '', card_token text NOT NULL DEFAULT '', purchase_token text NOT NULL DEFAULT '', return_token text NOT NULL DEFAULT '',
 next_check timestamptz NOT NULL DEFAULT now(), checks integer NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS spend_lithic_due ON spend_lithic_jobs(next_check) WHERE phase NOT IN ('paid','done','stopped','review');
