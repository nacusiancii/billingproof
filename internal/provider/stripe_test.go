package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nacusiancii/billingproof/internal/proxy"
)

func verifyStripeSig(t *testing.T, payload []byte, header, secret string) {
	t.Helper()
	var ts, v1 string
	for _, part := range strings.Split(header, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "t":
			ts = kv[1]
		case "v1":
			v1 = kv[1]
		}
	}
	if ts == "" || v1 == "" {
		t.Fatalf("malformed stripe signature header: %q", header)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(payload)
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(v1), []byte(expected)) {
		t.Fatalf("HMAC mismatch: got %q expected %q", v1, expected)
	}
}

func TestRegistryGetAndErrors(t *testing.T) {
	def, err := Get("")
	if err != nil {
		t.Fatalf("Get empty: %v", err)
	}
	if def.Name() != "stripe" {
		t.Fatalf("expected default provider stripe, got %q", def.Name())
	}

	stripeProv, err := Get("STRIPE")
	if err != nil || stripeProv.Name() != "stripe" {
		t.Fatalf("expected case-insensitive stripe lookup, got %v err=%v", stripeProv, err)
	}

	if _, err := Get("nonexistent"); err == nil {
		t.Fatalf("expected error for unknown provider")
	}
}

func TestStripeEventRoundTripAndErrors(t *testing.T) {
	prov := Default()
	canonicals := []CanonicalEvent{
		EventCheckoutCompleted,
		EventInvoicePaid,
		EventPaymentFailed,
		EventSubCanceled,
		EventSubUpdated,
	}
	for _, ev := range canonicals {
		wire := prov.EventName(ev)
		parsed, ok := prov.ParseEvent(" " + wire + " ")
		if !ok || parsed != ev {
			t.Fatalf("round-trip failed for %q -> %q -> (%q, %v)", ev, wire, parsed, ok)
		}
	}
	if _, ok := prov.ParseEvent("unknown.event"); ok {
		t.Fatalf("expected unknown.event to fail ParseEvent")
	}

	// Nil tenant & unsupported event / tamper errors
	if _, err := prov.BuildWebhook(WebhookRequest{Event: EventInvoicePaid}, nil, "whsec", 1000, nil); err == nil {
		t.Fatalf("expected error for nil tenant")
	}
	tenant := &TenantIDs{CustomerID: "cus_nilmap", SubscriptionID: "sub_1", InvoiceID: "in_1"}
	if _, err := prov.BuildWebhook(WebhookRequest{Event: EventInvoicePaid, ReplayKey: "k1"}, tenant, "whsec", 1000, nil); err != nil {
		t.Fatalf("expected nil ReplayEventIDs map to initialize lazily: %v", err)
	}
	if _, err := prov.BuildWebhook(WebhookRequest{Event: CanonicalEvent("bogus")}, tenant, "whsec", 1000, nil); err == nil {
		t.Fatalf("expected error for unsupported canonical event")
	}
	if _, err := prov.BuildWebhook(WebhookRequest{Event: EventInvoicePaid, TamperSignature: "bogus"}, tenant, "whsec", 1000, nil); err == nil {
		t.Fatalf("expected error for unsupported tamperSignature")
	}
}

func TestStripeProviderWebhookAndShadowProxyParity(t *testing.T) {
	prov := Default()
	const secret = "whsec_test"
	tenant := prov.NewTenant(func() float64 { return 0.5 })
	if !strings.HasPrefix(tenant.CustomerID, "cus_bp_") || !strings.HasPrefix(tenant.SubscriptionID, "sub_bp_") {
		t.Fatalf("unexpected Stripe tenant IDs: %+v", tenant)
	}

	// 1. Replay key produces identical event.id + invoice.id and valid HMAC-SHA256
	w1, err := prov.BuildWebhook(WebhookRequest{
		Event:     EventInvoicePaid,
		ReplayKey: "idem_k",
	}, tenant, secret, 1000, func() float64 { return 0.25 })
	if err != nil {
		t.Fatalf("BuildWebhook 1: %v", err)
	}
	w2, err := prov.BuildWebhook(WebhookRequest{
		Event:     EventInvoicePaid,
		ReplayKey: "idem_k",
	}, tenant, secret, 1000, func() float64 { return 0.75 })
	if err != nil {
		t.Fatalf("BuildWebhook 2: %v", err)
	}
	if w1.EventID != w2.EventID {
		t.Fatalf("expected replay key to reuse event ID: %q vs %q", w1.EventID, w2.EventID)
	}
	sigHdr, ok := w1.Headers[prov.SignatureHeader()]
	if !ok {
		t.Fatalf("expected header key %q in %v", prov.SignatureHeader(), w1.Headers)
	}
	verifyStripeSig(t, w1.Payload, sigHdr, secret)

	type stripeInvPayload struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Created int64  `json:"created"`
		Data    struct {
			Object struct {
				ID            string `json:"id"`
				Customer      string `json:"customer"`
				BillingReason string `json:"billing_reason"`
				Lines         struct {
					Data []struct {
						Metadata map[string]string `json:"metadata"`
					} `json:"data"`
				} `json:"lines"`
			} `json:"object"`
		} `json:"data"`
	}
	var p1, p2 stripeInvPayload
	if err := json.Unmarshal(w1.Payload, &p1); err != nil {
		t.Fatalf("unmarshal w1: %v", err)
	}
	if err := json.Unmarshal(w2.Payload, &p2); err != nil {
		t.Fatalf("unmarshal w2: %v", err)
	}
	if p1.Type != "invoice.paid" || p1.Data.Object.Customer != tenant.CustomerID {
		t.Fatalf("unexpected invoice payload: %+v", p1)
	}
	if p1.Data.Object.ID != tenant.InvoiceID || p2.Data.Object.ID != tenant.InvoiceID {
		t.Fatalf("expected replay key to reuse invoice ID %q, got %q and %q", tenant.InvoiceID, p1.Data.Object.ID, p2.Data.Object.ID)
	}
	if len(p1.Data.Object.Lines.Data) == 0 || p1.Data.Object.Lines.Data[0].Metadata["included_credits"] != "1000" {
		t.Fatalf("expected included_credits=1000, got %+v", p1.Data.Object.Lines.Data)
	}

	// 2. Stale invoice gets created ~= now-120 and billing_reason=subscription_cycle
	now := time.Now().Unix()
	wStale, err := prov.BuildWebhook(WebhookRequest{
		Event: EventInvoicePaid,
		Stale: true,
	}, tenant, secret, 1000, func() float64 { return 0.3 })
	if err != nil {
		t.Fatalf("BuildWebhook stale: %v", err)
	}
	var pStale stripeInvPayload
	if err := json.Unmarshal(wStale.Payload, &pStale); err != nil {
		t.Fatalf("unmarshal stale: %v", err)
	}
	if pStale.Data.Object.BillingReason != "subscription_cycle" {
		t.Fatalf("expected subscription_cycle, got %q", pStale.Data.Object.BillingReason)
	}
	if pStale.Created > now-100 {
		t.Fatalf("expected stale created <= %d, got %d", now-100, pStale.Created)
	}

	// 3. Missing & invalid tamper modes
	wMissing, err := prov.BuildWebhook(WebhookRequest{
		Event:           EventInvoicePaid,
		TamperSignature: "missing",
	}, tenant, secret, 1000, func() float64 { return 0.1 })
	if err != nil {
		t.Fatalf("BuildWebhook missing: %v", err)
	}
	if _, ok := wMissing.Headers[prov.SignatureHeader()]; ok {
		t.Fatalf("expected signature header to be omitted when tampered missing")
	}

	wInvalid, err := prov.BuildWebhook(WebhookRequest{
		Event:           EventInvoicePaid,
		TamperSignature: "invalid",
	}, tenant, secret, 1000, func() float64 { return 0.1 })
	if err != nil {
		t.Fatalf("BuildWebhook invalid: %v", err)
	}
	if !strings.HasSuffix(wInvalid.Headers[prov.SignatureHeader()], ",v1="+strings.Repeat("0", 64)) {
		t.Fatalf("expected zeroed v1 signature for invalid tamper, got %q", wInvalid.Headers[prov.SignatureHeader()])
	}

	// 4. Shadow proxy Stripe routes parity (v1 + v2 meter deduplication, canonical sub, 404, customer)
	p := proxy.New(prov.ProxyHandler())
	baseURL, err := p.Start(0)
	if err != nil {
		t.Fatalf("start proxy: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = p.Stop(ctx)
	}()

	form := url.Values{
		"event_name":                  {"overage_credits"},
		"identifier":                  {"idem_1"},
		"payload[stripe_customer_id]": {"cus_123"},
		"payload[value]":              {"25"},
	}
	for range 2 {
		resp, err := http.Post(baseURL+"/v1/billing/meter_events", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatalf("post meter event: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
	}

	resp, err := http.Post(baseURL+"/v2/billing/meter_events", "application/json", strings.NewReader(`{"event_name":"overage_credits","payload":{"stripe_customer_id":"cus_123","value":"10"}}`))
	if err != nil {
		t.Fatalf("post v2 json meter event: %v", err)
	}
	_ = resp.Body.Close()

	if got := p.GetTotalMeteredUnits("cus_123"); got != 35 {
		t.Fatalf("expected 35 metered units (25 deduped + 10), got %d", got)
	}

	// Missing subscription returns 404
	missResp, err := http.Get(baseURL + "/v1/subscriptions/sub_missing")
	if err != nil {
		t.Fatalf("get missing sub: %v", err)
	}
	_ = missResp.Body.Close()
	if missResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for missing sub, got %d", missResp.StatusCode)
	}

	// Empty trailing slash returns 404 (not empty-id 200)
	emptyCustResp, err := http.Get(baseURL + "/v1/customers/")
	if err != nil {
		t.Fatalf("get empty customer: %v", err)
	}
	_ = emptyCustResp.Body.Close()
	if emptyCustResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for empty customer ID, got %d", emptyCustResp.StatusCode)
	}

	p.SetCanonicalSubscription(proxy.ShadowSubscription{
		ID:               "sub_abc",
		Customer:         "cus_123",
		Status:           "canceled",
		Plan:             "free",
		CurrentPeriodEnd: 1800000000,
	})
	subResp, err := http.Get(baseURL + "/v1/subscriptions/sub_abc")
	if err != nil {
		t.Fatalf("get sub: %v", err)
	}
	defer subResp.Body.Close()
	if subResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", subResp.StatusCode)
	}
	var sub map[string]any
	if err := json.NewDecoder(subResp.Body).Decode(&sub); err != nil {
		t.Fatalf("decode sub: %v", err)
	}
	if sub["status"] != "canceled" {
		t.Fatalf("expected canceled, got %v", sub["status"])
	}

	custResp, err := http.Get(baseURL + "/v1/customers/cus_123")
	if err != nil {
		t.Fatalf("get cust: %v", err)
	}
	_ = custResp.Body.Close()
	if custResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for customer, got %d", custResp.StatusCode)
	}
}
