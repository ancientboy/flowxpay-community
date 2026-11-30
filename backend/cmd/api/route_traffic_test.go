package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

type heldProbe struct {
	started chan struct{}
	release chan struct{}
}

func (p heldProbe) Create(ctx context.Context, input collectionInput) (collectionResult, error) {
	close(p.started)
	select {
	case <-p.release:
		return sandboxCollection{}.Create(ctx, input)
	case <-ctx.Done():
		return collectionResult{}, ctx.Err()
	}
}

func TestRouteTrafficControlAndProbe(t *testing.T) {
	f := newControlsFixture(t)
	const primary = "default_M10028_mock_in_redirect"
	const backup = "traffic-qr"
	f.exec(t, `INSERT INTO sandbox_channel_accounts(id,merchant_id,site_id,provider,routing_standby) VALUES('traffic-qr','M10028','default_M10028','mock_in_qr',true)`)
	routes := "/sandbox/ops/merchants/M10028/routes"
	id := f.call(0, "POST", routes, f.ops, "", `{"site_id":"default_M10028","account_id":"default_M10028_mock_in_redirect","backup_account_id":"traffic-qr","activate":true}`).object(t, 201)["id"].(string)
	traffic := routes + "/" + id + "/traffic"
	order := func(i int, key string) controlsResult {
		return f.call(i, "POST", "/v1/payments", f.legacy, key, fmt.Sprintf(`{"merchant_reference":%q,"market":"IN","currency":"INR","method":"gateway","amount_minor":100}`, key))
	}
	check := func(p controlsResult, code int, account, reason string) {
		t.Helper()
		route := p.object(t, code)["route_snapshot"].(map[string]any)
		if route["account_id"] != account || route["selection_reason"] != reason {
			t.Fatalf("incorrect route: %v", route)
		}
	}
	check(order(0, "pre"), 201, primary, "configured_primary")
	f.call(1, "POST", traffic, f.observer, "", `{"primary_paused":true}`).expect(t, 403)
	f.call(1, "POST", traffic, f.ops, "", `{}`).expect(t, 400)
	for range 2 {
		f.call(1, "POST", traffic, f.ops, "", `{"primary_paused":true}`).expect(t, 200)
	}
	check(order(0, "post"), 201, backup, "operator_pause")
	check(order(0, "pre"), 200, primary, "configured_primary")
	f.call(1, "POST", traffic, f.ops, "", `{"primary_paused":false}`).expect(t, 200)
	h := heldProbe{make(chan struct{}), make(chan struct{})}
	f.instances[0] = (&server{db: f.db, merchants: [2]sandboxMerchant{{ID: "M10028", Key: f.legacy}}, collection: h, collectionTimeout: 10 * time.Second}).routes()
	finished := make(chan controlsResult, 1)
	go func() { finished <- order(0, "probe") }()
	select {
	case <-h.started:
	case <-time.After(5 * time.Second):
		t.Fatal("probe did not start")
	}
	check(order(1, "while-probing"), 201, backup, "primary_cooldown")
	close(h.release)
	check(<-finished, 201, primary, "recovery_probe")
	check(order(1, "restored"), 201, primary, "configured_primary")
	// Prime the same second's allowance; repeating across a second boundary is harmless.
	f.exec(t, `UPDATE sandbox_channel_accounts SET requests_per_second=1 WHERE id='default_M10028_mock_in_redirect'`)
	for n := range 4 {
		f.exec(t, `UPDATE sandbox_channel_rate SET window_start=date_trunc('second',clock_timestamp()),attempts=1 WHERE account_id='default_M10028_mock_in_redirect'`)
		key := fmt.Sprintf("overflow-%d", n)
		item := order(1, key).object(t, 201)
		if item["route_snapshot"].(map[string]any)["selection_reason"] == "primary_capacity" {
			check(order(1, key), 200, backup, "primary_capacity")
			return
		}
	}
	t.Fatal("capacity did not spill over")
}
