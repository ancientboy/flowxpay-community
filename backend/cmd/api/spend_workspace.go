package main

import (
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"time"
)

const spendView = `SELECT i.id,i.order_ref,consent.app_id,product.name AS app_name,consent.user_ref,i.grant_id,i.quote_id,i.state,i.account_id,i.total AS total_usd_minor,q.amount AS amount_usd_minor,i.total-q.amount AS fee_usd_minor,q.policy AS selection_policy,q.offer,q.payee,q.destination,q.rail,i.created_at,i.updated_at,i.approved_by,i.receipt,i.refund_receipt,i.refunded_by,i.reason,
 (SELECT phase FROM spend_lithic_jobs l WHERE l.intent_id=i.id) AS provider_phase,
 COALESCE((SELECT jsonb_build_object('asset','USD','network','lithic-sandbox','atomic_amount',q.amount,'verified',true) FROM spend_lithic_jobs l WHERE l.intent_id=i.id AND l.purchase_token=i.receipt), (SELECT jsonb_build_object('asset',pr.asset,'network',pr.network,'atomic_amount',pr.atomic_amount,'verified',true) FROM spend_sim_proofs pr JOIN spend_provider_receipts e ON e.attempt_id=pr.attempt_id WHERE e.receipt=i.receipt)) AS settlement_evidence,
 COALESCE((SELECT jsonb_agg(to_jsonb(t) ORDER BY t.created_at,t.id) FROM spend_attempts t WHERE t.intent_id=i.id),'[]') AS attempts
 FROM spend_intents i JOIN spend_quotes q ON q.id=i.quote_id LEFT JOIN spend_consents consent ON consent.grant_id=i.grant_id LEFT JOIN spend_apps product ON product.id=consent.app_id `

func spendWorkspace(_ http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	queries := map[string]string{
		"applications": `SELECT id,name,accounts,payee,per_order,monthly,disabled_at FROM spend_apps WHERE merchant_id=$1 ORDER BY name`,
		"accounts":     `SELECT a.id,a.provider,a.enabled,a.behavior,a.opening_minor,` + spendAvailable + ` AS available_minor FROM spend_accounts a WHERE a.merchant_id=$1 ORDER BY a.provider`,
		"grants":       `SELECT g.id,g.label,g.accounts,g.payees,g.per_order,g.monthly,g.approval_above,g.approver,g.can_pay,g.expires_at,g.created_by,g.revoked_by,g.revoked_at FROM spend_grants g WHERE g.merchant_id=$1 ORDER BY g.created_at DESC`,
		"intents":      spendView + `WHERE i.merchant_id=$1 ORDER BY i.created_at DESC,i.id LIMIT 100`,
	}
	offers, err := availableSpendOffers(r.Context(), tx, m.MerchantID)
	if err != nil {
		return 0, nil, err
	}
	result := map[string]any{"environment": "sandbox", "providers": providersForMerchant(m.MerchantID), "offers": offers}
	for field, sqlText := range queries {
		args := []any{m.MerchantID}
		if field == "intents" && r.URL.Query().Get("order_ref") != "" {
			sqlText = strings.Replace(sqlText, "WHERE i.merchant_id=$1", "WHERE i.merchant_id=$1 AND i.order_ref=$2", 1)
			args = append(args, r.URL.Query().Get("order_ref"))
		}
		v, err := spendJSON(r.Context(), tx, "SELECT COALESCE(jsonb_agg(to_jsonb(x)),'[]') FROM ("+sqlText+") x", args...)
		if err != nil {
			return 0, nil, err
		}
		result[field] = v
	}
	return 200, result, nil
}
func connectSpendAccount(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	var in struct {
		Provider string `json:"provider"`
	}
	if !parseJSON(w, r, &in) {
		return 0, nil, nil
	}
	if _, ok := spendProviderByID(m.MerchantID, in.Provider); !ok {
		return spendError(w, 400, "unsupported_provider", "Select a registered sandbox provider.")
	}
	var id string
	err := tx.QueryRowContext(r.Context(), `INSERT INTO spend_accounts(id,merchant_id,provider,opening_minor,created_by) VALUES($1,$2,$3,100000,$4)
 ON CONFLICT(merchant_id,provider) DO UPDATE SET provider=EXCLUDED.provider RETURNING id`, newResourceID("fund_"), m.MerchantID, in.Provider, m.ID).Scan(&id)
	if err == nil && in.Provider != lithicProvider {
		err = createSandboxSigner(r.Context(), tx, id)
	}
	return 200, map[string]string{"id": id}, err
}
func updateSpendAccount(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	var in struct {
		Enabled  *bool  `json:"enabled"`
		Behavior string `json:"behavior"`
	}
	if !parseJSON(w, r, &in) {
		return 0, nil, nil
	}
	if in.Enabled == nil || !slices.Contains([]string{"normal", "reject_before_accept", "lose_response"}, in.Behavior) {
		return spendError(w, 400, "invalid_account", "Specify availability and a supported sandbox scenario.")
	}
	if err := spendTenantLock(r.Context(), tx, m.MerchantID); err != nil {
		return 0, nil, err
	}
	var id string
	err := tx.QueryRowContext(r.Context(), `UPDATE spend_accounts SET enabled=$3,behavior=$4 WHERE merchant_id=$1 AND id=$2 AND (provider<>'lithic_sandbox' OR $4='normal') RETURNING id`, m.MerchantID, r.PathValue("id"), *in.Enabled, in.Behavior).Scan(&id)
	return 200, map[string]string{"id": id}, err
}
func issueSpendGrant(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	var in struct {
		Accounts []string  `json:"accounts"`
		Payees   []string  `json:"payees"`
		PerOrder int64     `json:"per_order"`
		Monthly  int64     `json:"monthly"`
		Approval int64     `json:"approval_above"`
		CanPay   bool      `json:"can_pay"`
		Label    string    `json:"label"`
		Expires  time.Time `json:"expires_at"`
		Approver string    `json:"approver"`
	}
	if !parseJSON(w, r, &in) {
		return 0, nil, nil
	}
	issueKey := singleRequestHeader(r, "Idempotency-Key")
	if !clientID.MatchString(issueKey) {
		return spendError(w, 400, "invalid_key", "Supply an Idempotency-Key for credential issuance.")
	}
	if !validPlatformLabel(in.Label) || in.PerOrder <= 0 || in.Monthly < in.PerOrder || in.Monthly > 1000000000 || in.Approval < 0 || in.Approval > in.PerOrder || !in.Expires.After(time.Now()) || len(in.Accounts) == 0 || len(in.Accounts) > len(providersForMerchant(m.MerchantID)) || len(in.Payees) == 0 || len(in.Payees) > 100 {
		return spendError(w, 400, "invalid_policy", "Check limits, expiry, accounts and allowed payees.")
	}
	catalog, err := availableSpendOffers(r.Context(), tx, m.MerchantID)
	if err != nil {
		return 0, nil, err
	}
	for _, p := range in.Payees {
		if !slices.ContainsFunc(catalog, func(o spendOffer) bool { return o.Payee == p }) {
			return spendError(w, 400, "unknown_payee", "Select a catalog payee.")
		}
	}
	var count int
	err = tx.QueryRowContext(r.Context(), "SELECT count(*) FROM spend_accounts WHERE merchant_id=$1 AND enabled AND id=ANY($2)", m.MerchantID, in.Accounts).Scan(&count)
	if err != nil {
		return 0, nil, err
	}
	if count != len(in.Accounts) {
		return spendError(w, 403, "invalid_accounts", "Accounts must be distinct, connected and enabled.")
	}
	if in.Approver != "" {
		var ok bool
		err = tx.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT FROM merchant_members WHERE id=$1 AND merchant_id=$2 AND role='admin' AND disabled_at IS NULL)`, in.Approver, m.MerchantID).Scan(&ok)
		if err != nil {
			return 0, nil, err
		}
		if !ok {
			return spendError(w, 400, "invalid_approver", "Select an active administrator in this organization.")
		}
	}
	key, digest := newAuthToken("fxg_")
	id := newResourceID("grant_")
	created, err := tx.ExecContext(r.Context(), `INSERT INTO spend_grants(id,merchant_id,label,key_hash,accounts,payees,per_order,monthly,approval_above,can_pay,expires_at,created_by,approver,issue_key) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) ON CONFLICT(merchant_id,issue_key) DO NOTHING`, id, m.MerchantID, in.Label, digest[:], in.Accounts, in.Payees, in.PerOrder, in.Monthly, in.Approval, in.CanPay, in.Expires, m.ID, in.Approver, issueKey)
	if err != nil {
		return 0, nil, err
	}
	n, err := created.RowsAffected()
	if err != nil {
		return 0, nil, err
	}
	if n == 0 {
		return spendError(w, 409, "grant_already_issued", "The original grant exists. Revoke it if the one-time secret was lost.")
	}
	return 201, map[string]string{"id": id, "secret": key}, nil
}
func revokeSpendGrant(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	var in struct{}
	if !parseJSON(w, r, &in) {
		return 0, nil, nil
	}
	ctx := r.Context()
	if err := spendTenantLock(ctx, tx, m.MerchantID); err != nil {
		return 0, nil, err
	}
	var id string
	err := tx.QueryRowContext(ctx, `UPDATE spend_grants SET revoked_at=COALESCE(revoked_at,now()),revoked_by=COALESCE(revoked_by,$3) WHERE merchant_id=$1 AND id=$2 RETURNING id`, m.MerchantID, r.PathValue("id"), m.ID).Scan(&id)
	if err != nil {
		return 0, nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE spend_intents SET state='cancelled',reason='grant_revoked',updated_at=now() WHERE grant_id=$1 AND state IN ('awaiting_approval','queued')`, id)
	return 200, map[string]string{"id": id}, err
}
func readSpendIntent(r *http.Request, tx *sql.Tx, merchant, grant, id string) (int, any, error) {
	b, err := spendJSON(r.Context(), tx, "SELECT to_jsonb(x) FROM ("+spendView+"WHERE i.merchant_id=$1 AND ($2='' OR i.grant_id=$2) AND i.id=$3) x", merchant, grant, id)
	return 200, b, err
}
func getSpendIntent(_ http.ResponseWriter, r *http.Request, tx *sql.Tx, g spendGrant) (int, any, error) {
	return readSpendIntent(r, tx, g.Merchant, g.ID, r.PathValue("id"))
}
func spendCapabilities(_ http.ResponseWriter, r *http.Request, tx *sql.Tx, g spendGrant) (int, any, error) {
	used, err := monthlySpendUsed(r.Context(), tx, g.ID)
	if err != nil {
		return 0, nil, err
	}
	remaining := max(int64(0), g.Monthly-used)
	v, err := spendJSON(r.Context(), tx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('account_id',a.id,'provider',a.provider,'available_usd_minor',LEAST($3::bigint,`+spendAvailable+`))),'[]') FROM spend_accounts a WHERE merchant_id=$1 AND id=ANY($2) AND enabled`, g.Merchant, g.Accounts, min(remaining, g.PerOrder))
	offers := []spendOffer{}
	catalog, loadErr := availableSpendOffers(r.Context(), tx, g.Merchant)
	if loadErr != nil {
		return 0, nil, loadErr
	}
	for _, o := range catalog {
		if slices.Contains(g.Payees, o.Payee) {
			offers = append(offers, o)
		}
	}
	return 200, map[string]any{"environment": "sandbox", "accounts": v, "offers": offers, "authorization": g, "monthly_remaining_usd_minor": remaining, "currency": "USD"}, err
}

func registerSpendOffer(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	var o spendOffer
	if !parseJSON(w, r, &o) {
		return 0, nil, nil
	}
	if !clientID.MatchString(o.ID) || !clientID.MatchString(o.Payee) || o.Amount < 1 || o.Amount > 100000000 ||
		(o.Card == "" && o.Wallet == "") || (o.Card != "" && (!strings.HasPrefix(o.Card, "sandbox-mid-") || !clientID.MatchString(o.Card))) ||
		(o.Wallet != "" && (!strings.HasPrefix(o.Wallet, "sandbox:usdc:") || !clientID.MatchString(o.Wallet))) {
		return spendError(w, 400, "invalid_offer", "Use a sandbox payee, amount and sandbox card or wallet destination.")
	}
	if slices.ContainsFunc(spendOffers, func(e spendOffer) bool { return e.ID == o.ID }) {
		return spendError(w, 409, "offer_exists", "Choose a new immutable offer ID.")
	}
	// Once an allowance covers a payee, its identity must not silently gain a different destination.
	if err := spendTenantLock(r.Context(), tx, m.MerchantID); err != nil {
		return 0, nil, err
	}
	catalog, err := availableSpendOffers(r.Context(), tx, m.MerchantID)
	if err != nil {
		return 0, nil, err
	}
	for _, existing := range catalog {
		if existing.Payee == o.Payee && (existing.Card != o.Card || existing.Wallet != o.Wallet) {
			return spendError(w, 409, "payee_identity_conflict", "Register a new payee for a different destination.")
		}
	}
	result, err := tx.ExecContext(r.Context(), "INSERT INTO spend_offers(merchant_id,id,payee,amount,card_destination,wallet_destination,created_by) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING", m.MerchantID, o.ID, o.Payee, o.Amount, o.Card, o.Wallet, m.ID)
	if err != nil {
		return 0, nil, err
	}
	n, err := result.RowsAffected()
	if n == 0 {
		return spendError(w, 409, "offer_exists", "Choose a new immutable offer ID.")
	}
	return 201, o, err
}
