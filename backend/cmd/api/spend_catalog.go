package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
)

// The partner catalog is server-owned. Adding a provider does not connect an
// organization, grant spending authority or make a merchant accept its rail.
type spendProvider struct {
	ID       string `json:"id"`
	Rail     string `json:"rail"`
	Fee      int64  `json:"fee_usd_minor"`
	Priority int    `json:"priority"`
}

var spendProviders = []spendProvider{{"sandbox_card_a", "card", 5, 1}, {"sandbox_card_b", "card", 3, 2}, {"sandbox_wallet", "stablecoin", 1, 3}}

type spendOffer struct {
	ID     string `json:"id"`
	Payee  string `json:"payee"`
	Amount int64  `json:"amount_usd_minor"`
	Card   string `json:"card_merchant,omitempty"`
	Wallet string `json:"wallet_destination,omitempty"`
}

var spendOffers = []spendOffer{
	{"report", "reports.example", 1200, "sandbox-mid-reports", "sandbox:usdc:reports"},
	{"hosting", "hosting.example", 1600, "sandbox-mid-hosting", ""},
	{"tool-call", "tools.example", 50, "", "sandbox:usdc:tools"},
}

func availableSpendOffers(ctx context.Context, tx *sql.Tx, merchant string) ([]spendOffer, error) {
	offers := slices.Clone(spendOffers)
	rows, err := tx.QueryContext(ctx, "SELECT id,payee,amount,card_destination,wallet_destination FROM spend_offers WHERE merchant_id=$1 ORDER BY id", merchant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var o spendOffer
		if err := rows.Scan(&o.ID, &o.Payee, &o.Amount, &o.Card, &o.Wallet); err != nil {
			return nil, err
		}
		offers = append(offers, o)
	}
	return offers, rows.Err()
}
func spendOfferByID(ctx context.Context, tx *sql.Tx, merchant, id string) (spendOffer, error) {
	for _, o := range spendOffers {
		if o.ID == id {
			return o, nil
		}
	}
	var o spendOffer
	err := tx.QueryRowContext(ctx, "SELECT id,payee,amount,card_destination,wallet_destination FROM spend_offers WHERE merchant_id=$1 AND id=$2", merchant, id).Scan(&o.ID, &o.Payee, &o.Amount, &o.Card, &o.Wallet)
	return o, err
}
func providersForMerchant(merchant string) []spendProvider {
	if lithicEnabled(merchant) {
		return append(slices.Clone(spendProviders), spendProvider{lithicProvider, "card", 0, 4})
	}
	return spendProviders
}
func spendProviderByID(merchant, id string) (spendProvider, bool) {
	for _, p := range providersForMerchant(merchant) {
		if p.ID == id {
			return p, true
		}
	}
	return spendProvider{}, false
}
func (o spendOffer) destination(rail string) string {
	if rail == "card" {
		return o.Card
	}
	if rail == "stablecoin" {
		return o.Wallet
	}
	return ""
}

type spendCandidate struct {
	Account  string `json:"account_id"`
	Provider string `json:"provider"`
	Rail     string `json:"rail"`
	Fee      int64  `json:"fee_usd_minor"`
	Priority int    `json:"priority"`
}
type spendGrant struct {
	App      string   `json:"app_id,omitempty"`
	User     string   `json:"user_ref,omitempty"`
	ID       string   `json:"id"`
	Merchant string   `json:"merchant_id"`
	Accounts []string `json:"accounts"`
	Payees   []string `json:"payees"`
	PerOrder int64    `json:"per_order"`
	Monthly  int64    `json:"monthly"`
	Approval int64    `json:"approval_above"`
	CanPay   bool     `json:"can_pay"`
}

const spendUsed = "('awaiting_approval','queued','unknown','succeeded')"

// Refunds restore sandbox account funds. They do not replenish a grant's spend allowance.
const spendAvailable = `a.opening_minor-COALESCE((SELECT sum(i.total) FROM spend_intents i WHERE i.account_id=a.id AND i.state IN ` + spendUsed + `),0)`

func spendCandidates(ctx context.Context, tx *sql.Tx, g spendGrant, o spendOffer, rail, policy string) ([]spendCandidate, error) {
	rows, err := tx.QueryContext(ctx, `SELECT a.id,a.provider,`+spendAvailable+` FROM spend_accounts a WHERE a.merchant_id=$1 AND a.id=ANY($2) AND a.enabled ORDER BY a.id`, g.Merchant, g.Accounts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []spendCandidate
	for rows.Next() {
		var account, id string
		var balance int64
		if err = rows.Scan(&account, &id, &balance); err != nil {
			return nil, err
		}
		p, ok := spendProviderByID(g.Merchant, id)
		if !ok || (rail != "" && p.Rail != rail) || o.destination(p.Rail) == "" || balance < o.Amount+p.Fee || o.Amount+p.Fee > g.PerOrder {
			continue
		}
		out = append(out, spendCandidate{account, id, p.Rail, p.Fee, p.Priority})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if policy == "lowest_fee" && out[i].Fee != out[j].Fee {
			return out[i].Fee < out[j].Fee
		}
		return out[i].Priority < out[j].Priority
	})
	return out, rows.Err()
}

type spendHandler func(http.ResponseWriter, *http.Request, *sql.Tx, spendGrant) (int, any, error)

func spendTenantLock(ctx context.Context, tx *sql.Tx, merchant string) error {
	_, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(980314,hashtext($1))", merchant)
	return err
}
func (s *server) spendAuth(next spendHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := strings.CutPrefix(singleRequestHeader(r, "Authorization"), "Bearer ")
		digest, valid := authTokenDigest(key, "fxg_")
		if !ok || !valid {
			fail(w, 401, "invalid_spend_grant", "Use an active spending grant.")
			return
		}
		ctx := r.Context()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			memberStorageError(w)
			return
		}
		defer tx.Rollback()
		var merchant string
		err = tx.QueryRowContext(ctx, "SELECT merchant_id FROM spend_grants WHERE key_hash=$1", digest[:]).Scan(&merchant)
		if err == nil {
			err = spendTenantLock(ctx, tx, merchant)
		}
		var raw []byte
		if err == nil {
			err = tx.QueryRowContext(ctx, `SELECT (to_jsonb(g)-'key_hash') || jsonb_strip_nulls(jsonb_build_object('app_id',c.app_id,'user_ref',c.user_ref)) FROM spend_grants g JOIN merchants org ON org.id=g.merchant_id LEFT JOIN spend_consents c ON c.grant_id=g.id WHERE org.business_profile<>'payments' AND g.key_hash=$1 AND g.revoked_at IS NULL AND g.expires_at>clock_timestamp()`, digest[:]).Scan(&raw)
		}
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 401, "invalid_spend_grant", "Use an active spending grant.")
			return
		}
		var g spendGrant
		if err != nil || json.Unmarshal(raw, &g) != nil {
			memberStorageError(w)
			return
		}
		status, body, err := next(w, r, tx, g)
		if status == 0 && err == nil {
			return
		}
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "not_found", "No matching resource for this grant.")
			return
		}
		if err != nil || tx.Commit() != nil {
			memberStorageError(w)
			return
		}
		respond(w, status, body)
	}
}
func spendError(w http.ResponseWriter, status int, code, msg string) (int, any, error) {
	fail(w, status, code, msg)
	return 0, nil, nil
}
func spendJSON(ctx context.Context, tx *sql.Tx, query string, args ...any) (json.RawMessage, error) {
	var b json.RawMessage
	err := tx.QueryRowContext(ctx, query, args...).Scan(&b)
	return b, err
}
func (s *server) registerSpendRoutes(m *http.ServeMux) {
	s.registerProductRoutes(m)
	registerAgentBilling(s, m)
	m.HandleFunc("GET /sandbox/workspace/agent-pay", s.authorizeMember(readInventory, spendWorkspace))
	m.HandleFunc("POST /sandbox/workspace/agent-pay/offers", s.authorizeMember(manageAPIKeys, registerSpendOffer))
	m.HandleFunc("POST /sandbox/workspace/agent-pay/accounts", s.authorizeMember(manageAPIKeys, connectSpendAccount))
	m.HandleFunc("POST /sandbox/workspace/agent-pay/accounts/{id}", s.authorizeMember(manageAPIKeys, updateSpendAccount))
	m.HandleFunc("POST /sandbox/workspace/agent-pay/grants", s.authorizeMember(manageAPIKeys, issueSpendGrant))
	m.HandleFunc("POST /sandbox/workspace/agent-pay/grants/{id}/revoke", s.authorizeMember(manageAPIKeys, revokeSpendGrant))
	m.HandleFunc("POST /sandbox/workspace/agent-pay/intents/{id}/{action}", s.authorizeMember(manageAPIKeys, manageSpendIntent))
	m.HandleFunc("GET /v1/agent-pay/capabilities", s.spendAuth(spendCapabilities))
	m.HandleFunc("POST /v1/agent-pay/quotes", s.spendAuth(createSpendQuote))
	m.HandleFunc("POST /v1/agent-pay/intents", s.spendAuth(submitSpendIntent))
	m.HandleFunc("GET /v1/agent-pay/intents/{id}", s.spendAuth(getSpendIntent))
}

func monthlySpendUsed(ctx context.Context, tx *sql.Tx, grant string) (int64, error) {
	var used int64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(sum(total),0) FROM spend_intents WHERE (grant_id=$1 OR grant_id IN (SELECT related.grant_id FROM spend_consents current_consent JOIN spend_consents related USING(app_id,user_ref) WHERE current_consent.grant_id=$1)) AND period=date_trunc('month',clock_timestamp() AT TIME ZONE 'UTC')::date AND state IN ('awaiting_approval','queued','unknown','succeeded','refunded')`, grant).Scan(&used)
	return used, err
}
