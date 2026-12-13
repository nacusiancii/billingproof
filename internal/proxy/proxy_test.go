package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestShadowProxyPluggableRoutesAndRemoteSync(t *testing.T) {
	customHandler := func(w http.ResponseWriter, r *http.Request, body []byte, store *Store) bool {
		if r.Method == http.MethodPost && r.URL.Path == "/custom/usage" {
			var req struct {
				CustomerID string `json:"customer_id"`
				Units      int    `json:"units"`
				ID         string `json:"id"`
			}
			if err := json.Unmarshal(body, &req); err != nil {
				WriteJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return true
			}
			store.RecordMeterEvent(RecordedMeterEvent{
				Timestamp:  time.Now().UnixMilli(),
				EventName:  "custom_usage",
				CustomerID: req.CustomerID,
				Value:      req.Units,
				Identifier: req.ID,
			})
			WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
			return true
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/custom/subs/") {
			id := strings.TrimPrefix(r.URL.Path, "/custom/subs/")
			sub, ok := store.GetCanonicalSubscription(id)
			if !ok {
				WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
				return true
			}
			WriteJSON(w, http.StatusOK, sub)
			return true
		}
		return false
	}

	p := New(customHandler)
	baseURL, err := p.Start(0)
	if err != nil {
		t.Fatalf("start proxy: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = p.Stop(ctx)
	}()

	// 1. Deduplicated meter events via pluggable handler
	for range 2 {
		resp, err := http.Post(baseURL+"/custom/usage", "application/json", strings.NewReader(`{"customer_id":"cus_1","units":25,"id":"idem_1"}`))
		if err != nil {
			t.Fatalf("post usage: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
	}
	resp, err := http.Post(baseURL+"/custom/usage", "application/json", strings.NewReader(`{"customer_id":"cus_1","units":10}`))
	if err != nil {
		t.Fatalf("post usage 2: %v", err)
	}
	_ = resp.Body.Close()

	if got := p.GetTotalMeteredUnits("cus_1"); got != 35 {
		t.Fatalf("expected 35 metered units, got %d", got)
	}

	// 2. Canonical subscription served by pluggable handler
	p.SetCanonicalSubscription(ShadowSubscription{
		ID:               "sub_abc",
		Customer:         "cus_1",
		Status:           "canceled",
		Plan:             "free",
		CurrentPeriodEnd: 1800000000,
	})
	subResp, err := http.Get(baseURL + "/custom/subs/sub_abc")
	if err != nil {
		t.Fatalf("get sub: %v", err)
	}
	defer subResp.Body.Close()
	if subResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", subResp.StatusCode)
	}
	var gotSub ShadowSubscription
	if err := json.NewDecoder(subResp.Body).Decode(&gotSub); err != nil {
		t.Fatalf("decode sub: %v", err)
	}
	if gotSub.Status != "canceled" {
		t.Fatalf("expected canceled, got %+v", gotSub)
	}

	// 3. Unrecognized route returns 404 JSON
	notFoundResp, err := http.Get(baseURL + "/unknown/route")
	if err != nil {
		t.Fatalf("get unknown: %v", err)
	}
	_ = notFoundResp.Body.Close()
	if notFoundResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", notFoundResp.StatusCode)
	}

	// 4. RemoteProxy connects over HTTP and syncs canonical state + meter totals
	remote, err := ConnectRemote(baseURL)
	if err != nil {
		t.Fatalf("ConnectRemote: %v", err)
	}
	remote.SetCanonicalSubscription(ShadowSubscription{
		ID:               "sub_remote_1",
		Customer:         "cus_1",
		Status:           "active",
		Plan:             "pro",
		CurrentPeriodEnd: 1900000000,
	})
	if sub2, ok := p.GetCanonicalSubscription("sub_remote_1"); !ok || sub2.Status != "active" {
		t.Fatalf("expected remote SetCanonicalSubscription to sync, got %+v ok=%v", sub2, ok)
	}
	if got := remote.GetTotalMeteredUnits("cus_1"); got != 35 {
		t.Fatalf("expected remote GetTotalMeteredUnits=35, got %d", got)
	}
}

func TestShadowProxyMultiHandlerPrecedenceAndNilFiltering(t *testing.T) {
	first := func(w http.ResponseWriter, r *http.Request, _ []byte, _ *Store) bool {
		if r.URL.Path == "/__proxy/health" {
			// Must NEVER intercept management plane.
			WriteJSON(w, http.StatusTeapot, map[string]any{"hijacked": true})
			return true
		}
		if r.URL.Path == "/shared" || r.URL.Path == "/first" {
			WriteJSON(w, http.StatusOK, map[string]any{"handler": "first"})
			return true
		}
		return false
	}
	second := func(w http.ResponseWriter, r *http.Request, _ []byte, _ *Store) bool {
		if r.URL.Path == "/shared" || r.URL.Path == "/second" {
			WriteJSON(w, http.StatusOK, map[string]any{"handler": "second"})
			return true
		}
		return false
	}

	p := New(nil, first, nil, second)
	baseURL, err := p.Start(0)
	if err != nil {
		t.Fatalf("start proxy: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = p.Stop(ctx)
	}()

	// Management plane wins over handlers.
	healthResp, err := http.Get(baseURL + "/__proxy/health")
	if err != nil {
		t.Fatalf("get health: %v", err)
	}
	_ = healthResp.Body.Close()
	if healthResp.StatusCode != http.StatusOK {
		t.Fatalf("expected /__proxy/health 200 (not hijacked), got %d", healthResp.StatusCode)
	}

	// First handler wins on shared path; second handler catches fallthrough.
	for path, want := range map[string]string{"/shared": "first", "/first": "first", "/second": "second"} {
		resp, err := http.Get(baseURL + path)
		if err != nil {
			t.Fatalf("get %s: %v", path, err)
		}
		var out map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || out["handler"] != want {
			t.Fatalf("path %s: expected %q, got status=%d body=%v", path, want, resp.StatusCode, out)
		}
	}
}
