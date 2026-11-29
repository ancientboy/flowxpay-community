-- Capture pre-upgrade reporting once. Reapplying migrations must leave new
-- merchant-only orders unassigned, even when their route belongs to a site.
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_attribute WHERE attrelid='payments'::regclass AND attname='site_id' AND NOT attisdropped) THEN
        ALTER TABLE payments ADD COLUMN site_id text;
        UPDATE payments SET site_id=route_snapshot->>'site_id' WHERE route_snapshot->>'site_id' IS NOT NULL;
        ALTER TABLE payments ADD FOREIGN KEY (merchant_id,site_id) REFERENCES merchant_sites(merchant_id,id) NOT VALID;
    END IF;
    IF NOT EXISTS (SELECT FROM pg_attribute WHERE attrelid='sandbox_payouts'::regclass AND attname='site_id' AND NOT attisdropped) THEN
        ALTER TABLE sandbox_payouts ADD COLUMN site_id text,
            ADD COLUMN legacy_report_site_id text,
            ADD FOREIGN KEY (merchant_id, site_id) REFERENCES merchant_sites(merchant_id,id);
        -- Old payout requests had no site field. Preserve the original report
        -- dimension without changing their request identity on replay.
        UPDATE sandbox_payouts p SET legacy_report_site_id=a.site_id FROM sandbox_channel_accounts a
        WHERE (p.merchant_id,p.account_id)=(a.merchant_id,a.id);
    END IF;
END $$;
