package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMerchantServiceIsolationAndReplay(t *testing.T) {
	var hits atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if string(raw) != "{}" || r.Header.Get("FlowXPay-Event-ID") != "svc-event" {
			t.Error("webhook payload or identity changed")
		}
		if hits.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	}))
	defer receiver.Close()
	cfg := eventConfig{webhookRoot: []byte(strings.Repeat("k", 32)), destinations: map[string]string{"M10028": receiver.URL + "/hook"}}
	f := newControlsFixtureWithEvents(t, cfg)
	const keys = "/sandbox/ops/merchants/M10028/api-keys"
	const service = "/v1/service/"
	issue := func(label, scopes string) map[string]any {
		return f.call(0, "POST", keys, f.ops, "", fmt.Sprintf(`{"label":%q,"service":{"member_id":"control-operator",%s}}`, label, scopes)).object(t, 201)
	}
	k := issue("service", `"payouts":true,"webhooks":true,"settlements":true`)
	token := k["secret"].(string)
	for _, auth := range []string{f.legacy, f.secondary, issue("delivery", `"webhooks":true`)["secret"].(string)} {
		f.call(0, "GET", service+"payouts", auth, "", "").expect(t, 403)
	}
	f.call(0, "GET", service+"payouts", f.admin, "", "").expect(t, 401)
	f.exec(t, `INSERT INTO sandbox_payout_recipients(id,merchant_id,request_key,recipient_type,test_suffix) VALUES('svc-recipient','M10028','svc-recipient','pix','1234')`)
	const draft = `{"merchant_reference":"server-ref","account_id":"default_M10028_mock_pix","recipient_id":"svc-recipient","currency":"BRL","amount_minor":100}`
	results := raceWorkspaceControl(func(i int) controlsResult { return f.call(i, "POST", service+"payouts", token, "service-draft", draft) })
	var id string
	for _, v := range results {
		if v.status != 200 && v.status != 201 {
			t.Fatalf("draft: %v", v)
		}
		p := v.object(t, v.status)
		if p["status"] != "draft" || (id != "" && p["id"] != id) {
			t.Fatal("draft replay mismatch")
		}
		id = p["id"].(string)
	}
	f.call(1, "GET", service+"payouts/"+id, token, "", "").expect(t, 200)
	f.call(1, "POST", "/v1/payouts/"+id+"/approve", token, "", "{}").expect(t, 401)
	f.call(0, "POST", service+"settlements", token, "s", `{"action":"approve"}`).expect(t, 403)
	f.call(0, "POST", service+"settlements", token, "s", `{"action":"submit","request_id":"different"}`).expect(t, 400)
	f.call(0, "GET", service+"settlements?part=accounts", token, "", "").expect(t, 200)
	f.exec(t, `INSERT INTO collection_outbox(id,merchant_id,payout_id,subject_id,payload,destination,state,attempts) VALUES ('svc-event','M10028',$1,$1,'{}',$2,'failed',5)`, id, receiver.URL+"/hook")
	const replay = service + "webhooks/svc-event/replay"
	f.call(0, "POST", replay, token, "replay-1", "{}").expect(t, 202)
	f.call(1, "POST", replay, token, "replay-1", "{}").expect(t, 200)
	f.call(1, "POST", replay, token, "replay-2", "{}").expect(t, 409)
	var attempts, start int
	if err := f.db.QueryRow("SELECT attempts,retry_start FROM collection_outbox WHERE id='svc-event'").Scan(&attempts, &start); err != nil || attempts != 5 || start != 5 {
		t.Fatal("attempt history changed", err)
	}
	f.call(1, "GET", service+"webhooks?id=svc-event", token, "", "").expect(t, 200)
	app := &server{db: f.db, events: cfg}
	if err := app.deliverWebhook(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.exec(t, "UPDATE collection_outbox SET next_attempt_at=now() WHERE id='svc-event' AND state='pending'")
	if err := app.deliverWebhook(t.Context()); err != nil {
		t.Fatal(err)
	}
	var delivered bool
	if err := f.db.QueryRow("SELECT delivered_at IS NOT NULL AND state='delivered' AND attempts=7 FROM collection_outbox WHERE id='svc-event'").Scan(&delivered); err != nil || !delivered || hits.Load() != 2 {
		t.Fatal("manual replay retry cycle did not deliver", err)
	}
	type deliveryEvidence struct {
		Attempt int    `json:"attempt"`
		Status  int    `json:"http_status"`
		Outcome string `json:"outcome"`
	}
	type deliveryRecord struct {
		Recent []deliveryEvidence `json:"recent_attempts"`
	}
	var merchantDelivery []deliveryRecord
	read := f.call(0, "GET", service+"webhooks?id=svc-event", token, "", "")
	read.expect(t, 200)
	if err := json.Unmarshal([]byte(read.body), &merchantDelivery); err != nil || len(merchantDelivery) != 1 {
		t.Fatalf("merchant delivery evidence missing: %v", err)
	}
	trace := f.call(1, "GET", "/sandbox/ops/order-timeline/payout/"+id, f.ops, "", "")
	trace.expect(t, 200)
	var timeline struct {
		Notifications []deliveryRecord `json:"notifications"`
	}
	if err := json.Unmarshal([]byte(trace.body), &timeline); err != nil || len(timeline.Notifications) != 1 {
		t.Fatalf("operator evidence missing: %v", err)
	}
	want := []deliveryEvidence{{7, 204, "acknowledged"}, {6, 503, "http_error"}}
	if !reflect.DeepEqual(merchantDelivery[0].Recent, want) || !reflect.DeepEqual(timeline.Notifications[0].Recent, want) {
		t.Fatalf("unexpected attempt histories: %+v / %+v", merchantDelivery, timeline.Notifications)
	}
	other := f.call(0, "POST", "/sandbox/ops/merchants/M20029/api-keys", f.ops, "", `{"label":"foreign service","service":{"member_id":"control-other","payouts":true}}`)
	other.expect(t, 404) // only an operator from this merchant can be bound
	f.exec(t, "INSERT INTO merchant_members (id,merchant_id,name,role) VALUES ('foreign-op','M20029','foreign-op','operator')")
	foreign := f.call(0, "POST", "/sandbox/ops/merchants/M20029/api-keys", f.ops, "", `{"label":"foreign service","service":{"member_id":"foreign-op","payouts":true,"webhooks":true}}`).object(t, 201)["secret"].(string)
	f.call(0, "GET", service+"payouts/"+id, foreign, "", "").expect(t, 404)
	f.call(0, "POST", replay, foreign, "k", "{}").expect(t, 404)
	qs := f.call(0, "GET", "/sandbox/ops/order-exceptions?merchant=M20029", f.observer, "", "")
	qs.expect(t, 200)
	if strings.Contains(qs.body, "M10028") {
		t.Fatal("exception filter leaked another merchant")
	}
	f.call(1, "GET", "/sandbox/ops/order-exceptions", token, "", "").expect(t, 401)
	f.call(1, "GET", "/v1/capabilities", token, "", "").object(t, 200)
	testMerchantSDKs(t, f, token, id)
	f.call(0, "POST", keys+"/"+k["id"].(string)+"/revoke", f.ops, "", "").expect(t, 200)
	f.call(1, "GET", service+"payouts", token, "", "").expect(t, 401)
}

type offlineCollection struct{}

func (offlineCollection) Create(context.Context, collectionInput) (collectionResult, error) {
	return collectionResult{}, errors.New("sandbox transport unavailable")
}

func TestNewOrderOnlyCollectionFallback(t *testing.T) {
	f := newControlsFixture(t)
	const primary = "default_M10028_mock_in_redirect"
	f.exec(t, `INSERT INTO sandbox_channel_accounts(id,merchant_id,site_id,provider,routing_standby) VALUES('fallback-qr','M10028','default_M10028','mock_in_qr',true)`)
	const routes = "/sandbox/ops/merchants/M10028/routes"
	f.call(0, "POST", routes, f.ops, "", `{"site_id":"default_M10028","account_id":"default_M10028_mock_in_redirect","backup_account_id":"default_M10028_mock_pix","activate":true}`).expect(t, 409)
	f.call(0, "POST", routes, f.ops, "", `{"site_id":"default_M10028","account_id":"default_M10028_mock_in_redirect","backup_account_id":"fallback-qr","activate":true}`).expect(t, 201)
	f.instances[0] = (&server{db: f.db, merchants: [2]sandboxMerchant{{ID: "M10028", Key: f.legacy}}, collection: offlineCollection{}}).routes()
	pay := func(i int, key string, code int) map[string]any {
		return f.call(i, "POST", "/v1/payments", f.legacy, key, fmt.Sprintf(`{"merchant_reference":%q,"market":"IN","currency":"INR","method":"gateway","amount_minor":100}`, key)).object(t, code)
	}
	first := pay(0, "ambiguous-order", 201)
	if first["status"] != "pending_confirmation" {
		t.Fatalf("unknown outcome changed: %v", first)
	}
	next := pay(1, "next-order", 201)["route_snapshot"].(map[string]any)
	if next["account_id"] != "fallback-qr" || next["fallback_from"] != primary {
		t.Fatalf("missing fallback decision: %v", next)
	}
	old := pay(1, "ambiguous-order", 200)
	if old["id"] != first["id"] || old["route_snapshot"].(map[string]any)["account_id"] != primary {
		t.Fatal("original order changed route")
	}
	f.exec(t, `UPDATE collection_route_changes SET primary_unavailable_until=now()-interval '1 minute' WHERE account_id=$1`, primary)
	if pay(1, "after-cooldown", 201)["route_snapshot"].(map[string]any)["account_id"] != primary {
		t.Fatal("primary did not resume")
	}
}

// Exercise the source SDKs against the HTTP API when the corresponding runtime is present.
func testMerchantSDKs(t *testing.T, f controlsFixture, token, id string) {
	t.Helper()
	server := httptest.NewServer(f.instances[0])
	defer server.Close()
	dir, err := filepath.Abs("../../../sdk")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		exe  string
		args []string
	}{
		{"python3", []string{"-B", "-c", `from flowxpay import FlowXPay
import os
c=FlowXPay(os.environ["SDK_ORIGIN"],os.environ["SDK_TOKEN"])
assert c.capabilities()["service_permissions"]["payouts"]
assert c.payout(os.environ["SDK_ORDER"])["id"]==os.environ["SDK_ORDER"]
assert c.webhooks(id="svc-event")[0]["state"]=="delivered"
assert c.replay_webhook("svc-event","replay-1")["state"]=="delivered"`}},
		{"node", []string{"--input-type=module", "-e", `import {FlowXPay} from "./flowxpay.mjs"; import assert from "node:assert/strict";
const c=new FlowXPay(process.env.SDK_ORIGIN,process.env.SDK_TOKEN);
assert.equal((await c.capabilities()).service_permissions.payouts,true);
assert.equal((await c.payout(process.env.SDK_ORDER)).id,process.env.SDK_ORDER);
assert.equal((await c.webhooks({id:"svc-event"}))[0].state,"delivered");
assert.equal((await c.replayWebhook("svc-event","replay-1")).state,"delivered");`}},
	} {
		t.Run(test.exe, func(t *testing.T) {
			if _, err := exec.LookPath(test.exe); err != nil {
				t.Skip("SDK runtime unavailable")
			}
			cmd := exec.CommandContext(t.Context(), test.exe, test.args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "SDK_ORIGIN="+server.URL, "SDK_TOKEN="+token, "SDK_ORDER="+id)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("SDK integration failed: %v: %s", err, output)
			}
		})
	}
}
