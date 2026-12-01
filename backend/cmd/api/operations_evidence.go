package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func journalSource(ctx context.Context, tx *sql.Tx, kind, reference string) error {
	_, err := tx.ExecContext(ctx, "SELECT set_config('flowx.reason',$1,true),set_config('flowx.reference',$2,true)", kind, reference)
	return err
}

func (s *server) registerEvidence(mux *http.ServeMux) {
	mux.HandleFunc("GET /sandbox/workspace/api-keys/insights", s.authorizeMember(manageAPIKeys, listInsightKeys))
	mux.HandleFunc("POST /sandbox/workspace/api-keys/insights", s.authorizeMember(manageAPIKeys, issueInsightKey))
	mux.HandleFunc("POST /sandbox/workspace/api-keys/insights/{id}/revoke", s.authorizeMember(manageAPIKeys, revokeInsightKey))
	mux.HandleFunc("GET /sandbox/ops/merchants/{merchant}/balance-journal", s.platformOperation(false, true, balanceJournal))
	mux.HandleFunc("GET /sandbox/ops/merchants/{merchant}/recovery", s.platformOperation(false, true, recoveryQueue))
	mux.HandleFunc("POST /sandbox/ops/merchants/{merchant}/recovery/{direction}/{id}", s.platformOperation(true, true, recordRecovery))
	mux.HandleFunc("GET /v1/insights/balances", s.insight(balanceJournal))
	mux.HandleFunc("GET /v1/insights/recovery", s.insight(recoveryQueue))
	mux.HandleFunc("GET /v1/insights/webhooks", s.insight(insightWebhooks))
}

func evidenceJSON(r *http.Request, tx *sql.Tx, query string, args ...any) (int, any, error) {
	var value json.RawMessage
	err := tx.QueryRowContext(r.Context(), query, args...).Scan(&value)
	return http.StatusOK, value, err
}

func listInsightKeys(_ http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	return evidenceJSON(r, tx, `SELECT coalesce(json_agg(k ORDER BY created_at DESC),'[]') FROM
 (SELECT id,label,created_at,created_by,revoked_at,last_used_at FROM sandbox_insight_keys WHERE merchant_id=$1) k`, m.MerchantID)
}
func issueInsightKey(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	var body struct {
		Label string `json:"label"`
	}
	if !parseJSON(w, r, &body) {
		return 0, nil, nil
	}
	label := strings.TrimSpace(body.Label)
	if !validPlatformLabel(label) {
		return settlementError(w, 400, "invalid_label", "Provide a key label.")
	}
	secret, digest := newAuthToken("fxi_")
	var id string
	err := tx.QueryRowContext(r.Context(), `INSERT INTO sandbox_insight_keys(merchant_id,label,created_by,key_hash)
 VALUES($1,$2,$3,$4) RETURNING id`, m.MerchantID, label, m.ID, digest[:]).Scan(&id)
	w.Header().Set("Cache-Control", "no-store")
	return 201, map[string]string{"id": id, "secret": secret}, err
}
func revokeInsightKey(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	id := r.PathValue("id")
	if !srID.MatchString(id) {
		return settlementError(w, 400, "invalid_key_id", "Invalid key ID.")
	}
	var retired time.Time
	err := tx.QueryRowContext(r.Context(), `UPDATE sandbox_insight_keys SET revoked_at=coalesce(revoked_at,now()),revoked_by=coalesce(revoked_by,$3)
 WHERE merchant_id=$1 AND id=$2 RETURNING revoked_at`, m.MerchantID, id, m.ID).Scan(&retired)
	return 200, map[string]any{"id": id, "revoked_at": retired}, err
}
func (s *server) insight(next platformHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		secret, ok := strings.CutPrefix(singleRequestHeader(r, "Authorization"), "Bearer ")
		digest, valid := authTokenDigest(secret, "fxi_")
		if !ok || !valid {
			fail(w, 401, "insight_key_required", "A read-only insight key is required.")
			return
		}
		tx, err := s.db.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		if err != nil {
			memberStorageError(w)
			return
		}
		defer tx.Rollback()
		var merchant, keyID string
		var lastUsed *time.Time
		err = tx.QueryRowContext(r.Context(), `SELECT k.merchant_id,k.id,k.last_used_at FROM sandbox_insight_keys k JOIN merchant_members m
  ON (m.merchant_id,m.id)=(k.merchant_id,k.created_by) JOIN merchants org ON org.id=k.merchant_id WHERE org.business_profile<>'agent' AND k.key_hash=$1 AND k.revoked_at IS NULL AND m.disabled_at IS NULL AND m.role='admin'`, digest[:]).Scan(&merchant, &keyID, &lastUsed)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 401, "inactive_insight_key", "Inactive insight key.")
			return
		}
		if err != nil {
			memberStorageError(w)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		status, data, err := next(w, r, tx, "", merchant)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "not_found", "Resource not found.")
			return
		}
		if err != nil {
			memberStorageError(w)
			return
		}
		if status != 0 {
			if err := tx.Commit(); err != nil {
				memberStorageError(w)
				return
			}
			if lastUsed == nil || time.Since(*lastUsed) >= time.Minute {
				_, err = s.db.ExecContext(r.Context(), `UPDATE sandbox_insight_keys SET last_used_at=clock_timestamp() WHERE id=$1 AND revoked_at IS NULL AND (last_used_at IS NULL OR last_used_at<now()-interval '1 minute')`, keyID)
				if err != nil {
					memberStorageError(w)
					return
				}
			}
			respond(w, status, data)
		}
	}
}
func insightWebhooks(w http.ResponseWriter, r *http.Request, tx *sql.Tx, _ string, merchant string) (int, any, error) {
	return listServiceWebhooks(w, r, tx, member{MerchantID: merchant})
}

// The summary covers all rows; the cursor only pages through supporting evidence.
func balanceJournal(w http.ResponseWriter, r *http.Request, tx *sql.Tx, _, merchant string) (int, any, error) {
	q := r.URL.Query()
	account, currency, day := q.Get("account"), q.Get("currency"), q.Get("day")
	if account == "" && currency == "" {
		return evidenceJSON(r, tx, `SELECT coalesce(json_agg(a ORDER BY account_id,currency),'[]') FROM
   (SELECT DISTINCT account_id,currency FROM sandbox_balance_journal WHERE merchant_id=$1)a`, merchant)
	}
	if !clientID.MatchString(account) || len(currency) != 3 || (q.Has("reference") && !clientID.MatchString(q.Get("reference"))) {
		return settlementError(w, 400, "invalid_account", "Select an account and currency.")
	}
	var start, end any
	if day != "" {
		t, err := time.Parse(time.DateOnly, day)
		if err != nil {
			return settlementError(w, 400, "invalid_day", "Use a UTC date.")
		}
		start = t
		end = t.AddDate(0, 0, 1)
	}
	after := int64(0)
	if q.Has("after") {
		v, err := strconv.ParseInt(q.Get("after"), 10, 64)
		if err != nil || v < 0 {
			return settlementError(w, 400, "invalid_cursor", "Invalid journal cursor.")
		}
		after = v
	}
	return evidenceJSON(r, tx, `WITH j AS (SELECT * FROM sandbox_balance_journal WHERE merchant_id=$1 AND account_id=$2 AND currency=$3),
 totals AS (SELECT min(recorded_at) AS coverage_start,
 ARRAY[coalesce(sum(available_delta) FILTER(WHERE recorded_at<$4 OR (kind IN ('pool_opening','settlement_opening') AND ($5::timestamptz IS NULL OR recorded_at<$5))),0)::text,coalesce(sum(reserved_delta) FILTER(WHERE recorded_at<$4 OR (kind IN ('pool_opening','settlement_opening') AND ($5::timestamptz IS NULL OR recorded_at<$5))),0)::text,coalesce(sum(settlement_held_delta) FILTER(WHERE recorded_at<$4 OR (kind IN ('pool_opening','settlement_opening') AND ($5::timestamptz IS NULL OR recorded_at<$5))),0)::text] AS opening,
 ARRAY[coalesce(sum(available_delta),0)::text,coalesce(sum(reserved_delta),0)::text,coalesce(sum(settlement_held_delta),0)::text] AS current FROM j HAVING count(*)>0),
 scoped AS (SELECT * FROM j WHERE ($4::timestamptz IS NULL OR recorded_at >= $4) AND ($5::timestamptz IS NULL OR recorded_at < $5)),
 delta AS (SELECT ARRAY[coalesce(sum(available_delta),0)::text,coalesce(sum(reserved_delta),0)::text,coalesce(sum(settlement_held_delta),0)::text] AS movement FROM scoped WHERE kind NOT IN ('pool_opening','settlement_opening')),
 supporting AS (SELECT * FROM scoped WHERE $7='' OR reference=$7),
 page AS (SELECT seq,seq::text AS cursor,kind,reference,recorded_at,available_delta::text,reserved_delta::text,settlement_held_delta::text FROM supporting WHERE seq>$6 ORDER BY seq LIMIT 100),
 live AS (SELECT p.account_id IS NOT NULL AS has_pool,ARRAY[coalesce(p.available_minor,0)::text,coalesce(p.reserved_minor,0)::text,
 (SELECT coalesce(sum(source_minor),0)::text FROM sandbox_settlement_requests WHERE merchant_id=$1 AND account_id=$2 AND currency=$3 AND phase NOT IN ('confirmed','cancelled'))] AS balance
 FROM (SELECT 1) anchor LEFT JOIN sandbox_payout_accounts p ON (p.merchant_id,p.account_id,p.currency)=($1,$2,$3))
 SELECT json_build_object('account_id',$2,'currency',$3,'balance_fields',ARRAY['available_minor','payout_reserved_minor','settlement_held_minor'],'coverage_start',coverage_start,'coverage',CASE WHEN $4::timestamptz IS NULL THEN 'since_opening' WHEN $5<=coverage_start THEN 'before_coverage' WHEN $4<coverage_start THEN 'from_opening' WHEN $4>now() THEN 'future' WHEN $5>now() THEN 'through_now' ELSE 'full_day' END,'opening',CASE WHEN $5<=coverage_start OR $4>now() THEN NULL ELSE opening END,'movement',CASE WHEN $5<=coverage_start OR $4>now() THEN NULL ELSE movement END,
 'closing',CASE WHEN $5<=coverage_start OR $4>now() THEN NULL ELSE ARRAY[(opening[1]::numeric+movement[1]::numeric)::text,(opening[2]::numeric+movement[2]::numeric)::text,(opening[3]::numeric+movement[3]::numeric)::text] END,
 'live',balance,'has_payout_pool',has_pool,'matches_live',current=balance,
 'entries',(SELECT coalesce(json_agg(to_jsonb(page)-'seq' ORDER BY seq),'[]') FROM page),
 'next_cursor',(SELECT max(seq)::text FROM page HAVING EXISTS(SELECT FROM supporting WHERE seq>(SELECT max(seq) FROM page))))
 FROM totals,delta,live`, merchant, account, currency, start, end, after, q.Get("reference"))
}

func recoveryQueue(w http.ResponseWriter, r *http.Request, tx *sql.Tx, actor, merchant string) (int, any, error) {
	q := r.URL.Query()
	subject, mode, after := q.Get("id"), q.Get("mode"), q.Get("after")
	if (subject != "" && !clientID.MatchString(subject)) || (mode != "" && mode != "manual" && mode != "automatic") {
		return settlementError(w, 400, "invalid_recovery_filter", "Invalid recovery filter.")
	}
	return evidenceJSON(r, tx, `WITH selected AS (
 SELECT o.*, CASE WHEN status<>'pending_confirmation' THEN 'resolved' WHEN next_check_at IS NULL THEN 'manual' ELSE 'automatic' END AS mode,
 CASE WHEN status='pending_confirmation' AND next_check_at IS NULL THEN coalesce(check_stop_reason,CASE WHEN direction='collection' AND last_check_at IS NULL AND check_attempts >= $4 THEN 'historical_stop' WHEN check_attempts >= $4 THEN 'checks_exhausted' ELSE 'unscheduled' END) END AS reason
 FROM sandbox_recovery_orders o WHERE merchant_id=$1 AND (($2='' AND status='pending_confirmation') OR (subject_id=$2 OR order_id=$2)) ),
 filtered AS (SELECT * FROM selected WHERE ($3='' OR mode=$3) AND direction||'/'||subject_id>$5 ORDER BY direction,subject_id LIMIT 101),
 page AS (SELECT f.*, CASE WHEN claim.action='claim' THEN claim.actor END AS owner,
 CASE WHEN $6::boolean THEN (SELECT coalesce(json_agg(h ORDER BY id DESC),'[]') FROM
 (SELECT id::text AS revision,id,actor,action,note,recorded_at FROM sandbox_recovery_logs WHERE merchant_id=$1 AND direction=f.direction AND subject_id=f.subject_id ORDER BY id DESC LIMIT 20) h) END AS history
 FROM (SELECT * FROM filtered ORDER BY direction,subject_id LIMIT 100) f LEFT JOIN LATERAL
 (SELECT action,actor FROM sandbox_recovery_logs WHERE merchant_id=$1 AND direction=f.direction AND subject_id=f.subject_id AND action IN ('claim','release') ORDER BY id DESC LIMIT 1) claim ON true)
 SELECT json_build_object('items',coalesce(json_agg(to_jsonb(page)-'check_stop_reason'-'merchant_id' ORDER BY direction,subject_id),'[]'),
 'next_cursor',CASE WHEN (SELECT count(*) FROM filtered)>100 THEN max(direction||'/'||subject_id) END) FROM page`, merchant, subject, mode, maxChannelChecks, after, actor != "")
}

func recordRecovery(w http.ResponseWriter, r *http.Request, tx *sql.Tx, actor, merchant string) (int, any, error) {
	direction, id := r.PathValue("direction"), r.PathValue("id")
	tables := map[string]string{"collection": "payments", "payout": "sandbox_payouts", "refund": "sandbox_refunds"}
	table, ok := tables[direction]
	var body struct {
		Action string `json:"action"`
		Note   string `json:"note"`
		Key    string `json:"request_id"`
	}
	if !parseJSON(w, r, &body) {
		return 0, nil, nil
	}
	body.Note = strings.TrimSpace(body.Note)
	if !ok || !clientID.MatchString(id) || !srID.MatchString(body.Key) || len([]rune(body.Note)) > 300 || (body.Action != "claim" && body.Action != "release" && body.Action != "note") || (body.Action == "note" && body.Note == "") {
		return settlementError(w, 400, "invalid_recovery_action", "Provide a claim, release or note and a request UUID.")
	}
	var manual bool
	err := tx.QueryRowContext(r.Context(), "SELECT status='pending_confirmation' AND next_check_at IS NULL FROM "+table+" WHERE merchant_id=$1 AND id=$2 FOR UPDATE", merchant, id).Scan(&manual)
	if err != nil {
		return 0, nil, err
	}
	if _, err = tx.ExecContext(r.Context(), "SELECT pg_advisory_xact_lock(hashtextextended($1,91))", merchant+"/"+body.Key); err != nil {
		return 0, nil, err
	}
	var same bool
	err = tx.QueryRowContext(r.Context(), `SELECT (direction,subject_id,actor,action,note)=($3,$4,$5,$6,$7) FROM sandbox_recovery_logs WHERE merchant_id=$1 AND request_id=$2`, merchant, body.Key, direction, id, actor, body.Action, body.Note).Scan(&same)
	if err == nil {
		if !same {
			return inventoryKeyConflict(w)
		}
		return 200, map[string]string{"request_id": body.Key}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, nil, err
	}
	if !manual {
		return settlementError(w, 409, "not_manual", "This order is no longer awaiting manual follow-up.")
	}
	var owner string
	err = tx.QueryRowContext(r.Context(), `SELECT CASE WHEN action='claim' THEN actor ELSE '' END FROM sandbox_recovery_logs WHERE merchant_id=$1 AND direction=$2 AND subject_id=$3 AND action IN ('claim','release') ORDER BY id DESC LIMIT 1`, merchant, direction, id).Scan(&owner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, nil, err
	}
	if (body.Action == "claim" && owner != "") || (body.Action != "claim" && owner != actor) {
		return settlementError(w, 409, "ownership_changed", "Reload the current owner.")
	}
	_, err = tx.ExecContext(r.Context(), `INSERT INTO sandbox_recovery_logs(merchant_id,direction,subject_id,actor,action,note,request_id) VALUES($1,$2,$3,$4,$5,$6,$7)`, merchant, direction, id, actor, body.Action, body.Note, body.Key)
	return 201, map[string]string{"request_id": body.Key}, err
}
