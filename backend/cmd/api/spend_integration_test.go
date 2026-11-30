package main

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestExternalSpendLifecycle(t *testing.T) {
	f := newControlsFixture(t)
	app := server{db: f.db}
	const base = "/sandbox/workspace/agent-pay"
	const api = "/v1/agent-pay"
	post := func(path, token, key string, body any) controlsResult {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return f.call(0, "POST", path, token, key, string(data))
	}
	for _, key := range []string{f.legacy, f.admin} {
		f.call(0, "GET", api+"/capabilities", key, "", "").expect(t, 401)
	}
	post(base+"/accounts", f.viewer, "", map[string]string{"provider": "sandbox_card_a"}).expect(t, 403)
	accounts := map[string]string{}
	for _, provider := range spendProviders {
		accounts[provider.ID] = post(base+"/accounts", f.admin, "", map[string]string{"provider": provider.ID}).object(t, 200)["id"].(string)
	}
	list := []string{accounts["sandbox_card_a"], accounts["sandbox_card_b"], accounts["sandbox_wallet"]}
	grant := func(budget, approval int, write bool) (string, string) {
		config := map[string]any{"accounts": list, "label": "purchasing", "payees": []string{"reports.example", "tools.example"}, "monthly": budget, "per_order": 1300, "approval_above": approval, "can_pay": write, "expires_at": time.Now().Add(time.Hour)}
		out := post(base+"/grants", f.admin, newResourceID("issue_"), config).object(t, 201)
		return out["id"].(string), out["secret"].(string)
	}
	issueQuote := func(token, key, rail string) string {
		return post(api+"/quotes", token, key, map[string]string{"offer": "report", "rail": rail, "policy": "priority"}).object(t, 200)["id"].(string)
	}
	submit := func(token, id, key string) controlsResult {
		return post(api+"/intents", token, key, map[string]string{"quote_id": id, "order_ref": key})
	}
	tick := func() {
		t.Helper()
		if err := app.processSpend(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	status := func(token, id string) map[string]any {
		return f.call(1, "GET", api+"/intents/"+id, token, "", "").object(t, 200)
	}
	config := func(account, behavior string) {
		post(base+"/accounts/"+account, f.admin, "", map[string]any{"enabled": true, "behavior": behavior}).expect(t, 200)
	}
	_, read := grant(2000, 1300, false)
	qr := issueQuote(read, "quote-read", "card")
	submit(read, qr, "read-only").expect(t, 403)
	id, key := grant(2000, 1300, true)
	post(api+"/quotes", key, "address", map[string]string{"offer": "report", "rail": "stablecoin", "expected_destination": "other-wallet"}).expect(t, 409)
	post(api+"/quotes", key, "payee", map[string]string{"offer": "hosting"}).expect(t, 403)
	config(list[0], "reject_before_accept")
	config(list[1], "lose_response")
	qs := []string{issueQuote(key, "q1", "card"), issueQuote(key, "q2", "card")}
	var wg sync.WaitGroup
	answers := make([]controlsResult, 2)
	for i := range qs {
		wg.Add(1)
		go func(i int) { defer wg.Done(); answers[i] = submit(key, qs[i], fmt.Sprintf("o%d", i)) }(i)
	}
	wg.Wait()
	if answers[0].status+answers[1].status != 610 {
		t.Fatalf("concurrent budget did not admit exactly one: %d %d", answers[0].status, answers[1].status)
	}
	win := 0
	if answers[1].status == 201 {
		win = 1
	}
	ref := fmt.Sprintf("o%d", win)
	intent := answers[win].object(t, 201)["id"].(string)
	submit(key, qs[win], ref).expect(t, 200)
	f.call(1, "GET", api+"/intents/"+intent, read, "", "").expect(t, 404)
	tick()
	v := status(key, intent)
	if v["account_id"] != list[1] || v["total_usd_minor"] != float64(1203) {
		t.Fatal("backup did not honor quote")
	}
	tick()
	if status(key, intent)["state"] != "unknown" {
		t.Fatal("unconfirmed payment must retain hold")
	}
	tick()
	v = status(key, intent)
	if v["state"] != "succeeded" || len(v["attempts"].([]any)) != 2 {
		t.Fatal("original receipt recovery failed")
	}
	tx, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = settleSpend(t.Context(), tx, intent); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var receipts int
	if err = f.db.QueryRow("SELECT count(*) FROM spend_provider_receipts").Scan(&receipts); err != nil || receipts != 1 {
		t.Fatal("unexpected provider charges", receipts, err)
	}
	for range 2 {
		post(base+"/intents/"+intent+"/refund", f.admin, "", map[string]any{}).expect(t, 200)
	}
	if status(key, intent)["state"] != "refunded" {
		t.Fatal("missing refund")
	}
	post(base+"/grants/"+id+"/revoke", f.admin, "", map[string]any{}).expect(t, 200)
	f.call(0, "GET", api+"/capabilities", key, "", "").expect(t, 401)
	id, key = grant(4000, 0, true)
	wallet := submit(key, issueQuote(key, "wallet", "stablecoin"), "buy-wallet").object(t, 201)["id"].(string)
	if status(key, wallet)["state"] != "awaiting_approval" {
		t.Fatal("approval bypass")
	}
	post(base+"/intents/"+wallet+"/approve", f.otherMerchant, "", map[string]any{}).expect(t, 404)
	post(base+"/intents/"+wallet+"/approve", f.admin, "", map[string]any{}).expect(t, 200)
	tick()
	if status(key, wallet)["state"] != "succeeded" {
		t.Fatal("wallet purchase failed")
	}
	pending := submit(key, issueQuote(key, "q-revoke", "stablecoin"), "to-revoke").object(t, 201)["id"].(string)
	post(base+"/grants/"+id+"/revoke", f.admin, "", map[string]any{}).expect(t, 200)
	var st string
	if err = f.db.QueryRow("SELECT state FROM spend_intents WHERE id=$1", pending).Scan(&st); err != nil || st != "cancelled" {
		t.Fatal("pending reservation not released")
	}
}

func TestSpendBoundaries(t *testing.T) {
	f := newControlsFixture(t)
	const base = "/sandbox/workspace/agent-pay"
	const api = "/v1/agent-pay"
	call := func(p, tk, k string, v any) controlsResult {
		b, _ := json.Marshal(v)
		return f.call(1, "POST", p, tk, k, string(b))
	}
	acc := call(base+"/accounts", f.admin, "", map[string]string{"provider": "sandbox_wallet"}).object(t, 200)["id"].(string)
	offer := spendOffer{"unique-tool", "supplier.example", 770, "", "sandbox:usdc:supplier"}
	call(base+"/offers", f.admin, "", offer).expect(t, 201)
	changed := offer
	changed.ID = "redirect"
	changed.Wallet = "sandbox:usdc:other"
	call(base+"/offers", f.admin, "", changed).expect(t, 409)
	config := map[string]any{"label": "tool grant", "accounts": []string{acc}, "payees": []string{offer.Payee}, "monthly": 3500, "per_order": 2000, "approval_above": 0, "approver": "control-admin", "can_pay": true, "expires_at": time.Now().Add(time.Hour)}
	call(base+"/grants", f.otherMerchant, "foreign-private-offer", config).expect(t, 400)
	config["payees"] = []string{"tools.example"}
	call(base+"/grants", f.otherMerchant, "foreign-account", config).expect(t, 403)
	config["payees"] = []string{offer.Payee}
	cred := call(base+"/grants", f.admin, "once", config).object(t, 201)
	call(base+"/grants", f.admin, "once", config).expect(t, 409)
	key := cred["secret"].(string)
	f.call(0, "GET", "/v1/capabilities", key, "", "").expect(t, 401)
	quote := call(api+"/quotes", key, "reference", map[string]any{"offer": offer.ID, "expected_destination": offer.Wallet}).object(t, 200)
	if quote["approval_required"] != true {
		t.Fatal("approval missing from quote")
	}
	call(api+"/quotes", key, "reference", map[string]any{"offer": "report"}).expect(t, 409)
	store := map[string]string{"quote_id": quote["id"].(string), "order_ref": "bound"}
	call(api+"/intents", key, "sub", map[string]string{"quote_id": store["quote_id"], "order_ref": "bound", "destination": "sandbox:usdc:other"}).expect(t, 400)
	intent := call(api+"/intents", key, "sub", store).object(t, 201)["id"].(string)
	f.exec(t, "UPDATE spend_quotes SET expires_at=now()-interval '1 second' WHERE id=$1", store["quote_id"])
	call(base+"/intents/"+intent+"/approve", f.admin, "", map[string]any{}).expect(t, 409)
	app := server{db: f.db}
	if err := app.processSpend(t.Context()); err != nil {
		t.Fatal(err)
	}
	report := f.call(0, "GET", api+"/intents/"+intent, key, "", "").object(t, 200)
	if report["state"] != "cancelled" || len(report["attempts"].([]any)) != 0 {
		t.Fatal("expired quote dispatched")
	}
}

func TestSandboxSpendProofBinding(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	terms := sandboxTerms(spendInstruction{Rail: "stablecoin", Intent: "purchase", Attempt: "attempt", Account: "wallet", Destination: "sandbox:usdc:tools", Amount: 50})
	sig := ed25519.Sign(priv, terms.bytes())
	if err := validateSandboxSpend(pub, sig, terms); err != nil {
		t.Fatal(err)
	}
	for field, alter := range map[string]func(*sandboxSpendTerms){
		"amount": func(t *sandboxSpendTerms) { t.Atomic++ }, "destination": func(t *sandboxSpendTerms) { t.Destination += "x" },
		"network": func(t *sandboxSpendTerms) { t.Network += "x" }, "asset": func(t *sandboxSpendTerms) { t.Asset += "x" },
		"attempt": func(t *sandboxSpendTerms) { t.Attempt += "x" }, "account": func(t *sandboxSpendTerms) { t.Account += "x" },
		"intent": func(t *sandboxSpendTerms) { t.Intent += "x" }, "rail": func(t *sandboxSpendTerms) { t.Kind = "card" },
	} {
		changed := terms
		alter(&changed)
		if validateSandboxSpend(pub, sig, changed) == nil {
			t.Errorf("accepted modified %s", field)
		}
	}
}
