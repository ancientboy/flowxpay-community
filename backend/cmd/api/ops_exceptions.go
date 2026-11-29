package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
)

// Results use the original order or statement reference. Metadata stays read-only.
func opsExceptions(_ http.ResponseWriter, r *http.Request, tx *sql.Tx, _, _ string) (int, any, error) {
	var records json.RawMessage
	err := tx.QueryRowContext(r.Context(), `SELECT coalesce(json_agg(x ORDER BY at,merchant_id,kind,direction,reference),'[]') FROM (
		SELECT * FROM (
			SELECT 'pending' AS kind,merchant_id,'collection' AS direction,id AS reference,id AS order_id,currency,amount_minor::text AS amount,created_at AS at,status AS detail
			FROM payments WHERE status='pending_confirmation' AND created_at<now()-interval '5 minutes'
			UNION ALL
			SELECT 'pending',merchant_id,'payout',id,id,currency,amount_minor::text,created_at,status
			FROM sandbox_payouts WHERE status='pending_confirmation' AND created_at<now()-interval '5 minutes'
			UNION ALL
			SELECT 'notification',e.merchant_id,CASE WHEN e.payout_id IS NULL THEN 'collection' ELSE 'payout' END,
				e.id,coalesce(e.payment_id,e.payout_id),coalesce(p.currency,o.currency),coalesce(p.amount_minor,o.amount_minor)::text,e.created_at,e.state
			FROM collection_outbox e LEFT JOIN payments p ON p.id=e.payment_id LEFT JOIN sandbox_payouts o ON o.id=e.payout_id
			WHERE e.state IN ('failed','unconfigured') OR (e.state='pending' AND e.created_at<now()-interval '5 minutes')
			UNION ALL
			SELECT 'statement',e.merchant_id,e.kind,e.account_id||' / '||e.currency||' / '||e.batch_id||' / '||e.id,e.order_id,e.currency,e.gross_minor::text,b.imported_at,
                CASE WHEN e.match_status='matched' THEN 'net_amount_mismatch' ELSE e.match_status END
			FROM sandbox_settlement_entries e JOIN sandbox_settlement_batches b ON
				(b.merchant_id,b.account_id,b.currency,b.id)=(e.merchant_id,e.account_id,e.currency,e.batch_id)
			WHERE NOT e.acknowledged AND (e.match_status<>'matched' OR e.net_minor<>e.gross_minor-e.fee_minor)
		) q WHERE ($1='' OR merchant_id=$1) ORDER BY at,merchant_id,kind,direction,reference LIMIT 100
	) x`, r.URL.Query().Get("merchant")).Scan(&records)
	return 200, records, err
}
