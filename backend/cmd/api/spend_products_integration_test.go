package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestProductConsentPurchase(t *testing.T) {
	f := newControlsFixture(t)
	post := func(path, token, key string, v any) controlsResult {
		body, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return f.call(0, "POST", path, token, key, string(body))
	}
	onboard := post(platformMerchantPath, f.ops, "agent-onboard", map[string]string{"name": "Agent only", "admin_email": "person@example.test", "business_profile": "agent"}).object(t, 201)
	if onboard["api_key"] != nil || onboard["site_id"] != nil {
		t.Fatal("traditional resources issued")
	}
	m := onboard["merchant_id"].(string)
	acceptOnboarding(f, 0, initialInviteToken(t, onboard)).expect(t, 201)
	admin := post(controlWorkspace+"/auth/login", "", "", map[string]string{"merchant_id": m, "email": "person@example.test", "password": "synthetic-onboarding-password"}).object(t, 200)["session_token"].(string)
	if f.call(0, "GET", controlWorkspace+"/session", admin, "", "").object(t, 200)["business_profile"] != "agent" {
		t.Fatal("incorrect profile")
	}
	f.call(1, "GET", controlWorkspace+"/payments", admin, "", "").expect(t, 403)
	space := controlWorkspace + "/agent-pay"
	api := "/v1/agent-pay"
	account := post(space+"/accounts", admin, "", map[string]string{"provider": "sandbox_card_a"}).object(t, 200)["id"].(string)
	app := func(name string) string {
		return post(space+"/applications", admin, "", map[string]any{"name": name, "accounts": []string{account}, "payee": "reports.example", "per_order": 1300, "monthly": 2000}).object(t, 201)["secret"].(string)
	}
	one, two := app("Travel"), app("Expenses")
	type auth struct{ id, ticket, grant string }
	verifier := strings.Repeat("a", 64)
	digest := sha256.Sum256([]byte(verifier))
	issue := func(product, user, key string) auth {
		input := map[string]any{"user_ref": user, "agent_name": "Booking agent", "code_challenge": base64.RawURLEncoding.EncodeToString(digest[:]), "per_order": 1300, "monthly": 2000}
		a := post(api+"/authorizations", product, key, input).object(t, 200)
		id := a["id"].(string)
		browser := strings.TrimPrefix(a["approval_path"].(string), "/agent-consent#")
		b := post(api+"/authorizations", product, key, input).object(t, 200)
		if b["approval_path"] != a["approval_path"] {
			t.Fatal("retry changed approval link")
		}
		exchange := api + "/authorizations/" + id + "/exchange"
		post(exchange, verifier, "", map[string]string{}).expect(t, 409)
		post(exchange, strings.Repeat("b", 64), "", map[string]string{}).expect(t, 401)
		view := f.call(1, "GET", api+"/consent", browser, "", "").object(t, 200)
		if view["user_ref"] != user {
			t.Fatal("incorrect consent identity")
		}
		post(api+"/consent", browser, "", map[string]string{"decision": "approved"}).expect(t, 200)
		granted := post(exchange, verifier, "", map[string]string{}).object(t, 200)
		again := post(exchange, verifier, "", map[string]string{}).object(t, 200)
		if again["secret"] != granted["secret"] {
			t.Fatal("exchange minted a new grant")
		}
		return auth{id, browser, granted["secret"].(string)}
	}
	a, b, c := issue(one, "alice", "authorization"), issue(two, "alice", "authorization"), issue(one, "bob", "authorization-bob")
	spend := func(grant, ref string, status int) string {
		q := post(api+"/quotes", grant, ref, map[string]string{"offer": "report", "rail": "card"}).object(t, 200)
		result := post(api+"/intents", grant, ref, map[string]string{"quote_id": q["id"].(string), "order_ref": ref}).object(t, status)
		if status != 201 {
			return ""
		}
		return result["id"].(string)
	}
	id := spend(a.grant, "purchase-1", 201)
	spend(b.grant, "purchase-1", 201)
	spend(c.grant, "purchase-1", 201)
	for _, pair := range []struct{ product, user, id string }{{one, "alice", a.id}, {one, "bob", c.id}, {two, "alice", b.id}} {
		listed := f.call(1, "GET", api+"/authorizations?user_ref="+pair.user, pair.product, "", "").object(t, 200)["items"].([]any)
		if len(listed) != 1 || listed[0].(map[string]any)["id"] != pair.id {
			t.Fatal("scope leak in user authorization list")
		}
	}

	worker := server{db: f.db}
	for range 8 {
		if err := worker.processSpend(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if f.call(1, "GET", api+"/intents/"+id, a.grant, "", "").object(t, 200)["state"] != "succeeded" {
		t.Fatal("original purchase not settled")
	}
	for _, other := range []string{b.grant, c.grant} {
		f.call(1, "GET", api+"/intents/"+id, other, "", "").expect(t, 404)
	}
	again := issue(one, "alice", "another-grant")
	spend(again.grant, "purchase-2", 409)
	revoke := api + "/authorizations/" + a.id + "/revoke"
	post(revoke, two, "", map[string]string{"user_ref": "alice"}).expect(t, 404)
	post(revoke, one, "", map[string]string{"user_ref": "bob"}).expect(t, 404)
	post(revoke, one, "", map[string]string{"user_ref": "alice"}).expect(t, 200)
	f.call(1, "GET", api+"/capabilities", a.grant, "", "").expect(t, 401)
	f.call(1, "GET", api+"/capabilities", b.grant, "", "").expect(t, 200)
	// A new consent may be declined or may expire before the Agent returns.
	for _, decision := range []string{"denied", "expired"} {
		input := map[string]any{"user_ref": "alice", "agent_name": "Booking agent", "code_challenge": base64.RawURLEncoding.EncodeToString(digest[:]), "per_order": 1300, "monthly": 2000}
		req := post(api+"/authorizations", one, decision, input).object(t, 200)
		cid := req["id"].(string)
		link := strings.TrimPrefix(req["approval_path"].(string), "/agent-consent#")
		if decision == "denied" {
			post(api+"/consent", link, "", map[string]string{"decision": "denied"}).expect(t, 200)
			post(api+"/consent", link, "", map[string]string{"decision": "approved"}).expect(t, 409)
			post(api+"/authorizations/"+cid+"/exchange", verifier, "", map[string]string{}).expect(t, 403)
		} else {
			if _, err := f.db.Exec("UPDATE spend_consents SET expires_at=now()-interval '1 second' WHERE id=$1", cid); err != nil {
				t.Fatal(err)
			}
			f.call(1, "GET", api+"/consent", link, "", "").expect(t, 401)
			post(api+"/authorizations/"+cid+"/exchange", verifier, "", map[string]string{}).expect(t, 401)
		}
	}
	cap := f.call(1, "GET", api+"/capabilities", b.grant, "", "").object(t, 200)
	appID := cap["authorization"].(map[string]any)["app_id"].(string)
	post(space+"/applications/"+appID+"/disable", f.viewer, "", map[string]string{}).expect(t, 403)
	post(space+"/applications/"+appID+"/disable", admin, "", map[string]string{}).expect(t, 200)
	f.call(1, "GET", api+"/capabilities", b.grant, "", "").expect(t, 401)
	post(api+"/authorizations/"+b.id+"/exchange", verifier, "", map[string]string{}).expect(t, 401)
	post(platformMerchantPath+"/"+m+"/api-keys", f.ops, "", map[string]string{"label": "Traditional"}).expect(t, 403)
	post(platformMerchantPath+"/"+m+"/business", f.ops, "", map[string]string{"enable": "payments"}).expect(t, 200)
	f.call(0, "GET", controlWorkspace+"/payments", admin, "", "").expect(t, 200)
	post(platformMerchantPath+"/"+m+"/business", f.ops, "", map[string]string{"enable": "payments"}).expect(t, 200)
	var count int
	if err := f.db.QueryRow("SELECT count(*) FROM merchant_sites WHERE merchant_id=$1", m).Scan(&count); err != nil || count != 1 {
		t.Fatal("extra site after enabling a second business")
	}

}
