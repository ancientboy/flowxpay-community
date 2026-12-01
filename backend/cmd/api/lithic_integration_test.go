package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type lithicTestTransport func(*http.Request) (*http.Response, error)

func (f lithicTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The provider accepts each operation, then the network loses its response.
// A restarted worker must discover the original records without another POST.
func TestLithicLostResponses(t *testing.T) {
	f := newControlsFixture(t)
	t.Setenv("FLOWXPAY_LITHIC_MERCHANT_ID", "M10028")
	t.Setenv("FLOWXPAY_LITHIC_SANDBOX_KEY", "fixture-only")
	const root = "/sandbox/workspace/agent-pay"
	call := func(path, token string, v any) controlsResult {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return f.call(0, "POST", path, token, newResourceID("key_"), string(b))
	}
	call(root+"/accounts", f.otherMerchant, map[string]string{"provider": lithicProvider}).expect(t, 400)
	acc := call(root+"/accounts", f.admin, map[string]string{"provider": lithicProvider}).object(t, 200)["id"]
	g := call(root+"/grants", f.admin, map[string]any{"accounts": []any{acc}, "label": "test grant", "payees": []string{"reports.example"}, "monthly": 1200, "per_order": 1200, "approval_above": 1200, "can_pay": true, "expires_at": time.Now().Add(time.Hour)}).object(t, 201)
	key := g["secret"].(string)
	q := call("/v1/agent-pay/quotes", key, map[string]string{"offer": "report", "rail": "card"}).object(t, 200)
	id := call("/v1/agent-pay/intents", key, map[string]any{"quote_id": q["id"], "order_ref": "lost-reply"}).object(t, 201)["id"].(string)
	const card = "00000000-0000-4000-8000-000000000001"
	const purchase = "00000000-0000-4000-8000-000000000002"
	const refund = "00000000-0000-4000-8000-000000000003"
	calls := map[string]int{}
	var cardData map[string]any
	var charge, credit map[string]any
	old := lithicHTTP
	t.Cleanup(func() { lithicHTTP = old })
	lithicHTTP = &http.Client{Transport: lithicTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "sandbox.lithic.com" || r.Header.Get("Authorization") != "fixture-only" {
			t.Fatal("wrong provider routing")
		}
		path := strings.TrimPrefix(r.URL.Path, "/v1/")
		var out any
		if r.Method == "PATCH" && path == "cards/"+card {
			calls["close"]++
			if calls["close"] > 1 {
				t.Fatal("duplicate card close")
			}
			cardData["state"] = "CLOSED"
			return nil, io.ErrUnexpectedEOF
		}
		if r.Method == "POST" {
			calls[path]++
			if calls[path] > 1 || r.Header.Get("Idempotency-Key") == "" {
				t.Fatal("duplicate or unkeyed send", path)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			event := func(kind string, n int) map[string]any {
				return map[string]any{"type": kind, "amount": n, "result": "APPROVED"}
			}
			settlement := func(n int) map[string]any {
				return map[string]any{"settlement": map[string]any{"amount": n, "currency": "USD"}}
			}
			switch path {
			case "cards":
				cardData = body
				cardData["token"] = card
				cardData["pan"] = strings.Repeat("0", 16)
				cardData["state"] = "OPEN"
			case "simulate/authorize":
				charge = map[string]any{"token": purchase, "card_token": card, "merchant_currency": "USD", "amount": 1200, "result": "APPROVED", "status": "PENDING", "merchant": map[string]any{"acceptor_id": body["merchant_acceptor_id"], "descriptor": body["descriptor"]}, "events": []any{event("AUTHORIZATION", 1200)}}
				// The sandbox can report OPEN even after accepting a single-use charge.
			case "simulate/clearing":
				if body["token"] != purchase {
					t.Fatal("cleared wrong transaction")
				}
				charge["status"] = "SETTLED"
				charge["amounts"] = settlement(-1200)
				charge["events"] = []any{event("CLEARING", 1200)}
			case "simulate/return":
				credit = map[string]any{"token": refund, "card_token": card, "merchant_currency": "USD", "amount": -1200, "result": "APPROVED", "status": "SETTLED", "merchant": map[string]any{"descriptor": body["descriptor"]}, "amounts": settlement(1200), "events": []any{event("RETURN", -1200)}}
			default:
				t.Fatal("unexpected mutation", path)
			}
			return nil, io.ErrUnexpectedEOF
		}
		switch path {
		case "cards":
			out = map[string]any{"data": []any{cardData}}
		case "cards/" + card:
			out = cardData
		case "transactions":
			if r.URL.Query().Get("card_token") != card {
				t.Fatal("lookup not scoped to original card")
			}
			rows := []any{charge}
			if credit != nil {
				rows = append(rows, credit)
			}
			out = map[string]any{"data": rows}
		case "transactions/" + purchase:
			out = charge
		default:
			t.Fatal("unexpected lookup", path)
		}
		raw, _ := json.Marshal(out)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})}
	tick := func(want string) {
		t.Helper()
		for range 20 {
			app := server{db: f.db}
			if err := app.processSpend(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.exec(t, "UPDATE spend_lithic_jobs SET next_check=now() WHERE intent_id=$1", id)
			if err := app.processLithic(t.Context()); err != nil && err != errLithicLookup {
				t.Fatal(err)
			}
			var state string
			if err := f.db.QueryRow("SELECT state FROM spend_intents WHERE id=$1", id).Scan(&state); err != nil {
				t.Fatal(err)
			}
			if state == want {
				return
			}
		}
		t.Fatal("did not reconcile", want)
	}
	tick("succeeded")
	for range 2 {
		call(root+"/intents/"+id+"/refund", f.admin, map[string]any{}).expect(t, 200)
	}
	tick("refunded")
	o := f.call(0, "GET", "/v1/agent-pay/intents/"+id, key, "", "").object(t, 200)
	if o["receipt"] != purchase || o["refund_receipt"] != refund || o["provider_phase"] != "done" || len(o["attempts"].([]any)) != 1 {
		t.Fatal("unbound external evidence")
	}
}
