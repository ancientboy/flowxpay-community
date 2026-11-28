-- Historical deliveries have no recorded acknowledgement time.
ALTER TABLE collection_outbox ADD COLUMN IF NOT EXISTS delivered_at timestamptz;
CREATE INDEX IF NOT EXISTS collection_inbox_subject_time
    ON collection_inbox (merchant_id, subject_id, received_at DESC, event_id DESC);
CREATE INDEX IF NOT EXISTS collection_outbox_subject_time
    ON collection_outbox (merchant_id, subject_id, created_at DESC, id DESC);
