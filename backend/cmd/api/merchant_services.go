package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

type serviceGrant struct {
	Member      string `json:"member_id"`
	Payouts     bool   `json:"payouts"`
	Settlements bool   `json:"settlements"`
	Webhooks    bool   `json:"webhooks"`
}

func (s *server) registerMerchantServices(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/service/payouts", s.service("payouts", listPayouts))
	mux.HandleFunc("GET /v1/service/payouts/{id}", s.service("payouts", getPayout))
	mux.HandleFunc("POST /v1/service/payouts", s.service("payouts", createPayout))
	mux.HandleFunc("GET /v1/service/settlements", s.service("settlements", serviceSettlements))
	mux.HandleFunc("POST /v1/service/settlements", s.service("settlements", serviceSettlements))
	mux.HandleFunc("GET /v1/service/webhooks", s.service("webhooks", listServiceWebhooks))
	mux.HandleFunc("POST /v1/service/webhooks/{id}/replay", s.service("webhooks", s.replayServiceWebhook))
}

func (s *server) service(scope string, next memberHandler) http.HandlerFunc {
	run := func(w http.ResponseWriter, r *http.Request, merchant sandboxMerchant) {
		digest, ok := authTokenDigest(strings.TrimPrefix(singleRequestHeader(r, "Authorization"), "Bearer "), apiKeyPrefix)
		if !ok && scopeOf(r).ID == "" {
			fail(w, 403, "service_scope_required", "A scoped platform-issued API key is required.")
			return
		}
		tx, err := s.db.BeginTx(r.Context(), nil)
		if err != nil {
			memberStorageError(w)
			return
		}
		defer tx.Rollback()
		var m member
		var key string
		if scoped := scopeOf(r); scoped.ID != "" {
			err = lockSelfScope(r, tx, merchant.ID)
			if err == nil {
				err = tx.QueryRowContext(r.Context(), "SELECT id,merchant_id FROM merchant_members WHERE merchant_id=$1 AND id=$2 AND role='operator' AND disabled_at IS NULL FOR SHARE", merchant.ID, scoped.Operator).Scan(&m.ID, &m.MerchantID)
			}
			key = scoped.ID
		} else {
			err = tx.QueryRowContext(r.Context(), `SELECT m.id,m.merchant_id,k.id FROM merchant_service_grants g
			JOIN merchant_api_keys k ON (k.merchant_id,k.id)=(g.merchant_id,g.key_id)
			JOIN merchant_members m ON (m.merchant_id,m.id)=(g.merchant_id,g.member_id)
			WHERE k.key_hash=$1 AND k.merchant_id=$2 AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at>clock_timestamp()) AND m.disabled_at IS NULL AND m.role='operator'
			AND CASE $3::text WHEN 'payouts' THEN g.payouts WHEN 'settlements' THEN g.settlements WHEN 'webhooks' THEN g.webhooks ELSE false END
			FOR SHARE OF k,g,m`, digest[:], merchant.ID, scope).Scan(&m.ID, &m.MerchantID, &key)
		}
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 403, "service_scope_required", "The key has no active permission for this service.")
			return
		}
		if err != nil {
			memberStorageError(w)
			return
		}
		status, body, err := next(w, r, tx, m)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "not_found", "Resource not found.")
			return
		}
		if err == nil && status == 0 {
			return
		}
		if err == nil && r.Method == "POST" {
			err = platformAudit(r, tx, key, "service."+scope, merchant.ID, singleRequestHeader(r, "Idempotency-Key"), map[string]string{"member_id": m.ID, "path": r.URL.Path})
		}
		if err != nil || tx.Commit() != nil {
			memberStorageError(w)
			return
		}
		if r.Method == "POST" && scope == "payouts" {
			if p, ok := body.(payout); ok {
				w.Header().Set("Location", "/v1/service/payouts/"+p.ID)
			}
		}
		respond(w, status, body)
	}
	return s.authorize(func(w http.ResponseWriter, r *http.Request, m sandboxMerchant) {
		if r.Method == "POST" {
			s.requireSignedWrite(run)(w, r, m)
			return
		}
		run(w, r, m)
	})
}

func serviceSettlements(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	return sandboxRequests(w, r, tx, m.ID, m.MerchantID, true, true)
}

func listServiceWebhooks(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	var data json.RawMessage
	err := tx.QueryRowContext(r.Context(), `SELECT coalesce(json_agg(x ORDER BY created_at DESC,id DESC),'[]') FROM
		(SELECT id,subject_id,payment_id,payout_id,created_at,delivered_at,state,attempts,
         `+recentWebhookAttempts+` AS recent_attempts
         FROM collection_outbox o WHERE merchant_id=$1 AND ($2='' OR id=$2) AND ($3='' OR state=$3) AND ($4='' OR subject_id=$4 OR payment_id=$4 OR payout_id=$4)
		 ORDER BY created_at DESC,id DESC LIMIT 100)x`, m.MerchantID, r.URL.Query().Get("id"), r.URL.Query().Get("state"), r.URL.Query().Get("order_id")).Scan(&data)
	return 200, data, err
}
func (s *server) replayServiceWebhook(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	key, ok := payoutRequestKey(w, r)
	if !ok {
		return 0, nil, nil
	}
	id := r.PathValue("id")
	ctx := r.Context()
	var state, destination string
	err := tx.QueryRowContext(ctx, "SELECT state,destination FROM collection_outbox WHERE merchant_id=$1 AND id=$2 FOR UPDATE", m.MerchantID, id).Scan(&state, &destination)
	if err != nil {
		return 0, nil, err
	}
	var original string
	err = tx.QueryRowContext(ctx, `INSERT INTO merchant_webhook_replays(merchant_id,request_key,event_id) VALUES($1,$2,$3)
		ON CONFLICT(merchant_id,request_key) DO NOTHING RETURNING event_id`, m.MerchantID, key, id).Scan(&original)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, "SELECT event_id FROM merchant_webhook_replays WHERE merchant_id=$1 AND request_key=$2", m.MerchantID, key).Scan(&original)
		if err != nil {
			return 0, nil, err
		}
		if original != id {
			return inventoryKeyConflict(w)
		}
		return 200, map[string]string{"event_id": id, "state": state}, nil
	}
	if err != nil {
		return 0, nil, err
	}
	configured := s.events.destinations[m.MerchantID]
	if (state != "failed" && state != "unconfigured") || configured == "" || !localWebhookURL(configured) || len(s.events.webhookRoot) == 0 || (destination != "" && destination != configured) {
		return routeConflict(w, "replay_unavailable", "Verify the failed event and its original sandbox endpoint before replay.")
	}
	_, err = tx.ExecContext(ctx, "UPDATE collection_outbox SET state='pending',destination=$2,next_attempt_at=now(),retry_start=attempts WHERE id=$1", id, configured)
	return 202, map[string]string{"event_id": id, "state": "pending"}, err
}

// Resolve the caller's opt-in grants independently of a channel's payment methods.
func (s *server) servicePermissions(r *http.Request, merchant string) (map[string]bool, error) {
	permissions := map[string]bool{"payouts": false, "settlements": false, "webhooks": false}
	digest, ok := authTokenDigest(strings.TrimPrefix(singleRequestHeader(r, "Authorization"), "Bearer "), apiKeyPrefix)
	if !ok {
		return permissions, nil
	}
	var g serviceGrant
	err := s.db.QueryRowContext(r.Context(), `SELECT g.payouts,g.settlements,g.webhooks FROM merchant_service_grants g
		JOIN merchant_api_keys k ON (k.merchant_id,k.id)=(g.merchant_id,g.key_id)
		JOIN merchant_members m ON (m.merchant_id,m.id)=(g.merchant_id,g.member_id)
		WHERE k.merchant_id=$1 AND k.key_hash=$2 AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at>clock_timestamp()) AND m.disabled_at IS NULL AND m.role='operator'`, merchant, digest[:]).Scan(&g.Payouts, &g.Settlements, &g.Webhooks)
	if errors.Is(err, sql.ErrNoRows) {
		return permissions, nil
	}
	permissions["payouts"], permissions["settlements"], permissions["webhooks"] = g.Payouts, g.Settlements, g.Webhooks
	return permissions, err
}
