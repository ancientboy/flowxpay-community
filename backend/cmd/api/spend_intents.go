package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
)

type spendQuoteRequest struct {
	Offer       string `json:"offer"`
	Rail        string `json:"rail,omitempty"`
	Policy      string `json:"policy"`
	Destination string `json:"expected_destination,omitempty"`
}

const quoteView = `SELECT id,offer,payee,destination,rail,policy,amount AS amount_usd_minor,
 (candidates->0->>'fee_usd_minor')::bigint AS fee_usd_minor,
 amount+(candidates->0->>'fee_usd_minor')::bigint AS total_usd_minor,
 amount+(candidates->0->>'fee_usd_minor')::bigint > (SELECT approval_above FROM spend_grants WHERE id=spend_quotes.grant_id) AS approval_required,candidates,expires_at, 'USD' AS budget_currency,
 CASE WHEN rail='stablecoin' THEN amount*10000 END AS sandbox_usdc_atomic,
 CASE WHEN rail='stablecoin' THEN 'sandbox-local' END AS network,
 CASE WHEN rail='stablecoin' THEN 'USDC-test' END AS asset
 FROM spend_quotes `

func createSpendQuote(w http.ResponseWriter, r *http.Request, tx *sql.Tx, g spendGrant) (int, any, error) {
	var in spendQuoteRequest
	if !parseJSON(w, r, &in) {
		return 0, nil, nil
	}
	key := singleRequestHeader(r, "Idempotency-Key")
	if !clientID.MatchString(key) {
		return spendError(w, 400, "invalid_key", "Supply an Idempotency-Key.")
	}
	if in.Policy == "" {
		in.Policy = "lowest_fee"
	}
	if !slices.Contains([]string{"lowest_fee", "priority"}, in.Policy) || !slices.Contains([]string{"", "card", "stablecoin"}, in.Rail) {
		return spendError(w, 400, "invalid_policy", "Select a supported rail and route preference.")
	}
	raw, _ := json.Marshal(in)
	hash := fmt.Sprintf("%x", sha256.Sum256(raw))
	ctx := r.Context()
	var id, oldHash string
	err := tx.QueryRowContext(ctx, "SELECT id,request_hash FROM spend_quotes WHERE grant_id=$1 AND request_key=$2", g.ID, key).Scan(&id, &oldHash)
	if err == nil && oldHash != hash {
		return spendError(w, 409, "idempotency_conflict", "Use the original quote parameters.")
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, nil, err
	}
	if errors.Is(err, sql.ErrNoRows) {
		o, err := spendOfferByID(ctx, tx, g.Merchant, in.Offer)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, nil, err
		}
		if err != nil || !slices.Contains(g.Payees, o.Payee) {
			return spendError(w, 403, "payee_denied", "Offer is outside this authorization.")
		}
		routes, err := spendCandidates(ctx, tx, g, o, in.Rail, in.Policy)
		if err != nil {
			return 0, nil, err
		}
		if len(routes) == 0 {
			return spendError(w, 409, "no_eligible_route", "No authorized funded route accepts this purchase.")
		}
		first := routes[0]
		destination := o.destination(first.Rail)
		if in.Destination != "" && in.Destination != destination {
			return spendError(w, 409, "destination_mismatch", "The requested destination differs from the verified offer.")
		}
		// Keep the approved payee, rail and maximum fee intact if the first route cannot accept.
		routes = slices.DeleteFunc(routes, func(c spendCandidate) bool { return c.Rail != first.Rail || c.Fee > first.Fee })
		candidates, _ := json.Marshal(routes)
		id = newResourceID("quote_")
		_, err = tx.ExecContext(ctx, `INSERT INTO spend_quotes(id,grant_id,request_key,request_hash,offer,payee,destination,rail,amount,candidates,policy,expires_at)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,clock_timestamp()+interval '10 minutes')`, id, g.ID, key, hash, o.ID, o.Payee, destination, first.Rail, o.Amount, candidates, in.Policy)
		if err != nil {
			return 0, nil, err
		}
	}
	v, err := spendJSON(ctx, tx, "SELECT to_jsonb(x) FROM ("+quoteView+"WHERE id=$1) x", id)
	return 200, v, err
}
func spendAccountReady(ctx context.Context, tx *sql.Tx, merchant, account string, total int64) (bool, error) {
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM spend_accounts a WHERE a.merchant_id=$1 AND a.id=$2 AND a.enabled AND (`+spendAvailable+`) >= $3)`, merchant, account, total).Scan(&ok)
	return ok, err
}
func submitSpendIntent(w http.ResponseWriter, r *http.Request, tx *sql.Tx, g spendGrant) (int, any, error) {
	if !g.CanPay {
		return spendError(w, 403, "spending_denied", "This grant permits reads and quotes only.")
	}
	var in struct {
		Quote     string `json:"quote_id"`
		Reference string `json:"order_ref"`
	}
	if !parseJSON(w, r, &in) {
		return 0, nil, nil
	}
	key := singleRequestHeader(r, "Idempotency-Key")
	if !clientID.MatchString(key) || !clientID.MatchString(in.Reference) || !clientID.MatchString(in.Quote) {
		return spendError(w, 400, "invalid_order", "Supply a quote ID, order reference and Idempotency-Key.")
	}
	ctx := r.Context()
	var id, oldQuote, ref, oldKey string
	err := tx.QueryRowContext(ctx, `SELECT id,quote_id,order_ref,request_key FROM spend_intents WHERE grant_id=$1 AND (request_key=$2 OR quote_id=$3 OR order_ref=$4) LIMIT 1`, g.ID, key, in.Quote, in.Reference).Scan(&id, &oldQuote, &ref, &oldKey)
	if err == nil {
		if oldQuote != in.Quote || ref != in.Reference || oldKey != key {
			return spendError(w, 409, "idempotency_conflict", "Resume the original intent.")
		}
		return readSpendIntent(r, tx, g.Merchant, g.ID, id)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, nil, err
	}
	var amount int64
	var candidates []byte
	var expired bool
	err = tx.QueryRowContext(ctx, `SELECT amount,candidates,expires_at<=clock_timestamp() FROM spend_quotes WHERE id=$1 AND grant_id=$2`, in.Quote, g.ID).Scan(&amount, &candidates, &expired)
	if err != nil {
		return 0, nil, err
	}
	if expired {
		return spendError(w, 409, "quote_expired", "Request a new quote.")
	}
	var routes []spendCandidate
	if err = json.Unmarshal(candidates, &routes); err != nil {
		return 0, nil, err
	}
	route := routes[0]
	total := amount + route.Fee
	used, err := monthlySpendUsed(ctx, tx, g.ID)
	if err != nil {
		return 0, nil, err
	}
	if total > g.PerOrder || used+total > g.Monthly {
		return spendError(w, 409, "budget_exceeded", "The fee-inclusive purchase exceeds available authority.")
	}
	ready, err := spendAccountReady(ctx, tx, g.Merchant, route.Account, total)
	if err != nil {
		return 0, nil, err
	}
	if !ready {
		return spendError(w, 409, "requote", "The quoted funding account is unavailable.")
	}
	state := "queued"
	if total > g.Approval {
		state = "awaiting_approval"
	}
	id = newResourceID("spend_")
	scope := ""
	if g.App != "" {
		scope = g.App + "/" + g.User
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO spend_intents(id,merchant_id,grant_id,quote_id,order_ref,request_key,state,account_id,total,application_scope,period) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,date_trunc('month',clock_timestamp() AT TIME ZONE 'UTC')::date) ON CONFLICT DO NOTHING`, id, g.Merchant, g.ID, in.Quote, in.Reference, key, state, route.Account, total, scope)
	if err != nil {
		return 0, nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, nil, err
	}
	if n == 0 {
		return spendError(w, 409, "order_reference_used", "The order reference is already reserved.")
	}
	_, v, err := readSpendIntent(r, tx, g.Merchant, g.ID, id)
	return 201, v, err
}
func manageSpendIntent(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	var in struct{}
	if !parseJSON(w, r, &in) {
		return 0, nil, nil
	}
	ctx := r.Context()
	if err := spendTenantLock(ctx, tx, m.MerchantID); err != nil {
		return 0, nil, err
	}
	id := r.PathValue("id")
	var state, approver string
	var valid bool
	err := tx.QueryRowContext(ctx, `SELECT i.state,g.approver,g.revoked_at IS NULL AND LEAST(g.expires_at,q.expires_at)>clock_timestamp() FROM spend_intents i JOIN spend_grants g ON g.id=i.grant_id JOIN spend_quotes q ON q.id=i.quote_id WHERE i.merchant_id=$1 AND i.id=$2`, m.MerchantID, id).Scan(&state, &approver, &valid)
	if err != nil {
		return 0, nil, err
	}
	switch r.PathValue("action") {
	case "approve":
		if approver != "" && approver != m.ID {
			return spendError(w, 403, "approver_required", "The nominated approver is required.")
		}
		if state == "awaiting_approval" && valid {
			_, err = tx.ExecContext(ctx, `UPDATE spend_intents SET state='queued',approved_by=$2,updated_at=now() WHERE id=$1`, id, m.ID)
		} else {
			return spendError(w, 409, "approval_unavailable", "Check the original intent, grant and quote.")
		}
	case "cancel":
		if state == "queued" || state == "awaiting_approval" {
			_, err = tx.ExecContext(ctx, `UPDATE spend_intents SET state='cancelled',reason='administrator_cancelled',updated_at=now() WHERE id=$1`, id)
		} else if state != "cancelled" {
			return spendError(w, 409, "already_submitted", "Read the original payment status.")
		}
	case "refund":
		if state == "succeeded" {
			var external bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM spend_lithic_jobs WHERE intent_id=$1)", id).Scan(&external); err != nil {
				return 0, nil, err
			}
			if external {
				_, err = tx.ExecContext(ctx, "UPDATE spend_lithic_jobs SET phase='refund',checks=0,next_check=now() WHERE intent_id=$1 AND phase='paid'", id)
				if err == nil {
					_, err = tx.ExecContext(ctx, "UPDATE spend_intents SET refunded_by=COALESCE(refunded_by,$2),reason=CASE WHEN reason='' THEN 'lithic_refund_pending' ELSE reason END WHERE id=$1", id, m.ID)
				}
				break
			}
			var refund string
			err = tx.QueryRowContext(ctx, `INSERT INTO spend_provider_refunds(receipt,refund_receipt,total_usd_minor)
             SELECT e.receipt,$2,i.total FROM spend_intents i JOIN spend_provider_receipts e ON e.receipt=i.receipt WHERE i.id=$1
             ON CONFLICT(receipt) DO UPDATE SET receipt=EXCLUDED.receipt RETURNING refund_receipt`, id, newResourceID("sim_refund_")).Scan(&refund)
			if err == nil {
				_, err = tx.ExecContext(ctx, `UPDATE spend_intents SET state='refunded',refunded_by=$2,refund_receipt=$3,updated_at=now() WHERE id=$1`, id, m.ID, refund)
			}
		} else if state != "refunded" {
			return spendError(w, 409, "refund_unavailable", "A settled sandbox purchase is required.")
		}
	default:
		return spendError(w, 400, "unknown_action", "Unknown intent action.")
	}
	if err != nil {
		return 0, nil, err
	}
	return readSpendIntent(r, tx, m.MerchantID, "", id)
}
