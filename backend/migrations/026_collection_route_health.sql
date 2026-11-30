ALTER TABLE collection_route_changes
    ADD COLUMN IF NOT EXISTS primary_paused boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS probe_token text;
