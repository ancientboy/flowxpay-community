package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// All adapters here are local simulations. No bearer token, destination or
// merchant-supplied string is used to issue a network request or sign real funds.
type spendInstruction struct {
	Intent, Attempt, Account, Destination, Rail, Behavior string
	Amount                                                int64
}
type spendAdapter interface {
	Submit(context.Context, *sql.Tx, spendInstruction) (string, error)
}
type sandboxCardSpend struct{}
type sandboxWalletSpend struct{}

func (sandboxCardSpend) Submit(ctx context.Context, tx *sql.Tx, i spendInstruction) (string, error) {
	return recordSandboxSpend(ctx, tx, i, "sim_card_")
}
func (sandboxWalletSpend) Submit(ctx context.Context, tx *sql.Tx, i spendInstruction) (string, error) {
	return recordSandboxSpend(ctx, tx, i, "sim_usdc_")
}
func recordSandboxSpend(ctx context.Context, tx *sql.Tx, i spendInstruction, prefix string) (string, error) {
	if i.Behavior == "reject_before_accept" {
		return "rejected", nil
	}
	terms, proof, err := authorizeSandboxSpend(ctx, tx, i)
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO spend_provider_receipts(attempt_id,receipt,account_id,destination,amount,rail) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(attempt_id) DO NOTHING`, i.Attempt, prefix+i.Attempt, i.Account, i.Destination, i.Amount, i.Rail)
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO spend_sim_proofs(attempt_id,asset,network,atomic_amount,proof) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", i.Attempt, terms.Asset, terms.Network, terms.Atomic, proof)
	if err != nil {
		return "", err
	}
	if i.Behavior == "lose_response" {
		return "unknown", nil
	}
	return "accepted", nil
}

// Match the original attempt and all payment terms before recognizing an event.
// Duplicate delivery is harmless even if another worker applied it first.
func settleSpend(ctx context.Context, tx *sql.Tx, id string) error {
	if err := verifyOriginalProof(ctx, tx, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if errors.Is(err, errSpendEvidence) {
			_, err = tx.ExecContext(ctx, "UPDATE spend_intents SET reason='evidence_mismatch',updated_at=now() WHERE id=$1 AND state='unknown'", id)
		}
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE spend_intents i SET state='succeeded',receipt=e.receipt,reason='',updated_at=clock_timestamp()
 FROM spend_attempts t,spend_provider_receipts e,spend_quotes q
 WHERE i.id=$1 AND i.state='unknown' AND t.intent_id=i.id AND t.account_id=i.account_id AND t.outcome IN ('accepted','unknown')
 AND e.attempt_id=t.id AND e.account_id=t.account_id AND q.id=i.quote_id AND e.rail=q.rail AND e.destination=q.destination AND e.amount=q.amount`, id)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE spend_attempts t SET outcome='confirmed' FROM spend_intents i,spend_provider_receipts e WHERE i.id=$1 AND i.state='succeeded' AND t.intent_id=i.id AND e.attempt_id=t.id AND e.receipt=i.receipt AND t.outcome<>'confirmed'`, id)
	return err
}
func (s *server) processSpend(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var merchant, id string
	err = tx.QueryRowContext(ctx, `SELECT i.merchant_id,i.id FROM spend_intents i JOIN spend_grants g ON g.id=i.grant_id JOIN spend_quotes q ON q.id=i.quote_id WHERE (i.state='queued' OR (i.state='unknown' AND i.reason<>'evidence_mismatch' AND NOT EXISTS (SELECT FROM spend_lithic_jobs j WHERE j.intent_id=i.id))) OR (i.state='awaiting_approval' AND LEAST(q.expires_at,g.expires_at)<=clock_timestamp()) ORDER BY i.updated_at,i.id LIMIT 1`).Scan(&merchant, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = spendTenantLock(ctx, tx, merchant); err != nil {
		return err
	}
	var i spendInstruction
	var state, offer, reason, provider string
	var active, enabled bool
	var candidates []byte
	err = tx.QueryRowContext(ctx, `SELECT i.state,i.account_id,i.reason,q.offer,q.destination,q.rail,q.amount,q.candidates,a.behavior,a.enabled,a.provider,
 g.revoked_at IS NULL AND LEAST(g.expires_at,q.expires_at)>clock_timestamp() FROM spend_intents i JOIN spend_grants g ON g.id=i.grant_id JOIN spend_quotes q ON q.id=i.quote_id JOIN spend_accounts a ON a.id=i.account_id WHERE i.id=$1`, id).Scan(&state, &i.Account, &reason, &offer, &i.Destination, &i.Rail, &i.Amount, &candidates, &i.Behavior, &enabled, &provider, &active)
	if err != nil {
		return err
	}
	if state == "unknown" && provider == lithicProvider {
		return nil
	}
	if state == "unknown" {
		if err = settleSpend(ctx, tx, id); err != nil {
			return err
		}
		// Fair scheduling also for an original receipt that is not available yet.
		if _, err = tx.ExecContext(ctx, "UPDATE spend_intents SET updated_at=now() WHERE id=$1 AND state='unknown'", id); err != nil {
			return err
		}
		return tx.Commit()
	}
	if state != "queued" && state != "awaiting_approval" {
		return nil
	}
	if !active {
		_, err = tx.ExecContext(ctx, "UPDATE spend_intents SET state='cancelled',reason='authorization_or_quote_expired',updated_at=now() WHERE id=$1", id)
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	if state == "awaiting_approval" {
		return nil
	}
	o, err := spendOfferByID(ctx, tx, merchant, offer)
	if err != nil {
		return err
	}
	if o.destination(i.Rail) != i.Destination || o.Amount != i.Amount {
		return errors.New("invalid sandbox checkout terms")
	}
	i.Intent = id
	i.Attempt = newResourceID("attempt_")
	_, err = tx.ExecContext(ctx, "INSERT INTO spend_attempts(id,intent_id,account_id,outcome,reason) VALUES($1,$2,$3,'pending',$4)", i.Attempt, id, i.Account, reason)
	if err != nil {
		return err
	}
	if provider == lithicProvider && enabled && lithicEnabled(merchant) {
		if _, err = tx.ExecContext(ctx, "INSERT INTO spend_lithic_jobs(intent_id,attempt_id,phase) VALUES($1,$2,'issue')", id, i.Attempt); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE spend_intents SET state='unknown',reason='lithic_processing',updated_at=now() WHERE id=$1", id); err != nil {
			return err
		}
		return tx.Commit()
	}
	outcome := "rejected"
	if enabled && provider != lithicProvider {
		var adapter spendAdapter = sandboxCardSpend{}
		if i.Rail == "stablecoin" {
			adapter = sandboxWalletSpend{}
		}
		outcome, err = adapter.Submit(ctx, tx, i)
		if err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE spend_attempts SET outcome=$2 WHERE id=$1", i.Attempt, outcome); err != nil {
		return err
	}
	if outcome == "rejected" {
		var routes []spendCandidate
		if err = json.Unmarshal(candidates, &routes); err != nil {
			return err
		}
		nextState := "failed"
		nextAccount := i.Account
		nextReason := "no_eligible_backup"
		var newTotal int64
		for _, route := range routes {
			var tried bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM spend_attempts WHERE intent_id=$1 AND account_id=$2)`, id, route.Account).Scan(&tried); err != nil {
				return err
			}
			if tried {
				continue
			}
			ready, err := spendAccountReady(ctx, tx, merchant, route.Account, i.Amount+route.Fee)
			if err != nil {
				return err
			}
			if ready {
				nextState = "queued"
				nextAccount = route.Account
				newTotal = i.Amount + route.Fee
				nextReason = "previous_route_rejected_before_acceptance"
				break
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE spend_intents SET state=$2,account_id=$3,reason=$4,total=COALESCE(NULLIF($5::bigint,0),total),updated_at=now() WHERE id=$1`, id, nextState, nextAccount, nextReason, newTotal)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE spend_intents SET state='unknown',reason='verify_original_attempt',updated_at=now() WHERE id=$1`, id)
		if err == nil && outcome == "accepted" {
			err = settleSpend(ctx, tx, id)
		}
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
