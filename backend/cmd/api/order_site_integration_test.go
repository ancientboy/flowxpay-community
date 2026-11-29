package main

import (
	"fmt"
	"testing"

	"flowxpay.local/platform/migrations"
)

func TestOptionalOrderSiteAttribution(t *testing.T) {
	f := newControlsFixture(t)
	const site = "default_M10028"
	const payouts = "/v1/service/payouts"
	token := f.call(0, "POST", "/sandbox/ops/merchants/M10028/api-keys", f.ops, "",
		`{"label":"site-test","service":{"member_id":"control-operator","payouts":true}}`).object(t, 201)["secret"].(string)
	f.exec(t, `INSERT INTO sandbox_payout_recipients(id,merchant_id,request_key,recipient_type,test_suffix) VALUES('site-rec','M10028','site-rec','pix','1234')`)
	f.exec(t, `INSERT INTO merchant_sites(id,merchant_id,name) VALUES('other-store','M10028','Other store')`)
	for _, api := range []struct {
		path, token, fields string
		foreign, mismatch   int
	}{
		{"/v1/payments", f.legacy, `"market":"BR","currency":"BRL","method":"pix"`, 404, 400},
		{payouts, token, `"currency":"BRL","account_id":"default_M10028_mock_pix","recipient_id":"site-rec"`, 422, 422},
	} {
		t.Run(api.path, func(t *testing.T) {
			create := func(ref, scope string) controlsResult {
				field := ""
				if scope != "" {
					field = fmt.Sprintf(`,"site_id":%q`, scope)
				}
				return f.call(0, "POST", api.path, api.token, ref, fmt.Sprintf(`{"merchant_reference":%q,"amount_minor":100,%s%s}`, ref, api.fields, field))
			}
			check := func(row map[string]any, scope string) {
				t.Helper()
				got, present := row["site_id"]
				if present != (scope != "") || (present && got != scope) {
					t.Fatalf("requested site %q, recorded %v", scope, got)
				}
			}
			for _, scope := range []string{"", site} {
				ref := "scope-" + scope
				row := create(ref, scope).object(t, 201)
				check(row, scope)
				id := row["id"].(string)
				check(f.call(1, "GET", api.path+"/"+id, api.token, "", "").object(t, 200), scope)
				check(create(ref, scope).object(t, 200), scope)
				other := site
				if scope != "" {
					other = ""
				}
				create(ref, other).expect(t, 409)
				reports := pricingRows(t, f.call(0, "GET", "/sandbox/ops/merchants/M10028/order-fees?site_id="+site+"&reference="+id, f.ops, "", ""))
				if (len(reports) == 1) != (scope != "") {
					t.Fatalf("unexpected site report for %s: %v", id, reports)
				}
			}
			create("wrong-owner", "default_M20029").expect(t, api.foreign)
			create("wrong-product", "other-store").expect(t, api.mismatch)
		})
	}
	// Simulate the previous schema with an untagged collection and payout,
	// then run the normal boot migrations twice.
	f.exec(t, "ALTER TABLE payments DROP COLUMN site_id")
	f.exec(t, "ALTER TABLE sandbox_payouts DROP COLUMN site_id, DROP COLUMN legacy_report_site_id")
	for range 2 {
		if err := migrations.Apply(t.Context(), f.db); err != nil {
			t.Fatal(err)
		}
	}
	rows := pricingRows(t, f.call(0, "GET", "/sandbox/ops/merchants/M10028/order-fees?site_id="+site+"&reference=scope-", f.ops, "", ""))
	if len(rows) != 2 {
		t.Fatalf("legacy site reports after upgrade: %v", rows)
	}
	f.call(1, "POST", payouts, token, "scope-", `{"merchant_reference":"scope-","amount_minor":100,"currency":"BRL","account_id":"default_M10028_mock_pix","recipient_id":"site-rec"}`).expect(t, 200)
}
