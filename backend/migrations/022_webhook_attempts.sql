CREATE TABLE IF NOT EXISTS merchant_webhook_attempts (
    event_id text NOT NULL REFERENCES collection_outbox(id) ON DELETE CASCADE,
    attempt integer NOT NULL CHECK (attempt > 0),
    finished_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    outcome text NOT NULL CHECK (outcome IN ('acknowledged','http_error','timeout','transport_error','request_error')),
    http_status integer CHECK (http_status BETWEEN 100 AND 999),
    PRIMARY KEY (event_id,attempt),
    CHECK ((http_status IS NOT NULL) = (outcome IN ('acknowledged','http_error')))
);
