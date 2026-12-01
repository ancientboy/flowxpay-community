package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

const apiKeyPrefix = "fxk_"
const productKeyPrefix = "fxt_"

func (s *server) apiKeyMerchant(ctx context.Context, token string) (sandboxMerchant, scopedKey, error) {
	var legacyID string
	for _, legacy := range s.merchants {
		if legacy.Key != "" && subtle.ConstantTimeCompare([]byte(token), []byte(legacy.Key)) == 1 {
			legacyID = "legacy_" + legacy.ID
			break
		}
	}
	scopedToken := strings.HasPrefix(token, productKeyPrefix)
	prefix := apiKeyPrefix
	if scopedToken {
		prefix = productKeyPrefix
	}
	digest, ok := authTokenDigest(token, prefix)
	if legacyID == "" && !ok {
		return sandboxMerchant{}, scopedKey{}, sql.ErrNoRows
	}
	var m sandboxMerchant
	var scope scopedKey
	var id string
	var used *time.Time
	err := s.db.QueryRowContext(ctx, `SELECT m.id,m.name,k.id,k.last_used_at,coalesce(g.account_id,''),coalesce(g.direction,''),coalesce(g.operator_id,''),k.allow_write AND coalesce(g.allow_write,false)
 FROM merchant_api_keys k JOIN merchants m ON m.id=k.merchant_id LEFT JOIN active_merchant_key_grants g ON g.id=k.grant_id
 WHERE (($1<>'' AND k.id=$1) OR ($1='' AND k.key_hash=$2)) AND m.business_profile<>'agent' AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at>clock_timestamp())
 AND ((k.grant_id IS NULL AND NOT $3) OR (g.id IS NOT NULL AND $3))`, legacyID, digest[:], scopedToken).Scan(&m.ID, &m.Name, &id, &used, &scope.Account, &scope.Direction, &scope.Operator, &scope.Write)
	if err != nil {
		return m, scope, err
	}
	if scope.Account != "" {
		scope.ID = id
	}
	if used == nil || time.Since(*used) >= time.Minute {
		_, err = s.db.ExecContext(ctx, `UPDATE merchant_api_keys SET last_used_at=clock_timestamp() WHERE id=$1 AND (last_used_at IS NULL OR last_used_at<now()-interval '1 minute')`, id)
	}
	return m, scope, err
}

type apiKeyMetadata struct {
	ID             string     `json:"id"`
	Label          string     `json:"label"`
	Legacy         bool       `json:"legacy"`
	CreatedAt      *time.Time `json:"created_at,omitempty"`
	CreatedBy      *string    `json:"created_by,omitempty"`
	ReplacesID     *string    `json:"replaces_id,omitempty"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
	RevokedBy      *string    `json:"revoked_by,omitempty"`
	ProductAccount *string    `json:"product_account,omitempty"`
	Direction      *string    `json:"direction,omitempty"`
	GrantActive    bool       `json:"grant_active"`
	Grant          *string    `json:"grant_id,omitempty"`
	Write          bool       `json:"allow_write"`
	Expires        *time.Time `json:"expires_at,omitempty"`
	LastUsed       *time.Time `json:"last_used_at,omitempty"`
	Platform       bool       `json:"platform"`
}

type issuedAPIKey struct {
	apiKeyMetadata
	Secret string `json:"secret"`
}

const apiKeyColumns = `id, label, key_hash IS NULL, created_at, COALESCE(platform_created_by,created_by), replaces_id, revoked_at, COALESCE(platform_revoked_by,revoked_by), platform_created_by IS NOT NULL,grant_id,allow_write,expires_at,last_used_at,
 (SELECT account_id FROM merchant_key_grants g WHERE g.id=merchant_api_keys.grant_id),
 (SELECT direction FROM merchant_key_grants g WHERE g.id=merchant_api_keys.grant_id),
 EXISTS(SELECT 1 FROM active_merchant_key_grants g WHERE g.id=merchant_api_keys.grant_id)`

func scanAPIKey(row scanner) (apiKeyMetadata, error) {
	var key apiKeyMetadata
	err := row.Scan(&key.ID, &key.Label, &key.Legacy, &key.CreatedAt, &key.CreatedBy, &key.ReplacesID, &key.RevokedAt, &key.RevokedBy, &key.Platform, &key.Grant, &key.Write, &key.Expires, &key.LastUsed, &key.ProductAccount, &key.Direction, &key.GrantActive)
	return key, err
}

func (s *server) registerWorkspaceControlRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /sandbox/workspace/api-keys/products", s.authorizeMember(manageAPIKeys, func(_ http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
		return listKeyGrants(r, tx, m.MerchantID, false)
	}))
	mux.HandleFunc("POST /sandbox/workspace/api-keys/self-service", s.authorizeMember(manageAPIKeys, issueSelfKey))
	mux.HandleFunc("GET /sandbox/workspace/api-keys", s.authorizeMember(manageAPIKeys, listAPIKeys))
	mux.HandleFunc("POST /sandbox/workspace/api-keys", s.authorizeMember(readInventory, platformManaged))
	mux.HandleFunc("POST /sandbox/workspace/api-keys/{id}/rotate", s.authorizeMember(manageAPIKeys, rotateWorkspaceKey))
	mux.HandleFunc("POST /sandbox/workspace/api-keys/{id}/revoke", s.authorizeMember(manageAPIKeys, revokeWorkspaceKey))
	mux.HandleFunc("GET /sandbox/workspace/route-changes", s.authorizeMember(readInventory, listRouteChanges))
	mux.HandleFunc("POST /sandbox/workspace/route-changes", s.authorizeMember(readInventory, platformManaged))
	mux.HandleFunc("POST /sandbox/workspace/route-changes/{id}/approve", s.authorizeMember(readInventory, platformManaged))
}

func listAPIKeys(_ http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	return listScopedRows(r, tx, m.MerchantID, "SELECT "+apiKeyColumns+`
		FROM merchant_api_keys WHERE merchant_id=$1 ORDER BY revoked_at IS NOT NULL, created_at DESC NULLS LAST, id`, scanAPIKey)
}

func rotateWorkspaceKey(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	var input struct {
		Label   *string `json:"label"`
		Overlap bool    `json:"overlap"`
	}
	if r.ContentLength != 0 && !parseJSON(w, r, &input) {
		return 0, nil, nil
	}
	old, err := lockAPIKey(r, tx, m.MerchantID)
	if err != nil {
		return 0, nil, err
	}
	if old.Platform {
		return platformManaged(w, r, tx, m)
	}
	if old.RevokedAt != nil || old.Expires != nil {
		return routeConflict(w, "key_retired", "This key has already been retired.")
	}
	label := old.Label
	if input.Label != nil {
		label = strings.TrimSpace(*input.Label)
	}
	if !validPlatformLabel(label) {
		fail(w, 400, "invalid_label", "Supply a label of 1 to 100 characters.")
		return 0, nil, nil
	}
	if input.Overlap {
		_, err = tx.ExecContext(r.Context(), "UPDATE merchant_api_keys SET expires_at=clock_timestamp()+interval '24 hours' WHERE id=$1", old.ID)
	} else {
		_, err = retireAPIKey(r, tx, m.MerchantID, old.ID, &m.ID, nil)
	}
	if err != nil {
		return 0, nil, err
	}
	if old.Grant != nil && !old.GrantActive {
		return routeConflict(w, "grant_inactive", "The product grant is inactive.")
	}
	status, next, err := insertAPIKey(w, r, tx, m.MerchantID, label, &m.ID, nil, &old.ID, old.Grant, old.Write)
	if err != nil || status == 0 {
		return status, nil, err
	}
	_, err = tx.ExecContext(r.Context(), `INSERT INTO merchant_service_grants(merchant_id,key_id,member_id,payouts,settlements,webhooks)
 SELECT merchant_id,$1,member_id,payouts,settlements,webhooks FROM merchant_service_grants WHERE key_id=$2`, next.ID, old.ID)
	return status, next, err
}

func revokeWorkspaceKey(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	old, err := lockAPIKey(r, tx, m.MerchantID)
	if err != nil {
		return 0, nil, err
	}
	if old.RevokedAt != nil {
		return http.StatusOK, old, nil
	}
	key, err := retireAPIKey(r, tx, m.MerchantID, old.ID, &m.ID, nil)
	return http.StatusOK, key, err
}

func issuePlatformKey(w http.ResponseWriter, r *http.Request, tx *sql.Tx, actor, merchant string) (int, any, error) {
	var input struct {
		Label   string        `json:"label"`
		Service *serviceGrant `json:"service,omitempty"`
	}
	if !parseJSON(w, r, &input) {
		return 0, nil, nil
	}
	label := strings.TrimSpace(input.Label)
	if !validPlatformLabel(label) {
		fail(w, 400, "invalid_label", "Supply a label of 1 to 100 characters.")
		return 0, nil, nil
	}
	if input.Service != nil {
		g := input.Service
		if !clientID.MatchString(g.Member) || !(g.Payouts || g.Settlements || g.Webhooks) {
			fail(w, 400, "invalid_service_grant", "Select an active operator and at least one service permission.")
			return 0, nil, nil
		}
		var memberID string
		if err := tx.QueryRowContext(r.Context(), "SELECT id FROM merchant_members WHERE merchant_id=$1 AND id=$2 AND role='operator' AND disabled_at IS NULL FOR SHARE", merchant, g.Member).Scan(&memberID); err != nil {
			return 0, nil, err
		}
	}
	status, key, err := insertPlatformAPIKey(w, r, tx, actor, merchant, label)
	if err != nil || status == 0 || input.Service == nil {
		return status, key, err
	}
	g := input.Service
	_, err = tx.ExecContext(r.Context(), "INSERT INTO merchant_service_grants(merchant_id,key_id,member_id,payouts,settlements,webhooks) VALUES($1,$2,$3,$4,$5,$6)", merchant, key.ID, g.Member, g.Payouts, g.Settlements, g.Webhooks)
	if err == nil {
		err = platformAudit(r, tx, actor, "key.service_grant", merchant, key.ID, g)
	}
	return status, key, err
}

func insertPlatformAPIKey(w http.ResponseWriter, r *http.Request, tx *sql.Tx, actor, merchant, label string) (int, issuedAPIKey, error) {
	status, issued, err := insertAPIKey(w, r, tx, merchant, label, nil, &actor, nil, nil, false)
	if err != nil || status == 0 {
		return status, issuedAPIKey{}, err
	}
	key := issued.apiKeyMetadata
	if err := platformAudit(r, tx, actor, "key.issue", merchant, key.ID, key); err != nil {
		return 0, issuedAPIKey{}, err
	}
	return status, issued, nil
}

func insertAPIKey(w http.ResponseWriter, r *http.Request, tx *sql.Tx, merchant, label string, memberActor, platformActor, replacesID, grantID *string, write bool) (int, issuedAPIKey, error) {
	prefix := apiKeyPrefix
	if grantID != nil {
		prefix = productKeyPrefix
	}
	secret, digest := newAuthToken(prefix)
	key, err := scanAPIKey(tx.QueryRowContext(r.Context(), `
		INSERT INTO merchant_api_keys (id,merchant_id,label,key_hash,created_at,created_by,platform_created_by,replaces_id,grant_id,allow_write)
		VALUES ($1,$2,$3,$4,clock_timestamp(),$5,$6,$7,$8,$9)
		ON CONFLICT (merchant_id, lower(label)) WHERE revoked_at IS NULL AND expires_at IS NULL DO NOTHING
		RETURNING `+apiKeyColumns, newResourceID("key_"), merchant, label, digest[:], memberActor, platformActor, replacesID, grantID, write))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, http.StatusConflict, "key_label_in_use", "An active key already uses this label.")
		return 0, issuedAPIKey{}, nil
	}
	if err != nil {
		return 0, issuedAPIKey{}, err
	}
	return http.StatusCreated, issuedAPIKey{apiKeyMetadata: key, Secret: secret}, nil
}

func revokePlatformKey(w http.ResponseWriter, r *http.Request, tx *sql.Tx, actor, merchant string) (int, any, error) {
	old, err := lockAPIKey(r, tx, merchant)
	if err != nil {
		return 0, nil, err
	}
	if old.RevokedAt != nil {
		return http.StatusOK, old, nil
	}
	key, err := retireAPIKey(r, tx, merchant, old.ID, nil, &actor)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, key, platformAudit(r, tx, actor, "key.revoke", merchant, old.ID, key)
}

func lockAPIKey(r *http.Request, tx *sql.Tx, merchant string) (apiKeyMetadata, error) {
	return scanAPIKey(tx.QueryRowContext(r.Context(), "SELECT "+apiKeyColumns+`
		FROM merchant_api_keys WHERE merchant_id=$1 AND id=$2 FOR UPDATE`, merchant, r.PathValue("id")))
}

func retireAPIKey(r *http.Request, tx *sql.Tx, merchant, id string, memberActor, platformActor *string) (apiKeyMetadata, error) {
	return scanAPIKey(tx.QueryRowContext(r.Context(), `UPDATE merchant_api_keys
		SET revoked_at=clock_timestamp(),revoked_by=$3,platform_revoked_by=$4
		WHERE merchant_id=$1 AND id=$2 RETURNING `+apiKeyColumns, merchant, id, memberActor, platformActor))
}
