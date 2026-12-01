package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const lithicProvider = "lithic_sandbox"
const lithicOrigin = "https://sandbox.lithic.com/v1/"

var lithicHTTP = &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var lithicUUID = regexp.MustCompile("^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")
var errLithicLookup = errors.New("Lithic sandbox observation unavailable")

func lithicEnabled(merchant string) bool {
	return merchant != "" && merchant == os.Getenv("FLOWXPAY_LITHIC_MERCHANT_ID") && os.Getenv("FLOWXPAY_LITHIC_SANDBOX_KEY") != ""
}

func lithicRequest(ctx context.Context, method, path string, body any, key string, out any) error {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, lithicOrigin+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", os.Getenv("FLOWXPAY_LITHIC_SANDBOX_KEY"))
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := lithicHTTP.Do(req)
	if err != nil {
		return errLithicLookup
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errLithicLookup
	}
	if out != nil {
		if err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
			return errLithicLookup
		}
	}
	return nil
}

type lithicCard struct {
	Token, Memo, PAN, Type, State string
	Limit                         int64  `json:"spend_limit"`
	Duration                      string `json:"spend_limit_duration"`
}
type lithicMoney struct {
	Amount   int64
	Currency string
}
type lithicTransaction struct {
	Token, Status, Result string
	Card                  string `json:"card_token"`
	Amount                int64
	Merchant              struct {
		Acceptor   string `json:"acceptor_id"`
		Descriptor string
	}
	Currency string `json:"merchant_currency"`
	Amounts  struct{ Settlement lithicMoney }
	Events   []struct {
		Type, Result string
		Amount       int64
	}
}

func lithicLabel(value string) string {
	digest := sha256.Sum256([]byte(value))
	return "FX" + strings.ToUpper(hex.EncodeToString(digest[:6]))
}
func (j lithicJob) cardMatches(c lithicCard) bool {
	return lithicUUID.MatchString(c.Token) && c.Memo == j.Attempt && c.Type == "SINGLE_USE" && c.Duration == "FOREVER" && c.Limit == j.Amount
}
func (j lithicJob) matches(t lithicTransaction, refund bool) bool {
	if t.Card != j.Card || !lithicUUID.MatchString(t.Token) || t.Currency != "USD" || t.Merchant.Descriptor != lithicLabel(j.Attempt) {
		return false
	}
	if refund {
		return t.Amount == -j.Amount
	}
	return t.Amount == j.Amount && t.Merchant.Acceptor == lithicLabel(j.Destination)
}
func (j lithicJob) settled(t lithicTransaction, refund bool) bool {
	if !j.matches(t, refund) || t.Status != "SETTLED" || t.Result != "APPROVED" || t.Amounts.Settlement.Currency != "USD" || t.Amounts.Settlement.Amount != -t.Amount {
		return false
	}
	kind := "CLEARING"
	if refund {
		kind = "RETURN"
	}
	return t.hasEvent(kind, t.Amount)
}
func (t lithicTransaction) hasEvent(kind string, amount int64) bool {
	for _, event := range t.Events {
		if event.Type == kind && event.Result == "APPROVED" && event.Amount == amount {
			return true
		}
	}
	return false
}
func (j lithicJob) readCard(ctx context.Context) (lithicCard, error) {
	var c lithicCard
	if !lithicUUID.MatchString(j.Card) {
		return c, errLithicLookup
	}
	err := lithicRequest(ctx, "GET", "cards/"+j.Card, nil, "", &c)
	if err == nil && (!j.cardMatches(c) || c.Token != j.Card) {
		err = errLithicLookup
	}
	return c, err
}

// Each attempt has its own card. A lost submission response can be recovered
// using the issuer's card-scoped history without replaying the charge.
func (j lithicJob) observation(ctx context.Context, refund bool) (lithicTransaction, bool, error) {
	var t lithicTransaction
	token := j.Purchase
	if refund {
		token = j.Return
	}
	if token != "" {
		if !lithicUUID.MatchString(token) {
			return t, false, errLithicLookup
		}
		err := lithicRequest(ctx, "GET", "transactions/"+token, nil, "", &t)
		return t, err == nil && t.Token == token, err
	}
	var page struct {
		Data []lithicTransaction
		More bool `json:"has_more"`
	}
	err := lithicRequest(ctx, "GET", "transactions?card_token="+url.QueryEscape(j.Card)+"&page_size=100", nil, "", &page)
	if err != nil || page.More {
		return t, false, errLithicLookup
	}
	found := false
	for _, v := range page.Data {
		if j.matches(v, refund) {
			if found {
				return t, false, errLithicLookup
			}
			t = v
			found = true
		}
	}
	return t, found, nil
}
