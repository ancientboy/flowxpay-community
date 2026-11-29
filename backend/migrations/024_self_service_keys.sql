CREATE TABLE IF NOT EXISTS merchant_key_grants (
    id text PRIMARY KEY,
    merchant_id text NOT NULL REFERENCES merchants(id),
    account_id text NOT NULL REFERENCES sandbox_channel_accounts(id),
    direction text NOT NULL CHECK (direction IN ('collection','payout')),
    operator_id text,
    disabled_at timestamptz,
    UNIQUE (merchant_id,id),
    FOREIGN KEY (merchant_id,operator_id) REFERENCES merchant_members(merchant_id,id),
    CHECK ((direction='payout')=(operator_id IS NOT NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS merchant_key_grant_active ON merchant_key_grants(merchant_id,account_id,direction) WHERE disabled_at IS NULL;

ALTER TABLE merchant_api_keys ADD COLUMN IF NOT EXISTS grant_id text,
    ADD COLUMN IF NOT EXISTS allow_write boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS expires_at timestamptz,
    ADD COLUMN IF NOT EXISTS last_used_at timestamptz;
DO $$ BEGIN
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='merchant_api_keys'::regclass AND conname='self_key_grant') THEN
        ALTER TABLE merchant_api_keys ADD CONSTRAINT self_key_grant FOREIGN KEY(merchant_id,grant_id) REFERENCES merchant_key_grants(merchant_id,id);
        DROP INDEX merchant_api_key_active_label;
        CREATE UNIQUE INDEX merchant_api_key_active_label ON merchant_api_keys(merchant_id,lower(label)) WHERE revoked_at IS NULL AND expires_at IS NULL;
    END IF;
END $$;

ALTER TABLE merchant_key_grants ADD COLUMN IF NOT EXISTS allow_write boolean NOT NULL DEFAULT false;
CREATE OR REPLACE VIEW active_merchant_key_grants AS
 SELECT g.id,g.merchant_id,g.account_id,g.direction,g.operator_id,g.allow_write,a.provider,a.site_id
 FROM merchant_key_grants g
 JOIN sandbox_channel_accounts a ON (a.merchant_id,a.id)=(g.merchant_id,g.account_id)
 LEFT JOIN sandbox_platform_channels c ON c.id=a.platform_channel_id
 LEFT JOIN sandbox_payout_accounts p ON (p.merchant_id,p.account_id)=(a.merchant_id,a.id)
 LEFT JOIN merchant_members m ON (m.merchant_id,m.id)=(g.merchant_id,g.operator_id)
 WHERE g.disabled_at IS NULL AND a.environment='sandbox' AND a.enabled AND COALESCE(c.enabled,true)
 AND (g.direction='collection' OR (p.account_id IS NOT NULL AND m.role='operator' AND m.disabled_at IS NULL));

ALTER TABLE sandbox_insight_keys ADD COLUMN IF NOT EXISTS last_used_at timestamptz;
