package main

import (
	"flowxpay.local/platform/migrations"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestOperationsEvidence(t *testing.T) {
	f := newControlsFixture(t)
	const keys = "/sandbox/workspace/api-keys/insights"
	issue := func(session string) map[string]any {
		return f.call(0, "POST", keys, session, "", `{"label":"support"}`).object(t, 201)
	}
	f.call(0, "POST", keys, f.viewer, "", `{"label":"support"}`).expect(t, 403)
	key := issue(f.admin)
	token := key["secret"].(string)
	foreign := issue(f.otherMerchant)["secret"].(string)
	const journal = "/v1/insights/balances?account=default_M10028_mock_card&currency=USD"
	balance := func() map[string]any { return f.call(0, "GET", journal, token, "", "").object(t, 200) }
	opening := balance()
	if opening["matches_live"] != true || len(opening["entries"].([]any)) != 1 {
		t.Fatal("missing opening")
	}
	f.exec(t, `UPDATE sandbox_payout_accounts SET available_minor=available_minor-1 WHERE account_id='default_M10028_mock_card'`)
	if err := migrations.Apply(t.Context(), f.db); err != nil {
		t.Fatal(err)
	}
	after := balance()
	if after["matches_live"] != true || len(after["entries"].([]any)) != 2 {
		t.Fatal("journal no longer agrees or opening duplicated", after)
	}
	f.call(1, "GET", journal, foreign, "", "").expect(t, 404)
	f.call(0, "POST", "/v1/payments", token, "x", "{}").expect(t, 401)
	f.call(0, "POST", "/v1/service/webhooks/x/replay", token, "x", "{}").expect(t, 401)
	f.call(0, "GET", "/v1/insights/webhooks", f.legacy, "", "").expect(t, 401)
	f.call(0, "GET", "/v1/insights/webhooks", token, "", "").expect(t, 200)
	f.exec(t, `INSERT INTO payments(id,merchant_id,merchant_reference,idempotency_key,request_hash,market,currency,method,amount_minor,status,route,check_attempts,next_check_at,last_check_at)
 VALUES('evidence-order','M10028','ref-evidence','key-evidence','fixture','US','USD','card',100,'pending_confirmation','mock_card',8,NULL,now())`)
	const queue = "/v1/insights/recovery?mode=manual"
	read := f.call(1, "GET", queue, token, "", "")
	read.expect(t, 200)
	if !strings.Contains(read.body, "checks_exhausted") {
		t.Fatal(read.body)
	}
	if strings.Contains(f.call(1, "GET", queue, foreign, "", "").body, "evidence-order") {
		t.Fatal("foreign order")
	}
	const ops = "/sandbox/ops/merchants/M10028/recovery/collection/evidence-order"
	const claim = `{"action":"claim","request_id":"88888888-0000-4000-8000-000000000101"}`
	f.call(0, "POST", ops, f.observer, "", claim).expect(t, 403)
	for i, r := range raceWorkspaceControl(func(i int) controlsResult { return f.call(i, "POST", ops, f.ops, "", claim) }) {
		if r.status != 201 && r.status != 200 {
			t.Fatal(i, r.status)
		}
	}
	f.call(1, "POST", ops, f.approver, "", strings.Replace(claim, "101", "103", 1)).expect(t, 409)
	note := `{"action":"note","note":"local investigation","request_id":"88888888-0000-4000-8000-000000000102"}`
	f.call(0, "POST", ops, f.ops, "", note).expect(t, 201)
	if strings.Contains(f.call(1, "GET", queue, token, "", "").body, "local investigation") {
		t.Fatal("private notes leaked")
	}
	f.call(0, "POST", ops, f.ops, "", strings.Replace(strings.Replace(claim, "claim", "release", 1), "101", "104", 1)).expect(t, 201)
	r := f.call(0, "GET", "/sandbox/ops/merchants/M10028/recovery?id=evidence-order", f.observer, "", "")
	r.expect(t, 200)
	if !strings.Contains(r.body, "local investigation") {
		t.Fatal("missing history")
	}
	f.exec(t, "UPDATE payments SET status='failed' WHERE id='evidence-order'")
	f.call(0, "POST", ops, f.ops, "", strings.Replace(claim, "101", "105", 1)).expect(t, 409)
	f.call(0, "POST", fmt.Sprintf("%s/%s/revoke", keys, key["id"]), f.admin, "", "{}").expect(t, 200)
	f.call(1, "GET", journal, token, "", "").expect(t, 401)
}

func verifyJournalFlows(t *testing.T, f controlsFixture, id string, want map[string][3]int64) {
	t.Helper()
	rows, err := f.db.Query("SELECT kind,available_delta,reserved_delta,settlement_held_delta FROM sandbox_balance_journal WHERE reference=$1", id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string][3]int64{}
	for rows.Next() {
		var k string
		var a [3]int64
		if err := rows.Scan(&k, &a[0], &a[1], &a[2]); err != nil {
			t.Fatal(err)
		}
		if _, exists := got[k]; exists {
			t.Fatal("duplicated movement", k)
		}
		got[k] = a
	}
	if rows.Err() != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("journal %v want %v", got, want)
	}
}

func TestJournalCoverageAndPaging(t *testing.T) {
	f := newControlsFixture(t)
	const path = "/sandbox/ops/merchants/M10028/balance-journal?account=default_M10028_mock_card&currency=USD"
	get := func(filter string) map[string]any {
		return f.call(0, "GET", path+filter, f.observer, "", "").object(t, 200)
	}
	if h := get("&day=2000-01-01"); h["opening"] != nil || h["coverage"] != "before_coverage" {
		t.Fatal("invented history", h)
	}
	if h := get("&day=2999-01-01"); h["closing"] != nil || h["coverage"] != "future" {
		t.Fatal("invented forecast", h)
	}
	f.exec(t, `DO $$ BEGIN FOR i IN 1..101 LOOP UPDATE sandbox_payout_accounts SET available_minor=available_minor-1 WHERE account_id='default_M10028_mock_card'; END LOOP; END $$`)
	d := get("")
	if d["next_cursor"] == nil || len(d["entries"].([]any)) != 100 || d["matches_live"] != true {
		t.Fatal("wrong first page")
	}
	if d["opening"].([]any)[0] != "1000000" || d["movement"].([]any)[0] != "-101" || d["closing"].([]any)[0] != "999899" {
		t.Fatal("incorrect rollup", d["opening"], d["movement"], d["closing"])
	}
	if ref := get("&reference=unknown-order"); len(ref["entries"].([]any)) != 0 || !reflect.DeepEqual(ref["closing"], d["closing"]) {
		t.Fatal("reference changed account totals")
	}

	rest := get("&after=" + d["next_cursor"].(string))
	if len(rest["entries"].([]any)) != 2 || rest["next_cursor"] != nil || !reflect.DeepEqual(d["closing"], rest["closing"]) {
		t.Fatal("wrong second page")
	}
	tx, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("UPDATE sandbox_payout_accounts SET available_minor=0 WHERE account_id='default_M10028_mock_card'"); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if last := get(""); !reflect.DeepEqual(last, d) {
		t.Fatal("rolled back change advanced journal")
	}
}

func TestJournalExistingStatementOnlyAccount(t *testing.T) {
	f := newControlsFixture(t)
	f.exec(t, "DROP TRIGGER journal_settlement ON sandbox_settlement_requests")
	f.exec(t, `INSERT INTO sandbox_channel_accounts(id,merchant_id,site_id,provider) VALUES ('preupgrade-in','M10028','default_M10028','mock_card')`)
	const ref = "88888888-0000-4000-8000-000000000111"
	f.exec(t, `INSERT INTO sandbox_settlement_requests(id,merchant_id,account_id,currency,request_key,source_minor,requested_currency,network,recipient,payout_pool_reserved,phase) VALUES($1,'M10028','preupgrade-in','USD',$1,70,'USD','sandbox','sandbox-recipient',false,'requested')`, ref)
	for i := 0; i < 2; i++ {
		if err := migrations.Apply(t.Context(), f.db); err != nil {
			t.Fatal(err)
		}
	}
	const journal = "/sandbox/ops/merchants/M10028/balance-journal?account=preupgrade-in&currency=USD"
	before := f.call(0, "GET", journal, f.observer, "", "").object(t, 200)
	if before["has_payout_pool"] != false || before["matches_live"] != true || before["opening"].([]any)[2] != "70" || len(before["entries"].([]any)) != 1 {
		t.Fatal("wrong legacy opening", before)
	}
	body := fmt.Sprintf(`{"action":"cancel","merchant_id":"M10028","batch_id":"%s","reason":"sandbox release"}`, ref)
	for i := 0; i < 2; i++ {
		f.call(i, "POST", "/sandbox/ops/settlement-requests", f.ops, "", body).expect(t, 200)
	}
	after := f.call(0, "GET", journal, f.ops, "", "").object(t, 200)
	if after["matches_live"] != true || after["closing"].([]any)[2] != "0" || len(after["entries"].([]any)) != 2 {
		t.Fatal("wrong released balance", after)
	}
	verifyJournalFlows(t, f, ref, map[string][3]int64{"settlement_cancelled": {0, 0, -70}})
}
