package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strings"
)

func (s *server) registerProductRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /sandbox/workspace/agent-pay/applications", s.authorizeMember(manageAPIKeys, createSpendApp))
	m.HandleFunc("POST /sandbox/workspace/agent-pay/applications/{id}/disable", s.authorizeMember(manageAPIKeys, disableSpendApp))
	m.HandleFunc("GET /v1/agent-pay/authorizations", s.productAccess("app", listUserConsents))
	m.HandleFunc("POST /v1/agent-pay/authorizations", s.productAccess("app", startConsent))
	m.HandleFunc("POST /v1/agent-pay/authorizations/{id}/revoke", s.productAccess("app", revokeUserConsent))
	m.HandleFunc("GET /v1/agent-pay/consent", s.productAccess("browser", viewConsent))
	m.HandleFunc("POST /v1/agent-pay/consent", s.productAccess("browser", decideConsent))
	m.HandleFunc("POST /v1/agent-pay/authorizations/{id}/exchange", s.productAccess("agent", exchangeConsent))
}
func createSpendApp(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	var in struct {
		Name     string   `json:"name"`
		Accounts []string `json:"accounts"`
		Payee    string   `json:"payee"`
		PerOrder int64    `json:"per_order"`
		Monthly  int64    `json:"monthly"`
	}
	if !parseJSON(w, r, &in) {
		return 0, nil, nil
	}
	if !validPlatformLabel(in.Name) || in.PerOrder <= 0 || in.Monthly < in.PerOrder || in.Monthly > 1000000000 || len(in.Accounts) == 0 || len(in.Accounts) > len(providersForMerchant(m.MerchantID)) {
		return spendError(w, 400, "invalid_application", "Select a name, funding accounts and valid per-user limits in USD cents.")
	}
	ctx := r.Context()
	offers, err := availableSpendOffers(ctx, tx, m.MerchantID)
	if err != nil {
		return 0, nil, err
	}
	if !slices.ContainsFunc(offers, func(o spendOffer) bool { return o.Payee == in.Payee }) {
		return spendError(w, 400, "invalid_payee", "Select an available payee.")
	}
	var count int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM spend_accounts WHERE merchant_id=$1 AND enabled AND id=ANY($2)", m.MerchantID, in.Accounts).Scan(&count); err != nil {
		return 0, nil, err
	}
	if count != len(in.Accounts) {
		return spendError(w, 400, "invalid_accounts", "Select distinct active accounts in this merchant.")
	}
	secret, digest := newAuthToken("fxapp_")
	id := newResourceID("app_")
	err = tx.QueryRowContext(ctx, `INSERT INTO spend_apps(id,merchant_id,name,accounts,payee,per_order,monthly,secret_hash,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(merchant_id,name) DO NOTHING RETURNING id`, id, m.MerchantID, in.Name, in.Accounts, in.Payee, in.PerOrder, in.Monthly, digest[:], m.ID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return spendError(w, 409, "application_exists", "An application already has this name.")
	}
	return 201, map[string]string{"id": id, "secret": secret}, err
}
func disableSpendApp(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	ctx := r.Context()
	if err := spendTenantLock(ctx, tx, m.MerchantID); err != nil {
		return 0, nil, err
	}
	var id string
	err := tx.QueryRowContext(ctx, "UPDATE spend_apps SET disabled_at=COALESCE(disabled_at,now()) WHERE merchant_id=$1 AND id=$2 RETURNING id", m.MerchantID, r.PathValue("id")).Scan(&id)
	if err != nil {
		return 0, nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE spend_grants SET revoked_at=COALESCE(revoked_at,now()) WHERE id IN(SELECT grant_id FROM spend_consents WHERE app_id=$1)`, id)
	return 200, map[string]string{"id": id}, err
}

type productIdentity struct{ merchant, app, consent, credential string }
type productHandler func(http.ResponseWriter, *http.Request, *sql.Tx, productIdentity) (int, any, error)

// Look up the tenant, then recheck the credential under the same lock as spend submission and revocation.
func (s *server) productAccess(kind string, next productHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		secret, ok := strings.CutPrefix(singleRequestHeader(r, "Authorization"), "Bearer ")
		var query string
		var args []any
		switch kind {
		case "app", "browser":
			prefix := "fxapp_"
			if kind == "browser" {
				prefix = "fxconsent_"
			}
			digest, valid := authTokenDigest(secret, prefix)
			ok = ok && valid
			args = []any{digest[:]}
			if kind == "app" {
				query = `SELECT a.merchant_id,a.id,'' FROM spend_apps a JOIN merchants m ON m.id=a.merchant_id WHERE a.secret_hash=$1 AND a.disabled_at IS NULL AND m.business_profile<>'payments'`
			} else {
				query = `SELECT a.merchant_id,a.id,c.id FROM spend_consents c JOIN spend_apps a ON a.id=c.app_id JOIN merchants m ON m.id=a.merchant_id WHERE c.browser_hash=$1 AND c.expires_at>clock_timestamp() AND a.disabled_at IS NULL AND m.business_profile<>'payments'`
			}
		case "agent":
			raw, err := hex.DecodeString(secret)
			ok = ok && err == nil && len(raw) == 32 && len(secret) == 64
			digest := sha256.Sum256([]byte(secret))
			args = []any{r.PathValue("id"), digest[:]}
			query = `SELECT a.merchant_id,a.id,c.id FROM spend_consents c JOIN spend_apps a ON a.id=c.app_id JOIN merchants m ON m.id=a.merchant_id WHERE c.id=$1 AND c.verifier_hash=$2 AND c.expires_at>clock_timestamp() AND a.disabled_at IS NULL AND m.business_profile<>'payments'`
		}
		if !ok {
			fail(w, 401, "invalid_credential", "Supply a valid credential for this operation.")
			return
		}
		ctx := r.Context()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			memberStorageError(w)
			return
		}
		defer tx.Rollback()
		p := productIdentity{credential: secret}
		lookup := func() error { return tx.QueryRowContext(ctx, query, args...).Scan(&p.merchant, &p.app, &p.consent) }
		billingRead := kind == "app" && r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/agent-pay/billing")
		if billingRead {
			query += " FOR SHARE OF a"
		}
		err = lookup()
		if err == nil && !billingRead {
			err = spendTenantLock(ctx, tx, p.merchant)
			if err == nil {
				err = lookup()
			}
		}
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 401, "invalid_credential", "Invalid, disabled or expired credential.")
			return
		}
		if err != nil {
			memberStorageError(w)
			return
		}
		status, body, err := next(w, r, tx, p)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "not_found", "No matching authorization.")
			return
		}
		if err != nil {
			memberStorageError(w)
			return
		}
		if status == 0 {
			return
		}
		if err = tx.Commit(); err != nil {
			memberStorageError(w)
			return
		}
		if file, ok := body.(settlementCSV); ok {
			file.write(w)
			return
		}
		respond(w, status, body)
	}
}

func scopedSecret(prefix, key, id string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(prefix + id))
	return prefix + hex.EncodeToString(mac.Sum(nil))
}
func startConsent(w http.ResponseWriter, r *http.Request, tx *sql.Tx, p productIdentity) (int, any, error) {
	var in struct {
		User      string `json:"user_ref"`
		Agent     string `json:"agent_name"`
		Challenge string `json:"code_challenge"`
		PerOrder  int64  `json:"per_order"`
		Monthly   int64  `json:"monthly"`
	}
	if !parseJSON(w, r, &in) {
		return 0, nil, nil
	}
	key := singleRequestHeader(r, "Idempotency-Key")
	challenge, err := base64.RawURLEncoding.Strict().DecodeString(in.Challenge)
	if err != nil || len(challenge) != 32 || !clientID.MatchString(in.User) || !clientID.MatchString(key) || !validPlatformLabel(in.Agent) || in.PerOrder <= 0 || in.Monthly < in.PerOrder {
		return spendError(w, 400, "invalid_request", "Supply the signed-in user reference, Agent name, S256 challenge, limits and an idempotency key.")
	}
	ctx := r.Context()
	id := newResourceID("consent_")
	browser := scopedSecret("fxconsent_", p.credential, id)
	digest := sha256.Sum256([]byte(browser))
	var per, monthly int64
	if err = tx.QueryRowContext(ctx, "SELECT per_order,monthly FROM spend_apps WHERE id=$1", p.app).Scan(&per, &monthly); err != nil {
		return 0, nil, err
	}
	if in.PerOrder > per || in.Monthly > monthly {
		return spendError(w, 403, "limits_exceeded", "Requested limits exceed the application policy.")
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO spend_consents(id,merchant_id,app_id,user_ref,agent_name,request_key,verifier_hash,browser_hash,per_order,monthly,expires_at,grant_expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now()+interval '10 minutes',now()+interval '30 days')
 ON CONFLICT(app_id,request_key) DO UPDATE SET request_key=excluded.request_key
 WHERE (spend_consents.user_ref,spend_consents.agent_name,spend_consents.verifier_hash,spend_consents.per_order,spend_consents.monthly)=(excluded.user_ref,excluded.agent_name,excluded.verifier_hash,excluded.per_order,excluded.monthly) RETURNING id`, id, p.merchant, p.app, in.User, in.Agent, key, challenge, digest[:], in.PerOrder, in.Monthly).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return spendError(w, 409, "idempotency_conflict", "Resume the original authorization request.")
	}
	return 200, map[string]string{"id": id, "approval_path": "/agent-consent#" + scopedSecret("fxconsent_", p.credential, id)}, err
}
func viewConsent(_ http.ResponseWriter, r *http.Request, tx *sql.Tx, p productIdentity) (int, any, error) {
	data, err := spendJSON(r.Context(), tx, `SELECT to_jsonb(v) FROM (SELECT c.id,a.name AS application,c.user_ref,c.agent_name,a.payee,a.accounts,c.per_order,c.monthly,c.decision,c.grant_expires_at,c.expires_at FROM spend_consents c JOIN spend_apps a ON a.id=c.app_id WHERE c.id=$1)v`, p.consent)
	return 200, data, err
}
func decideConsent(w http.ResponseWriter, r *http.Request, tx *sql.Tx, p productIdentity) (int, any, error) {
	var in struct {
		Decision string `json:"decision"`
	}
	if !parseJSON(w, r, &in) {
		return 0, nil, nil
	}
	if in.Decision != "approved" && in.Decision != "denied" {
		return spendError(w, 400, "invalid_decision", "Approve or deny the request.")
	}
	var decision string
	err := tx.QueryRowContext(r.Context(), "UPDATE spend_consents SET decision=$2 WHERE id=$1 AND decision IN ('pending',$2) RETURNING decision", p.consent, in.Decision).Scan(&decision)
	if errors.Is(err, sql.ErrNoRows) {
		return spendError(w, 409, "already_decided", "The original decision has already been recorded.")
	}
	return 200, map[string]string{"decision": decision}, err
}
func exchangeConsent(w http.ResponseWriter, r *http.Request, tx *sql.Tx, p productIdentity) (int, any, error) {
	ctx := r.Context()
	var decision, grant string
	err := tx.QueryRowContext(ctx, "SELECT decision,COALESCE(grant_id,'') FROM spend_consents WHERE id=$1", p.consent).Scan(&decision, &grant)
	if err != nil {
		return 0, nil, err
	}
	if decision == "pending" {
		return spendError(w, 409, "authorization_pending", "Wait for the user's decision.")
	}
	if decision != "approved" {
		return spendError(w, 403, "authorization_denied", "The authorization is unavailable.")
	}
	secret := scopedSecret("fxg_", p.credential, p.consent)
	digest := sha256.Sum256([]byte(secret))
	if grant == "" {
		grant = newResourceID("grant_")
		_, err = tx.ExecContext(ctx, `INSERT INTO spend_grants(id,merchant_id,label,key_hash,accounts,payees,per_order,monthly,approval_above,can_pay,expires_at,created_by,issue_key)
 SELECT $2,c.merchant_id,c.agent_name,$3,a.accounts,ARRAY[a.payee],c.per_order,c.monthly,c.per_order,true,c.grant_expires_at,a.created_by,'consent/'||c.id FROM spend_consents c JOIN spend_apps a ON a.id=c.app_id WHERE c.id=$1`, p.consent, grant, digest[:])
		if err != nil {
			return 0, nil, err
		}
		_, err = tx.ExecContext(ctx, "UPDATE spend_consents SET grant_id=$2 WHERE id=$1", p.consent, grant)
		if err != nil {
			return 0, nil, err
		}
	} else {
		var active bool
		err = tx.QueryRowContext(ctx, "SELECT revoked_at IS NULL AND expires_at>now() FROM spend_grants WHERE id=$1", grant).Scan(&active)
		if err != nil {
			return 0, nil, err
		}
		if !active {
			return spendError(w, 403, "authorization_revoked", "The grant is inactive.")
		}
	}
	return 200, map[string]string{"grant_id": grant, "secret": secret}, nil
}
func revokeUserConsent(w http.ResponseWriter, r *http.Request, tx *sql.Tx, p productIdentity) (int, any, error) {
	var in struct {
		User string `json:"user_ref"`
	}
	if !parseJSON(w, r, &in) {
		return 0, nil, nil
	}
	var grant string
	ctx := r.Context()
	err := tx.QueryRowContext(ctx, "UPDATE spend_consents SET decision='revoked' WHERE app_id=$1 AND user_ref=$2 AND id=$3 RETURNING COALESCE(grant_id,'')", p.app, in.User, r.PathValue("id")).Scan(&grant)
	if err != nil {
		return 0, nil, err
	}
	if grant != "" {
		_, err = tx.ExecContext(ctx, "UPDATE spend_grants SET revoked_at=COALESCE(revoked_at,now()) WHERE id=$1", grant)
	}
	return 200, map[string]string{"decision": "revoked"}, err
}

func listUserConsents(w http.ResponseWriter, r *http.Request, tx *sql.Tx, p productIdentity) (int, any, error) {
	user, after := r.URL.Query().Get("user_ref"), r.URL.Query().Get("after")
	if !clientID.MatchString(user) || (after != "" && !clientID.MatchString(after)) {
		return spendError(w, 400, "invalid_query", "Supply the signed-in user reference and a valid cursor.")
	}
	result, err := spendJSON(r.Context(), tx, `WITH batch AS (
 SELECT c.id,c.agent_name,c.per_order,c.monthly,c.grant_expires_at,
 CASE WHEN c.decision='revoked' OR g.revoked_at IS NOT NULL THEN 'revoked'
 WHEN c.decision='denied' THEN 'denied'
 WHEN (c.grant_id IS NULL AND c.expires_at<=now()) OR c.grant_expires_at<=now() THEN 'expired' ELSE c.decision END AS status
 FROM spend_consents c LEFT JOIN spend_grants g ON g.id=c.grant_id
 WHERE c.app_id=$1 AND c.user_ref=$2 AND c.id>$3 ORDER BY c.id LIMIT 51),
 page AS(SELECT * FROM batch ORDER BY id LIMIT 50)
 SELECT jsonb_build_object('items',COALESCE((SELECT jsonb_agg(to_jsonb(p) ORDER BY p.id) FROM page p),'[]'),
 'next_after',CASE WHEN (SELECT count(*) FROM batch)>50 THEN (SELECT max(id) FROM page) END)`, p.app, user, after)
	return 200, result, err
}
