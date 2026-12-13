package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestShadowProxyMeterIdempotencyAndCanonicalSub(t *testing.T) {
	p := New()
	baseURL, err := p.Start(0)
	if err != nil {
		t.Fatalf("start proxy: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = p.Stop(ctx)
	}()

	// 1. Form-encoded meter event with identifier deduplication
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
		if resp.StatusCode != 200 {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
	}

	// 2. JSON meter event without identifier
	resp, err := http.Post(baseURL+"/v1/billing/meter_events", "application/json", strings.NewReader(`{"event_name":"overage_credits","payload":{"stripe_customer_id":"cus_123","value":"10"}}`))
	if err != nil {
		t.Fatalf("post json meter event: %v", err)
	}
	_ = resp.Body.Close()

	if got := p.GetTotalMeteredUnits("cus_123"); got != 35 {
		t.Fatalf("expected 35 metered units (25 deduped + 10), got %d", got)
	}

	// 3. Canonical subscription retrieval
	p.SetCanonicalSubscription(ShadowSubscription{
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
	if subResp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", subResp.StatusCode)
	}
	var sub map[string]any
	if err := json.NewDecoder(subResp.Body).Decode(&sub); err != nil {
		t.Fatalf("decode sub: %v", err)
	}
	if sub["status"] != "canceled" {
		t.Fatalf("expected canceled, got %v", sub["status"])
	}

	// 4. Customer retrieval
	custResp, err := http.Get(baseURL + "/v1/customers/cus_123")
	if err != nil {
		t.Fatalf("get cust: %v", err)
	}
	_ = custResp.Body.Close()
	if custResp.StatusCode != 200 {
		t.Fatalf("expected 200 for customer, got %d", custResp.StatusCode)
	}

	// 5. RemoteProxy connects over HTTP to standalone ShadowProxy and syncs canonical state + meter counts
	remote, err := ConnectRemote(baseURL)
	if err != nil {
		t.Fatalf("ConnectRemote: %v", err)
	}
	remote.SetCanonicalSubscription(ShadowSubscription{
		ID:               "sub_remote_1",
		Customer:         "cus_123",
		Status:           "active",
		Plan:             "pro",
		CurrentPeriodEnd: 1900000000,
	})
	if sub2, ok := p.GetCanonicalSubscription("sub_remote_1"); !ok || sub2.Status != "active" {
		t.Fatalf("expected remote SetCanonicalSubscription to sync, got %+v ok=%v", sub2, ok)
	}
	if got := remote.GetTotalMeteredUnits("cus_123"); got != 35 {
		t.Fatalf("expected remote GetTotalMeteredUnits=35, got %d", got)
	}
}
