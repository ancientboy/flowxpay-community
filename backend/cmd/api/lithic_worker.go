package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/url"
	"os"
	"strings"
	"time"
)

type lithicJob struct {
	ID, Attempt, Phase, Card, Purchase, Return, Destination, Cursor string
	Amount                                                          int64
}

func setLithicPhase(ctx context.Context, tx *sql.Tx, id, phase string) error {
	_, err := tx.ExecContext(ctx, "UPDATE spend_lithic_jobs SET phase=$2,checks=0,next_check=now() WHERE intent_id=$1", id, phase)
	return err
}
func (j lithicJob) finish(ctx context.Context, tx *sql.Tx, phase, state, reason, receipt string) error {
	if err := setLithicPhase(ctx, tx, j.ID, phase); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE spend_intents SET state=$2,reason=$3,updated_at=now(),
 receipt=CASE WHEN $2='succeeded' AND $4<>'' THEN $4 ELSE receipt END,
 refund_receipt=CASE WHEN $2='refunded' THEN $4 ELSE refund_receipt END WHERE id=$1`, j.ID, state, reason, receipt)
	if err != nil {
		return err
	}
	outcome := "confirmed"
	if state == "failed" || state == "cancelled" {
		outcome = "rejected"
	} else if phase == "review" {
		outcome = "unknown"
	}
	_, err = tx.ExecContext(ctx, "UPDATE spend_attempts SET outcome=$2,reason=$3 WHERE id=$1", j.Attempt, outcome, reason)
	return err
}
func (j lithicJob) observe(ctx context.Context, tx *sql.Tx) error {
	switch j.Phase {
	case "find_card":
		// Normally the response stores the card token immediately. This lookup is
		// only for an interrupted issuance; never create another card on a timeout.
		if j.Card == "" {
			var list struct {
				Data []lithicCard
				More bool `json:"has_more"`
			}
			path := "cards?page_size=100"
			if j.Cursor != "" {
				path += "&starting_after=" + url.QueryEscape(j.Cursor)
			}
			if err := lithicRequest(ctx, "GET", path, nil, "", &list); err != nil {
				return err
			}
			for _, c := range list.Data {
				if j.cardMatches(c) {
					if j.Card != "" {
						return j.finish(ctx, tx, "review", "unknown", "lithic_ambiguous_card", "")
					}
					j.Card = c.Token
				}
			}
			if j.Card == "" {
				cursor := ""
				if list.More && len(list.Data) > 0 {
					cursor = list.Data[len(list.Data)-1].Token
				}
				_, err := tx.ExecContext(ctx, "UPDATE spend_lithic_jobs SET card_cursor=$2 WHERE intent_id=$1", j.ID, cursor)
				return err
			}
		}
		if j.Card == "" {
			return nil
		}
		if _, err := j.readCard(ctx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE spend_lithic_jobs SET card_token=$2 WHERE intent_id=$1", j.ID, j.Card); err != nil {
			return err
		}
		return setLithicPhase(ctx, tx, j.ID, "authorize")
	case "find_closed", "find_sealed":
		c, err := j.readCard(ctx)
		if err != nil {
			return err
		}
		if c.State == "CLOSED" {
			if j.Phase == "find_sealed" {
				return j.finish(ctx, tx, "paid", "succeeded", "", j.Purchase)
			}
			if j.Purchase != "" {
				return j.finish(ctx, tx, "stopped", "failed", "lithic_authorization_declined", "")
			}
			return j.finish(ctx, tx, "stopped", "cancelled", "lithic_card_closed", "")
		}
		return nil
	}
	refund := j.Phase == "find_refund"
	t, found, err := j.observation(ctx, refund)
	if err != nil || !found {
		return err
	}
	if !j.matches(t, refund) {
		state := "unknown"
		if refund {
			state = "succeeded"
		}
		return j.finish(ctx, tx, "review", state, "lithic_evidence_mismatch", "")
	}
	if refund {
		if j.settled(t, true) {
			if _, err = tx.ExecContext(ctx, "UPDATE spend_lithic_jobs SET return_token=$2 WHERE intent_id=$1", j.ID, t.Token); err != nil {
				return err
			}
			return j.finish(ctx, tx, "done", "refunded", "", t.Token)
		}
		return nil
	}
	if _, err = tx.ExecContext(ctx, "UPDATE spend_lithic_jobs SET purchase_token=$2 WHERE intent_id=$1", j.ID, t.Token); err != nil {
		return err
	}
	if j.settled(t, false) {
		return setLithicPhase(ctx, tx, j.ID, "seal")
	}
	if j.Phase == "find_auth" && t.Status == "PENDING" && t.Result == "APPROVED" && t.hasEvent("AUTHORIZATION", j.Amount) {
		return setLithicPhase(ctx, tx, j.ID, "clear")
	}
	if j.Phase == "find_auth" && t.Status == "DECLINED" && t.Result != "" && t.Result != "APPROVED" {
		return setLithicPhase(ctx, tx, j.ID, "close")
	}
	return nil
}

type lithicDispatch struct {
	method, path, waiting, tokenColumn string
	body                               any
}

func (j lithicJob) dispatch(ctx context.Context) (lithicDispatch, error) {
	d := lithicDispatch{method: "POST"}
	switch j.Phase {
	case "issue":
		d.path = "cards"
		d.waiting = "find_card"
		d.tokenColumn = "card_token"
		d.body = map[string]any{"type": "SINGLE_USE", "memo": j.Attempt, "spend_limit": j.Amount, "spend_limit_duration": "FOREVER"}
	case "authorize", "refund":
		card, err := j.readCard(ctx)
		if err != nil || len(card.PAN) != 16 {
			return d, errLithicLookup
		}
		if j.Phase == "authorize" && card.State != "OPEN" {
			return d, errLithicLookup
		}
		body := map[string]any{"pan": card.PAN, "descriptor": lithicLabel(j.Attempt), "amount": j.Amount, "billing_currency": "USD"}
		if j.Phase == "authorize" {
			body["merchant_acceptor_id"] = lithicLabel(j.Destination)
			d.path = "simulate/authorize"
			d.waiting = "find_auth"
			d.tokenColumn = "purchase_token"
		} else {
			d.path = "simulate/return"
			d.waiting = "find_refund"
			d.tokenColumn = "return_token"
		}
		d.body = body
	case "clear":
		d.path = "simulate/clearing"
		d.waiting = "find_clear"
		d.body = map[string]any{"token": j.Purchase, "amount": j.Amount}
	case "close", "seal":
		d.path = "cards/" + j.Card
		d.method = "PATCH"
		d.waiting = "find_closed"
		if j.Phase == "seal" {
			d.waiting = "find_sealed"
		}
		d.body = map[string]string{"state": "CLOSED"}
	default:
		return d, errors.New("unexpected Lithic phase")
	}
	return d, nil
}

// Persist a read-only recovery phase BEFORE every external mutation. A crash,
// timeout or failed local commit after dispatch cannot cause a second send.
func (s *server) processLithic(ctx context.Context) error {
	merchant := os.Getenv("FLOWXPAY_LITHIC_MERCHANT_ID")
	if !lithicEnabled(merchant) {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `SELECT j.intent_id FROM spend_lithic_jobs j JOIN spend_intents i ON i.id=j.intent_id
 WHERE i.merchant_id=$1 AND j.phase NOT IN ('paid','stopped','done','review') AND j.next_check<=now() ORDER BY j.next_check,j.intent_id LIMIT 1`, merchant).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = spendTenantLock(ctx, tx, merchant); err != nil {
		return err
	}
	var j lithicJob
	var valid bool
	err = tx.QueryRowContext(ctx, `SELECT j.intent_id,j.attempt_id,j.phase,j.card_token,j.purchase_token,j.return_token,q.destination,j.card_cursor,q.amount,
 g.revoked_at IS NULL AND LEAST(q.expires_at,g.expires_at)>clock_timestamp() AND a.enabled
 FROM spend_lithic_jobs j JOIN spend_intents i ON i.id=j.intent_id JOIN spend_grants g ON g.id=i.grant_id
 JOIN spend_quotes q ON q.id=i.quote_id JOIN spend_accounts a ON a.id=i.account_id
 WHERE j.intent_id=$1 AND i.merchant_id=$2 AND a.provider='lithic_sandbox' AND j.next_check<=now()
 AND j.phase NOT IN ('paid','stopped','done','review') FOR UPDATE OF j`, id, merchant).Scan(&j.ID, &j.Attempt, &j.Phase, &j.Card, &j.Purchase, &j.Return, &j.Destination, &j.Cursor, &j.Amount, &valid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !valid && (j.Phase == "issue" || j.Phase == "authorize") {
		if j.Card != "" {
			err = setLithicPhase(ctx, tx, id, "close")
		} else {
			err = j.finish(ctx, tx, "stopped", "cancelled", "authorization_or_quote_expired", "")
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, "UPDATE spend_lithic_jobs SET checks=least(checks+1,300),next_check=now()+least(checks+1,300)*interval '1 second' WHERE intent_id=$1", id); err != nil {
		return err
	}
	if strings.HasPrefix(j.Phase, "find_") {
		err = j.observe(ctx, tx)
		if err != nil && !errors.Is(err, errLithicLookup) {
			return err
		}
		return tx.Commit()
	}
	d, err := j.dispatch(ctx)
	if errors.Is(err, errLithicLookup) {
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	if err = setLithicPhase(ctx, tx, id, d.waiting); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	var receipt struct{ Token string }
	if err = lithicRequest(ctx, d.method, d.path, d.body, j.Attempt+"-"+j.Phase, &receipt); err != nil {
		return err
	}
	if d.tokenColumn != "" && lithicUUID.MatchString(receipt.Token) {
		_, err = s.db.ExecContext(ctx, "UPDATE spend_lithic_jobs SET "+d.tokenColumn+"=$3 WHERE intent_id=$1 AND phase=$2 AND "+d.tokenColumn+"=''", id, d.waiting, receipt.Token)
	}
	return err
}

// Keep external issuer latency independent of the collection and payout workers.
func (s *server) runLithicWorker(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			op, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := s.processLithic(op)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Print("Lithic sandbox workflow pending reconciliation")
			}
		}
	}
}
