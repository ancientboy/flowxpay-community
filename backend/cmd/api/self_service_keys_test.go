package main

import (
	"encoding/json"
	"flowxpay.local/platform/migrations"
	"strings"
	"testing"
)

func TestProductKeyLifecycle(t *testing.T) {
	f := newControlsFixture(t)
	const ops = "/sandbox/ops/merchants/M10028/key-grants"
	const workspace = controlWorkspace + "/api-keys"
	grant := func(direction string, write bool) string {
		in := grantInput{Direction: direction, Account: "default_M10028_mock_pix", Write: write}
		if direction == "payout" {
			in.Operator = "control-operator"
		}
		b, _ := json.Marshal(in)
		return f.call(0, "POST", ops, f.ops, "", string(b)).object(t, 201)["id"].(string)
	}
	issue := func(token, label, grant string, write bool) controlsResult {
		b, _ := json.Marshal(map[string]any{"label": label, "grant_id": grant, "allow_write": write})
		return f.call(0, "POST", workspace+"/self-service", token, "", string(b))
	}
	g := grant("collection", true)
	issue(f.operator, "invalid", g, true).expect(t, 403)
	issue(f.otherMerchant, "foreign", g, true).expect(t, 403)
	created := issue(f.admin, "store", g, true).object(t, 201)
	secret, id := created["secret"].(string), created["id"].(string)
	if !strings.HasPrefix(secret, productKeyPrefix) {
		t.Fatal("new keys must not authenticate on pre-scope API versions")
	}
	caps := f.call(1, "GET", "/v1/capabilities", secret, "", "")
	caps.expect(t, 200)
	if strings.Contains(caps.body, "mock_card") || !strings.Contains(caps.body, "mock_pix") {
		t.Fatal("discovery not scoped to granted product")
	}
	const pix = `{"merchant_reference":"order-pix","market":"BR","currency":"BRL","method":"pix","amount_minor":100}`
	const card = `{"merchant_reference":"order-card","market":"US","currency":"USD","method":"card","amount_minor":100}`
	read := issue(f.admin, "query", g, false).object(t, 201)["secret"].(string)
	f.call(0, "POST", "/v1/payments", read, "ro", pix).expect(t, 403)
	f.call(0, "POST", "/v1/payments", secret, "wrong", card).expect(t, 403)
	foreign := f.call(0, "POST", "/v1/payments", f.legacy, "card", card).object(t, 201)["id"].(string)
	f.call(1, "GET", "/v1/payments/"+foreign, secret, "", "").expect(t, 404)
	f.call(0, "POST", "/v1/payments", secret, "pix", pix).expect(t, 201)
	list := f.call(1, "GET", "/v1/payments", read, "", "")
	list.expect(t, 200)
	if strings.Contains(list.body, "order-card") || !strings.Contains(list.body, "order-pix") {
		t.Fatal("collection list not scoped")
	}
	f.call(0, "GET", "/v1/service/settlements", secret, "", "").expect(t, 403)
	f.call(0, "GET", "/v1/collection-exceptions", secret, "", "").expect(t, 403)
	f.call(0, "POST", workspace+"/"+id+"/rotate", f.otherMerchant, "", "{}").expect(t, 404)
	replacement := workspaceRaceWinner(t, raceWorkspaceControl(func(i int) controlsResult {
		return f.call(i, "POST", workspace+"/"+id+"/rotate", f.admin, "", `{"overlap":true}`)
	}), 201)
	next := replacement["secret"].(string)
	for _, token := range []string{secret, next} {
		f.call(1, "GET", "/v1/capabilities", token, "", "").expect(t, 200)
	}
	f.exec(t, "UPDATE merchant_api_keys SET expires_at=now()-interval '1 second' WHERE id=$1", id)
	f.call(1, "GET", "/v1/capabilities", secret, "", "").expect(t, 401)
	f.call(1, "GET", "/v1/capabilities", next, "", "").expect(t, 200)
	meta := f.call(1, "GET", workspace, f.admin, "", "")
	if !strings.Contains(meta.body, "last_used_at") || strings.Contains(meta.body, next) {
		t.Fatal("incorrect use metadata")
	}
	f.call(0, "POST", ops+"/"+g+"/disable", f.ops, "", "{}").expect(t, 200)
	f.call(1, "GET", "/v1/capabilities", next, "", "").expect(t, 401)
	g = grant("collection", false)
	issue(f.admin, "disallowed-write", g, true).expect(t, 403)
	f.call(1, "GET", "/v1/capabilities", next, "", "").expect(t, 401)
	pg := grant("payout", true)
	pay := issue(f.admin, "drafts", pg, true).object(t, 201)
	ps := pay["secret"].(string)
	f.exec(t, `INSERT INTO sandbox_payout_recipients(id,merchant_id,request_key,recipient_type,test_suffix) VALUES('self-rec','M10028','self-rec','pix','1234')`)
	const draft = `{"merchant_reference":"p-ref","account_id":"default_M10028_mock_pix","recipient_id":"self-rec","currency":"BRL","amount_minor":100}`
	f.call(0, "POST", "/v1/service/payouts", ps, "draft", draft).expect(t, 201)
	f.call(0, "POST", "/v1/service/payouts", ps, "wrong", strings.Replace(draft, "mock_pix", "mock_card", 1)).expect(t, 403)
	f.call(0, "POST", "/v1/payments", ps, "no", pix).expect(t, 403)
	f.call(0, "POST", "/sandbox/ops/merchants/M10028/api-keys/"+pay["id"].(string)+"/revoke", f.ops, "", "{}").expect(t, 200)
	f.call(1, "GET", "/v1/service/payouts", ps, "", "").expect(t, 401)
	if err := migrations.Apply(t.Context(), f.db); err != nil {
		t.Fatal(err)
	}
}
