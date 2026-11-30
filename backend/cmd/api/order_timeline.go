package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

type timelineCallback struct {
	ID       string     `json:"id"`
	Received time.Time  `json:"received_at"`
	Outcome  string     `json:"outcome"`
	Conflict *time.Time `json:"replay_conflict_at,omitempty"`
}
type timelineNotice struct {
	RecentAttempts json.RawMessage `json:"recent_attempts"`
	EventType      string          `json:"event_type,omitempty"`
	ID             string          `json:"id"`
	Created        time.Time       `json:"created_at"`
	State          string          `json:"state"`
	Attempts       int             `json:"attempts"`
	Delivered      *time.Time      `json:"delivered_at,omitempty"`
}
type orderTrace struct {
	SelectionReason string             `json:"selection_reason,omitempty"`
	FallbackFrom    string             `json:"fallback_from,omitempty"`
	Created         time.Time          `json:"created_at"`
	Account         string             `json:"account_id,omitempty"`
	Channel         string             `json:"channel_id,omitempty"`
	RouteChange     string             `json:"route_change_id,omitempty"`
	Reviewed        *time.Time         `json:"reviewed_at,omitempty"`
	Submitted       *time.Time         `json:"submitted_at,omitempty"`
	Paid            *time.Time         `json:"paid_at,omitempty"`
	Status          string             `json:"status"`
	Callbacks       []timelineCallback `json:"callbacks"`
	Notices         []timelineNotice   `json:"notifications"`
}

// The detail drawer reads one consistent snapshot. Never expose raw upstream
// payloads, merchant destinations, or credentials to a timeline consumer.
func (s *server) orderTimeline(w http.ResponseWriter, r *http.Request, _ [32]byte, _ platformSession) {
	id := r.PathValue("id")
	var orderQuery, parent string
	switch r.PathValue("direction") {
	case "collection":
		parent = "payment_id"
		orderQuery = `SELECT merchant_id,created_at,COALESCE(route_snapshot->>'account_id',''),
			COALESCE(route_snapshot->>'platform_channel_id',''),COALESCE(route_snapshot->>'route_change_id',''),COALESCE(route_snapshot->>'fallback_from',''),COALESCE(route_snapshot->>'selection_reason',''),
			NULL::timestamptz,NULL::timestamptz,paid_at,
			CASE WHEN status='requires_action' AND expires_at<=now() THEN 'expired' ELSE status END
			FROM payments WHERE id=$1`
	case "payout":
		parent = "payout_id"
		orderQuery = `SELECT merchant_id,created_at,account_id,'','','','',reviewed_at,submitted_at,NULL::timestamptz,status
			FROM sandbox_payouts WHERE id=$1`
	default:
		fail(w, http.StatusBadRequest, "invalid_order_direction", "Select collection or payout.")
		return
	}
	if !clientID.MatchString(id) {
		fail(w, http.StatusBadRequest, "invalid_order_id", "Supply a valid platform order ID.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		memberStorageError(w)
		return
	}
	defer tx.Rollback()
	var trace orderTrace
	var merchant string
	err = tx.QueryRowContext(ctx, orderQuery, id).Scan(&merchant, &trace.Created, &trace.Account, &trace.Channel, &trace.RouteChange, &trace.FallbackFrom, &trace.SelectionReason, &trace.Reviewed, &trace.Submitted, &trace.Paid, &trace.Status)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, http.StatusNotFound, "order_not_found", "Order not found.")
		return
	}
	if err != nil {
		memberStorageError(w)
		return
	}
	// Only the order's own events are shown. Refunds have a separate subject ID.
	filter := " WHERE merchant_id=$1 AND subject_id=$2 AND " + parent + "=$2 "
	trace.Callbacks, err = readPlatformRows(ctx, tx, `SELECT event_id,received_at,outcome,replay_conflict_at
		FROM collection_inbox`+filter+`ORDER BY received_at DESC,event_id DESC LIMIT 20`, func(rows *sql.Rows, c *timelineCallback) error {
		return rows.Scan(&c.ID, &c.Received, &c.Outcome, &c.Conflict)
	}, merchant, id)
	if err != nil {
		memberStorageError(w)
		return
	}
	trace.Notices, err = readPlatformRows(ctx, tx, `SELECT id,created_at,state,attempts,delivered_at,payload,`+recentWebhookAttempts+`
		FROM collection_outbox o`+filter+`ORDER BY created_at DESC,id DESC LIMIT 20`, func(rows *sql.Rows, n *timelineNotice) error {
		var payload []byte
		if err := rows.Scan(&n.ID, &n.Created, &n.State, &n.Attempts, &n.Delivered, &payload, &n.RecentAttempts); err != nil {
			return err
		}
		var event businessEvent
		if json.Unmarshal(payload, &event) == nil {
			n.EventType = event.Type
		}
		return nil
	}, merchant, id)
	if err != nil {
		memberStorageError(w)
		return
	}
	respond(w, http.StatusOK, trace)
}
