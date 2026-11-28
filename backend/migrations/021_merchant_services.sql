CREATE TABLE IF NOT EXISTS merchant_service_grants (
    merchant_id text NOT NULL,
    key_id text PRIMARY KEY,
    member_id text NOT NULL,
    payouts boolean NOT NULL,
    settlements boolean NOT NULL,
    webhooks boolean NOT NULL,
    CHECK (payouts OR settlements OR webhooks),
    FOREIGN KEY (merchant_id,key_id) REFERENCES merchant_api_keys(merchant_id,id),
    FOREIGN KEY (merchant_id,member_id) REFERENCES merchant_members(merchant_id,id)
);
ALTER TABLE collection_outbox ADD COLUMN IF NOT EXISTS retry_start integer NOT NULL DEFAULT 0;
CREATE TABLE IF NOT EXISTS merchant_webhook_replays (
    merchant_id text NOT NULL REFERENCES merchants(id),
    request_key text NOT NULL,
    event_id text NOT NULL REFERENCES collection_outbox(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (merchant_id,request_key)
);
CREATE INDEX IF NOT EXISTS outbox_merchant_recent ON collection_outbox(merchant_id,created_at DESC,id DESC);

ALTER TABLE collection_route_changes ADD COLUMN IF NOT EXISTS backup_account_id text,
    ADD COLUMN IF NOT EXISTS primary_unavailable_until timestamptz;
DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='collection_route_changes'::regclass AND conname='route_backup_owner') THEN
        ALTER TABLE collection_route_changes ADD CONSTRAINT route_backup_owner
            FOREIGN KEY (merchant_id,site_id,backup_account_id) REFERENCES sandbox_channel_accounts(merchant_id,site_id,id),
            ADD CHECK (backup_account_id<>account_id);
    END IF;
END $$;
