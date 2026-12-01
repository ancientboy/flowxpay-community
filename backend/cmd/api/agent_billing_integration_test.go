package main

import (
	"encoding/csv"
	"flowxpay.local/platform/migrations"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAgentBilling(t *testing.T) {
	f := newControlsFixture(t)
	ctx := t.Context()
	merchant := "M10028"
	for _, pair := range [][2]string{{"acct", "sandbox_card_a"}, {"backup", "sandbox_card_b"}} {
		f.exec(t, `INSERT INTO spend_accounts(id,merchant_id,provider,opening_minor,created_by) VALUES($1,$2,$3,100000,'tester')`, pair[0], merchant, pair[1])
	}
	appSecret := map[string]string{}
	for _, a := range []string{"travel", "tools"} {
		token, digest := newAuthToken("fxapp_")
		appSecret[a] = token
		f.exec(t, `INSERT INTO spend_apps(id,merchant_id,name,secret_hash,accounts,payee,per_order,monthly,created_by) VALUES($1,$2,$1,$3,ARRAY['acct'],'reports.example',2000,4000,'tester')`, a, merchant, digest[:])
	}
	add := func(id, app, user string) {
		_, hash := newAuthToken("fxg_")
		f.exec(t, `INSERT INTO spend_grants(id,merchant_id,label,issue_key,key_hash,accounts,payees,per_order,monthly,approval_above,can_pay,expires_at,created_by) VALUES($1,$2,$1,$1,$3,ARRAY['acct'],ARRAY['reports.example'],2000,4000,2000,true,now()+interval '1 day','tester')`, "g"+id, merchant, hash[:])
		if app != "" {
			f.exec(t, `INSERT INTO spend_consents(id,merchant_id,app_id,user_ref,agent_name,request_key,verifier_hash,browser_hash,per_order,monthly,expires_at,decision,grant_expires_at,grant_id) VALUES($1,$2,$3,$4,'agent',$1,$5,$5,2000,4000,now(),'approved',now()+interval '1 day',$6)`, "c"+id, merchant, app, user, hash[:], "g"+id)
		}
		f.exec(t, `INSERT INTO spend_quotes(id,grant_id,request_key,request_hash,offer,payee,destination,rail,policy,amount,candidates,expires_at) VALUES($1,$2,'q','hash','report','reports.example','destination','card','priority',1200,'[]',now()+interval '1 hour')`, "q"+id, "g"+id)
		f.exec(t, `INSERT INTO spend_intents(id,merchant_id,grant_id,quote_id,order_ref,request_key,state,account_id,total,period) VALUES($1,$2,$3,$4,$5,'submit','queued','acct',1205,current_date)`, id, merchant, "g"+id, "q"+id, "="+id)
	}
	add("first", "travel", "alice")
	add("second", "travel", "bob")
	add("third", "tools", "alice")
	add("legacy", "", "")
	f.exec(t, `UPDATE spend_intents SET state='unknown' WHERE id='first'`)
	f.exec(t, `UPDATE spend_intents SET state='queued',total=1203,account_id='backup' WHERE id='first'`)
	f.exec(t, `UPDATE spend_intents SET state='succeeded',receipt='sale-first' WHERE id='first'`)
	f.exec(t, `UPDATE spend_intents SET state='succeeded',reason='refund pending' WHERE id='first'`)
	f.exec(t, `UPDATE spend_intents SET state='refunded',refund_receipt='return-first' WHERE id='first'`)
	f.exec(t, `UPDATE spend_intents SET state='failed' WHERE id='second'`)
	// Move the already recorded events onto either side of a UTC month boundary in this isolated fixture.
	f.exec(t, `UPDATE spend_bill_entries SET booked_at=CASE WHEN kind='refund' THEN '2020-02-01 00:00:00+00'::timestamptz ELSE '2020-01-31 23:59:59+00'::timestamptz END`)
	f.exec(t, `UPDATE spend_bill_migration SET started_at='2019-01-01Z'`)
	prod := "/v1/agent-pay/billing"
	ws := controlWorkspace + "/agent-pay/billing"
	load := func(path, token string) map[string]any { return f.call(0, "GET", path, token, "", "").object(t, 200) }
	summary := func(v map[string]any, purchase, fee, refund, net, hold float64) {
		t.Helper()
		s := v["summary"].(map[string]any)
		for k, want := range map[string]float64{"purchase_minor": purchase, "fee_minor": fee, "refund_minor": refund, "net_minor": net, "closing_hold_minor": hold} {
			if s[k] != want {
				t.Fatalf("%s got %v want %v", k, s[k], want)
			}
		}
	}
	a := load(prod+"?user_ref=alice&period=2020-01&limit=1", appSecret["travel"])
	summary(a, 1200, 3, 0, 1203, 0)
	summary(load(prod+"?user_ref=alice&period=2020-02", appSecret["travel"]), 0, 0, 1203, -1203, 0)
	summary(load(ws+"?period=2020-02", f.viewer), 0, 0, 1203, -1203, 2410)
	summary(load(ws+"?period=2020-01&app_id=travel&user_ref=alice", f.admin), 1200, 3, 0, 1203, 0)
	summary(load(prod+"?period=2020-01&user_ref=bob", appSecret["travel"]), 0, 0, 0, 0, 0)
	for _, bad := range []string{"?period=2020-01", "?user_ref=alice&app_id=tools", "?user_ref=alice&before=1", "?user_ref=alice&period=2020-33", "?user_ref=alice&limit=0"} {
		f.call(0, "GET", prod+bad, appSecret["travel"], "", "").expect(t, 400)
	}
	for _, key := range []string{f.admin, f.legacy} {
		f.call(0, "GET", prod+"?user_ref=alice", key, "", "").expect(t, 401)
	}
	load(prod+"/orders/first?user_ref=alice", appSecret["travel"])
	f.call(0, "GET", prod+"/orders/first?user_ref=alice", appSecret["tools"], "", "").expect(t, 404)
	f.call(0, "GET", prod+"/orders/first?user_ref=bob", appSecret["travel"], "", "").expect(t, 404)
	f.call(0, "GET", ws+"/orders/first", f.otherMerchant, "", "").expect(t, 404)
	// A later posting cannot change a pinned statement or appear on its subsequent pages.
	add("later", "travel", "alice")
	f.exec(t, `UPDATE spend_bill_entries SET booked_at='2020-01-31 23:59:59+00' WHERE intent_id='later'`)
	snapshot := a["snapshot"].(string)
	cursor := ""
	seen := map[string]bool{}
	for {
		path := prod + "?period=2020-01&user_ref=alice&limit=1&format=csv&snapshot=" + snapshot + cursor
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+appSecret["travel"])
		w := httptest.NewRecorder()
		f.instances[0].ServeHTTP(w, req)
		if w.Code != 200 || w.Header().Get("X-Bill-Snapshot") != snapshot {
			t.Fatal("CSV snapshot or response invalid")
		}
		all, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll()
		if err != nil || len(all) != 2 || all[1][4] != "'=first" || seen[all[1][0]] {
			t.Fatalf("exported page invalid: %v", err)
		}
		seen[all[1][0]] = true
		next := w.Header().Get("X-Next-After")
		if next == "" {
			break
		}
		cursor = "&before=" + next
	}
	if len(seen) != 3 {
		t.Fatal("CSV missed a posting")
	}
	summary(load(prod+"?period=2020-01&user_ref=alice&snapshot="+snapshot, appSecret["travel"]), 1200, 3, 0, 1203, 0)
	// Simulate upgrading data that pre-dates posting capture. A historic refund does not date the original charge.
	f.exec(t, `DELETE FROM spend_bill_entries`)
	f.exec(t, `DELETE FROM spend_bill_migration`)
	f.exec(t, `UPDATE spend_intents SET created_at='2020-01-01Z',updated_at='2020-02-01Z' WHERE id='first'`)
	if err := migrations.Apply(ctx, f.db); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, f.db); err != nil {
		t.Fatal(err)
	}
	u := load(prod+"?period=undated&user_ref=alice", appSecret["travel"])
	s := u["summary"].(map[string]any)
	if s["purchase_count"] != float64(1) || s["net_minor"] != float64(1203) || s["closing_hold_minor"] != nil {
		t.Fatal("incorrect legacy allocation")
	}
	v := load(prod+"?period=2020-02&user_ref=alice", appSecret["travel"])["summary"].(map[string]any)
	if v["possible_undated_purchases"] != float64(1) || v["refund_minor"] != float64(1203) || v["closing_hold_minor"] != nil {
		t.Fatal("legacy gap not disclosed")
	}
	current := time.Now().UTC().Format("2006-01")
	summary(load(fmt.Sprintf("%s?period=%s&user_ref=alice", prod, current), appSecret["travel"]), 0, 0, 0, 0, 1205)
}
