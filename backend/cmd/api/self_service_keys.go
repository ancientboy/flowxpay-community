package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

type grantInput struct {
	Account   string `json:"account_id"`
	Direction string `json:"direction"`
	Operator  string `json:"operator_id"`
	Write     bool   `json:"allow_write"`
}
type keyGrant struct {
	grantInput
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Active   bool   `json:"active"`
}

func listKeyGrants(r *http.Request, tx *sql.Tx, merchant string, includeInactive bool) (int, any, error) {
	return listScopedRows(r, tx, merchant, `SELECT g.account_id,g.direction,coalesce(g.operator_id,''),g.allow_write,g.id,a.provider,active.id IS NOT NULL
 FROM merchant_key_grants g JOIN sandbox_channel_accounts a ON (a.merchant_id,a.id)=(g.merchant_id,g.account_id)
 LEFT JOIN active_merchant_key_grants active ON active.id=g.id
 WHERE g.merchant_id=$1 AND g.disabled_at IS NULL AND ($2 OR active.id IS NOT NULL) ORDER BY a.provider,g.direction,g.account_id`, func(row scanner) (keyGrant, error) {
		var g keyGrant
		err := row.Scan(&g.Account, &g.Direction, &g.Operator, &g.Write, &g.ID, &g.Provider, &g.Active)
		return g, err
	}, includeInactive)
}
func saveKeyGrant(w http.ResponseWriter, r *http.Request, tx *sql.Tx, actor, merchant string) (int, any, error) {
	var g grantInput
	if !parseJSON(w, r, &g) {
		return 0, nil, nil
	}
	if (g.Direction != "collection" && g.Direction != "payout") || (g.Direction == "payout") != (g.Operator != "") {
		fail(w, 400, "invalid_grant", "Select a product and a payout operator for payout access.")
		return 0, nil, nil
	}
	var provider string
	err := tx.QueryRowContext(r.Context(), `SELECT a.provider FROM sandbox_channel_accounts a WHERE a.merchant_id=$1 AND a.id=$2 AND a.enabled AND a.environment='sandbox' FOR SHARE`, merchant, g.Account).Scan(&provider)
	if err != nil {
		return 0, nil, err
	}
	if _, ok := profileFor(provider); !ok && g.Direction == "collection" {
		return routeConflict(w, "unsupported_product", "Unsupported collection product.")
	}
	id := newResourceID("kg_")
	var inserted string
	err = tx.QueryRowContext(r.Context(), `INSERT INTO merchant_key_grants(id,merchant_id,account_id,direction,operator_id,allow_write)
 SELECT $1,$2,$3,$4,nullif($5,''),$6 WHERE $4='collection' OR EXISTS(SELECT 1 FROM merchant_members WHERE merchant_id=$2 AND id=$5 AND role='operator' AND disabled_at IS NULL)
 ON CONFLICT DO NOTHING RETURNING id`, id, merchant, g.Account, g.Direction, g.Operator, g.Write).Scan(&inserted)
	if errors.Is(err, sql.ErrNoRows) {
		return routeConflict(w, "grant_unavailable", "Check the operator and existing authorizations.")
	}
	if err != nil {
		return 0, nil, err
	}
	if err = tx.QueryRowContext(r.Context(), "SELECT id FROM active_merchant_key_grants WHERE id=$1", id).Scan(&inserted); err != nil {
		return 0, nil, err
	}
	return 201, map[string]string{"id": id}, platformAudit(r, tx, actor, "key.grant", merchant, id, g)
}
func removeKeyGrant(_ http.ResponseWriter, r *http.Request, tx *sql.Tx, actor, merchant string) (int, any, error) {
	var id string
	err := tx.QueryRowContext(r.Context(), `UPDATE merchant_key_grants SET disabled_at=coalesce(disabled_at,now()) WHERE merchant_id=$1 AND id=$2 RETURNING id`, merchant, r.PathValue("id")).Scan(&id)
	if err != nil {
		return 0, nil, err
	}
	return 200, map[string]string{"id": id}, platformAudit(r, tx, actor, "key.grant_removed", merchant, id, nil)
}
func issueSelfKey(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	var input struct {
		Label string `json:"label"`
		Grant string `json:"grant_id"`
		Write bool   `json:"allow_write"`
	}
	if !parseJSON(w, r, &input) {
		return 0, nil, nil
	}
	input.Label = strings.TrimSpace(input.Label)
	if !validPlatformLabel(input.Label) {
		fail(w, 400, "invalid_label", "Enter a purpose of 1 to 100 characters.")
		return 0, nil, nil
	}
	var id string
	err := tx.QueryRowContext(r.Context(), `SELECT g.id FROM merchant_key_grants g JOIN active_merchant_key_grants a ON a.id=g.id
 WHERE g.merchant_id=$1 AND g.id=$2 AND (NOT $3 OR g.allow_write) FOR SHARE OF g`, m.MerchantID, input.Grant, input.Write).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 403, "product_not_granted", "The product or operation has not been enabled.")
		return 0, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	return insertAPIKey(w, r, tx, m.MerchantID, input.Label, &m.ID, nil, nil, &id, input.Write)
}

type scopedKey struct {
	ID, Account, Direction, Operator string
	Write                            bool
}
type scopedKeyContext struct{}

func scopeOf(r *http.Request) scopedKey {
	scope, _ := r.Context().Value(scopedKeyContext{}).(scopedKey)
	return scope
}
func scopeAccount(r *http.Request) string { return scopeOf(r).Account }
func withKeyScope(r *http.Request, k scopedKey) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), scopedKeyContext{}, k))
}
func (k scopedKey) permits(pattern string) bool {
	switch pattern {
	case "GET /v1/capabilities":
		return true
	case "GET /v1/payments", "GET /v1/payments/{id}":
		return k.Direction == "collection"
	case "POST /v1/payments":
		return k.Direction == "collection" && k.Write
	case "GET /v1/service/payouts", "GET /v1/service/payouts/{id}":
		return k.Direction == "payout"
	case "POST /v1/service/payouts":
		return k.Direction == "payout" && k.Write
	}
	return false
}

// Order admission holds the key and delegation locks until the reservation commits.
func lockSelfScope(r *http.Request, tx *sql.Tx, merchant string) error {
	k := scopeOf(r)
	if k.ID == "" {
		return nil
	}
	var id string
	return tx.QueryRowContext(r.Context(), `SELECT k.id FROM merchant_api_keys k
 JOIN merchant_key_grants g ON g.id=k.grant_id JOIN active_merchant_key_grants a ON a.id=g.id
 WHERE k.id=$1 AND k.merchant_id=$2 AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at>clock_timestamp())
 AND (NOT $3 OR (k.allow_write AND g.allow_write)) FOR SHARE OF k,g`, k.ID, merchant, r.Method == "POST").Scan(&id)
}
