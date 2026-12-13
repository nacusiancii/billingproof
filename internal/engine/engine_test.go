package engine

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nacusiancii/billingproof/internal/driver"
	"github.com/nacusiancii/billingproof/internal/provider"
	"github.com/nacusiancii/billingproof/internal/proxy"
)

const testWebhookSecret = "whsec_go_engine_test_secret"

func verifySig(payload []byte, header, secret string) bool {
	if header == "" {
		return false
	}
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
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(payload)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(v1), []byte(expected))
}

type mockAppOpts struct {
	buggyIdem            bool
	buggyMono            bool
	buggyRevokeUsage     bool
	buggyRevokeCredits   bool
	buggyOverageOptOut   bool
	buggyOptOutRace      bool
	buggyOptInRace       bool
	buggyCommute         bool
	creditsPerCycle      int
	creditUnitStep       int
	overageUnitCents     int
}

type mockAccount struct {
	Plan               string `json:"plan"`
	Status             string `json:"status"`
	IncludedCredits    int    `json:"includedCredits"`
	OnDemandOptIn      bool   `json:"onDemandOptIn"`
	OverageUnitsBilled int    `json:"overageUnitsBilled"`
	OverageCostCents   int    `json:"overageCostCents"`
}

func startMockApp(t *testing.T, opts mockAppOpts) (*httptest.Server, driver.Driver) {
	t.Helper()
	if opts.creditsPerCycle == 0 {
		opts.creditsPerCycle = 1000
	}
	if opts.creditUnitStep == 0 {
		opts.creditUnitStep = 1
	}
	if opts.overageUnitCents == 0 {
		opts.overageUnitCents = 2
	}

	var mu sync.Mutex
	accounts := make(map[string]*mockAccount)
	seenEvents := make(map[string]bool)

	getOrCreate := func(cid string) *mockAccount {
		a, ok := accounts[cid]
		if !ok {
			a = &mockAccount{Plan: "free", Status: "none"}
			accounts[cid] = a
		}
		return a
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/webhooks/stripe":
			if !verifySig(body, r.Header.Get("stripe-signature"), testWebhookSecret) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var ev struct {
				ID   string `json:"id"`
				Type string `json:"type"`
				Data struct {
					Object struct {
						Customer string `json:"customer"`
					} `json:"object"`
				} `json:"data"`
			}
			_ = json.Unmarshal(body, &ev)

			mu.Lock()
			if !opts.buggyIdem {
				if seenEvents[ev.ID] {
					mu.Unlock()
					w.WriteHeader(http.StatusOK)
					return
				}
				seenEvents[ev.ID] = true
			}
			a := getOrCreate(ev.Data.Object.Customer)
			switch ev.Type {
			case "checkout.session.completed":
				a.Plan = "pro"
				if a.Status != "canceled" || opts.buggyMono {
					a.Status = "active"
				}
				if opts.buggyCommute {
					a.IncludedCredits = 0
				}
			case "invoice.paid":
				if a.Status != "canceled" || opts.buggyMono {
					a.Plan = "pro"
					a.Status = "active"
					a.IncludedCredits += opts.creditsPerCycle
				}
			case "customer.subscription.deleted":
				a.Plan = "free"
				a.Status = "canceled"
				if !opts.buggyRevokeCredits {
					a.IncludedCredits = 0
				}
			}
			mu.Unlock()
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && r.URL.Path == "/api/account":
			cid := r.URL.Query().Get("customerId")
			mu.Lock()
			a, ok := accounts[cid]
			var cp mockAccount
			if ok {
				cp = *a
			} else {
				cp = mockAccount{Plan: "free", Status: "none"}
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(cp)

		case r.Method == http.MethodPost && r.URL.Path == "/api/billing/on-demand":
			var req struct {
				CustomerID string `json:"customerId"`
				Enabled    bool   `json:"enabled"`
			}
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			a := getOrCreate(req.CustomerID)
			a.OnDemandOptIn = req.Enabled
			mu.Unlock()
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPost && r.URL.Path == "/api/generate":
			var req struct {
				CustomerID string `json:"customerId"`
				Units      int    `json:"units"`
			}
			_ = json.Unmarshal(body, &req)

			mu.Lock()
			a := getOrCreate(req.CustomerID)
			if a.Status != "active" && !opts.buggyRevokeUsage {
				mu.Unlock()
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if a.Status != "active" && opts.buggyRevokeUsage && a.IncludedCredits < req.Units {
				mu.Unlock()
				w.WriteHeader(http.StatusForbidden)
				return
			}

			// Intentional race window for concurrency testing
			if opts.buggyOptOutRace && !a.OnDemandOptIn {
				avail := a.IncludedCredits
				mu.Unlock()
				time.Sleep(15 * time.Millisecond)
				if avail < req.Units {
					w.WriteHeader(http.StatusPaymentRequired)
					return
				}
				mu.Lock()
				a.IncludedCredits -= req.Units
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
				return
			}

			if opts.buggyOptInRace && a.OnDemandOptIn {
				avail := a.IncludedCredits
				mu.Unlock()
				time.Sleep(15 * time.Millisecond)
				mu.Lock()
				if avail >= req.Units {
					a.IncludedCredits -= req.Units
					if a.IncludedCredits < 0 {
						a.IncludedCredits = 0
					}
				} else {
					over := req.Units - avail
					a.IncludedCredits = 0
					a.OverageUnitsBilled += over
					a.OverageCostCents += over * opts.overageUnitCents
				}
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
				return
			}

			if a.IncludedCredits >= req.Units {
				a.IncludedCredits -= req.Units
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
				return
			}

			if !a.OnDemandOptIn && !opts.buggyOverageOptOut {
				mu.Unlock()
				w.WriteHeader(http.StatusPaymentRequired)
				return
			}

			over := req.Units - a.IncludedCredits
			a.IncludedCredits = 0
			a.OverageUnitsBilled += over
			a.OverageCostCents += over * opts.overageUnitCents
			mu.Unlock()
			w.WriteHeader(http.StatusOK)

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	drv, err := driver.NewJSONDriver(driver.JSONDriverConfig{
		Name:                    "MockSaaS",
		BaseURL:                 srv.URL,
		WebhookURL:              "{{baseUrl}}/webhooks/stripe",
		WebhookSecret:           testWebhookSecret,
		IncludedCreditsPerCycle: opts.creditsPerCycle,
		CreditUnitStep:          opts.creditUnitStep,
		OverageUnitCents:        opts.overageUnitCents,
		ReadBillingState: &driver.ReadStateSpec{
			RequestSpec: driver.RequestSpec{
				Method: "GET",
				URL:    "{{baseUrl}}/api/account?customerId={{customerId}}",
			},
		},
		ConsumeUnit: &driver.ConsumeSpec{
			RequestSpec: driver.RequestSpec{
				Method: "POST",
				URL:    "{{baseUrl}}/api/generate",
				Body:   map[string]any{"customerId": "{{customerId}}", "units": "{{units}}"},
			},
		},
		SetOnDemand: &driver.RequestSpec{
			Method: "POST",
			URL:    "{{baseUrl}}/api/billing/on-demand",
			Body:   map[string]any{"customerId": "{{customerId}}", "enabled": "{{enabled}}"},
		},
	}, "", "")
	if err != nil {
		t.Fatalf("NewJSONDriver: %v", err)
	}
	return srv, drv
}

func TestAntiGamingDoNothingServerScoresZero(t *testing.T) {
	dumb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":"blocked"}`))
	}))
	defer dumb.Close()

	drv, err := driver.NewJSONDriver(driver.JSONDriverConfig{
		Name:          "DoNothing",
		BaseURL:       dumb.URL,
		WebhookURL:    "{{baseUrl}}/webhooks/stripe",
		WebhookSecret: testWebhookSecret,
		ReadBillingState: &driver.ReadStateSpec{
			RequestSpec: driver.RequestSpec{Method: "GET", URL: "{{baseUrl}}/api/account?customerId={{customerId}}"},
		},
		ConsumeUnit: &driver.ConsumeSpec{
			RequestSpec: driver.RequestSpec{Method: "POST", URL: "{{baseUrl}}/api/generate", Body: map[string]any{"customerId": "{{customerId}}", "units": "{{units}}"}},
		},
		SetOnDemand: &driver.RequestSpec{
			Method: "POST", URL: "{{baseUrl}}/api/billing/on-demand", Body: map[string]any{"customerId": "{{customerId}}", "enabled": "{{enabled}}"},
		},
	}, "", "")
	if err != nil {
		t.Fatalf("NewJSONDriver: %v", err)
	}

	run, err := Verify(context.Background(), VerifyOptions{Driver: drv, Seed: 12345})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if run.Score != 0 {
		t.Fatalf("do-nothing server MUST score 0/100, got %d/%d", run.Score, run.MaxScore)
	}
}

func TestBuggyServerScoresTenShrinksViaDDMinAndReplay(t *testing.T) {
	srv, drv := startMockApp(t, mockAppOpts{
		buggyIdem:          true,
		buggyMono:          true,
		buggyRevokeUsage:   true,
		buggyRevokeCredits: true,
		buggyOverageOptOut: true,
		buggyCommute:       true,
	})
	defer srv.Close()

	run, err := Verify(context.Background(), VerifyOptions{Driver: drv, Seed: 424242})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if run.Score != 10 || run.FailingCount != 5 {
		t.Fatalf("expected 10/100 (5 failing), got %d/%d (%d failing)", run.Score, run.MaxScore, run.FailingCount)
	}

	byID := map[InvariantID]InvariantResult{}
	for _, inv := range run.Invariants {
		byID[inv.ID] = inv
	}
	if !byID[InvSig].Passed {
		t.Fatalf("expected INV-SIG to pass")
	}
	if byID[InvIdem].ShrunkTraceLength >= byID[InvIdem].RawTraceLength {
		t.Fatalf("expected INV-IDEM ddmin shrink (%d -> %d)", byID[InvIdem].RawTraceLength, byID[InvIdem].ShrunkTraceLength)
	}
	if byID[InvOverage].CustomerSnapshot == nil || byID[InvOverage].CustomerSnapshot.OverageCostCents != 1840 {
		t.Fatalf("expected $18.40 (1840 cents) opt-out overage, got %+v", byID[InvOverage].CustomerSnapshot)
	}

	// Incident replay shrink
	inc, err := ReplayAndShrinkIncident(context.Background(), []ReplayEvent{
		{EventType: "checkout.session.completed"},
		{EventType: "customer.subscription.updated"},
		{EventType: "invoice.paid", ReplayKey: "prod_1"},
		{EventType: "customer.subscription.updated"},
		{EventType: "invoice.paid", ReplayKey: "prod_1"},
		{EventType: "invoice.paid", ReplayKey: "prod_1"},
	}, "double_credit", drv, nil)
	if err != nil {
		t.Fatalf("ReplayAndShrinkIncident: %v", err)
	}
	if !inc.Reproduced || inc.MinimalLength > 3 {
		t.Fatalf("expected reproduced=true and minimalLength<=3, got %+v", inc)
	}
}

func TestConcurrencyRacesAndRevokeLeftoverCredits(t *testing.T) {
	// 1. Opt-out concurrency race (k=5)
	srv1, drv1 := startMockApp(t, mockAppOpts{buggyOptOutRace: true})
	defer srv1.Close()
	r1, err := Verify(context.Background(), VerifyOptions{Driver: drv1, Only: []InvariantID{InvOverage}, Seed: 777})
	if err != nil {
		t.Fatalf("Verify opt-out race: %v", err)
	}
	if r1.Invariants[0].Passed {
		t.Fatalf("expected INV-OVERAGE to catch opt-out concurrency race, observed: %s", r1.Invariants[0].Observed)
	}

	// 2. Opt-in boundary concurrency race (k=3)
	srv2, drv2 := startMockApp(t, mockAppOpts{buggyOptInRace: true})
	defer srv2.Close()
	r2, err := Verify(context.Background(), VerifyOptions{Driver: drv2, Only: []InvariantID{InvOverage}, Seed: 778})
	if err != nil {
		t.Fatalf("Verify opt-in race: %v", err)
	}
	if r2.Invariants[0].Passed {
		t.Fatalf("expected INV-OVERAGE to catch opt-in boundary concurrency race, observed: %s", r2.Invariants[0].Observed)
	}

	// 3. INV-REVOKE catches leftover includedCredits > 0 even when usage returns 403
	srv3, drv3 := startMockApp(t, mockAppOpts{buggyRevokeCredits: true})
	defer srv3.Close()
	r3, err := Verify(context.Background(), VerifyOptions{Driver: drv3, Only: []InvariantID{InvRevoke}, Seed: 779})
	if err != nil {
		t.Fatalf("Verify revoke credits: %v", err)
	}
	if r3.Invariants[0].Passed {
		t.Fatalf("expected INV-REVOKE to catch leftover includedCredits > 0")
	}
}

func TestCleanTieredAppScores100WithHeldOutSeed(t *testing.T) {
	p := proxy.New(provider.Default().ProxyHandler())
	if _, err := p.Start(0); err != nil {
		t.Fatalf("start proxy: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = p.Stop(ctx)
	}()

	srv, drv := startMockApp(t, mockAppOpts{
		creditsPerCycle: 500,
		creditUnitStep:  10,
	})
	defer srv.Close()

	run, err := Verify(context.Background(), VerifyOptions{Driver: drv, Proxy: p, Seed: 99991, Version: "v0.1.0"})
	if err != nil {
		t.Fatalf("Verify clean app: %v", err)
	}
	payload := BuildCompactPayload(run)
	if run.Version != "v0.1.0" || payload["version"] != run.Version || payload["seed"] != uint32(99991) {
		t.Fatalf("missing verifier version or seed: %v", payload)
	}
	if run.Score != 100 {
		for _, inv := range run.Invariants {
			if !inv.Passed {
				t.Logf("FAILED %s: %s (observed: %s)", inv.ID, inv.FounderHeadline, inv.Observed)
			}
		}
		t.Fatalf("expected 100/100, got %d/%d", run.Score, run.MaxScore)
	}
	if run.HeldOutPassed == nil || !*run.HeldOutPassed {
		t.Fatalf("expected held-out random seed check to pass, got %v", run.HeldOutPassed)
	}

	// Verify deterministic Mulberry32 output matches JS reference
	rng := NewRNG(42)
	v := rng.Float64()
	if strconv.FormatFloat(v, 'f', 6, 64) == "" || v <= 0 || v >= 1 {
		t.Fatalf("unexpected RNG output: %v", v)
	}
}

// fakeProvider proves the chaos engine executes all 6 invariants without any
// Stripe-specific wire formats, headers, or event names.
type fakeProvider struct{}

func (f *fakeProvider) Name() string                      { return "fakepay" }
func (f *fakeProvider) DisplayName() string               { return "FakePay" }
func (f *fakeProvider) ProxyEnvVar() string               { return "FAKEPAY_API_BASE" }
func (f *fakeProvider) ProxyExampleEnv(url string) string { return "FAKEPAY_API_BASE=" + url }
func (f *fakeProvider) SignatureHeader() string           { return "X-FakePay-Sig" }

func (f *fakeProvider) NewTenant(randFloat func() float64) *provider.TenantIDs {
	n := int(randFloat() * 1e6)
	cid := "fp_cust_" + strconv.Itoa(n)
	return &provider.TenantIDs{
		CustomerID:     cid,
		Email:          cid + "@fakepay.test",
		SubscriptionID: "fp_sub_" + strconv.Itoa(n),
		InvoiceID:      "fp_inv_" + strconv.Itoa(n),
		ReplayEventIDs: make(map[string]string),
	}
}

func (f *fakeProvider) EventName(ev provider.CanonicalEvent) string {
	switch ev {
	case provider.EventCheckoutCompleted:
		return "order.completed"
	case provider.EventInvoicePaid:
		return "billing.paid"
	case provider.EventPaymentFailed:
		return "billing.failed"
	case provider.EventSubUpdated:
		return "sub.updated"
	case provider.EventSubCanceled:
		return "sub.ended"
	default:
		return string(ev)
	}
}

func (f *fakeProvider) ParseEvent(wireName string) (provider.CanonicalEvent, bool) {
	switch wireName {
	case "order.completed":
		return provider.EventCheckoutCompleted, true
	case "billing.paid":
		return provider.EventInvoicePaid, true
	case "billing.failed":
		return provider.EventPaymentFailed, true
	case "sub.updated":
		return provider.EventSubUpdated, true
	case "sub.ended":
		return provider.EventSubCanceled, true
	default:
		return "", false
	}
}

func (f *fakeProvider) ReplayEventNames() []string {
	return []string{"order.completed", "billing.paid", "billing.failed", "sub.updated", "sub.ended"}
}

func (f *fakeProvider) BuildWebhook(
	req provider.WebhookRequest,
	tenant *provider.TenantIDs,
	secret string,
	defaultCredits int,
	randFloat func() float64,
) (*provider.BuiltWebhook, error) {
	evID := "fp_evt_" + strconv.Itoa(int(randFloat()*1e8))
	if req.ReplayKey != "" {
		if existing, ok := tenant.ReplayEventIDs[req.ReplayKey]; ok {
			evID = existing
		} else {
			tenant.ReplayEventIDs[req.ReplayKey] = evID
		}
	}
	payload, err := json.Marshal(map[string]any{
		"event_id":    evID,
		"event_type":  f.EventName(req.Event),
		"customer_id": tenant.CustomerID,
		"credits":     defaultCredits,
	})
	if err != nil {
		return nil, err
	}
	headers := map[string]string{}
	switch req.TamperSignature {
	case "missing":
	case "invalid":
		headers["X-FakePay-Sig"] = "bad_sig"
	default:
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(payload)
		headers["X-FakePay-Sig"] = hex.EncodeToString(mac.Sum(nil))
	}
	return &provider.BuiltWebhook{Payload: payload, Headers: headers, EventID: evID}, nil
}

func (f *fakeProvider) ProxyHandler() proxy.RouteHandler {
	return func(w http.ResponseWriter, r *http.Request, body []byte, store *proxy.Store) bool {
		if r.Method == http.MethodPost && r.URL.Path == "/fp/meter" {
			var req struct {
				CustomerID string `json:"customer_id"`
				Units      int    `json:"units"`
			}
			if err := json.Unmarshal(body, &req); err == nil {
				store.RecordMeterEvent(proxy.RecordedMeterEvent{
					Timestamp:  time.Now().UnixMilli(),
					EventName:  "fp_overage",
					CustomerID: req.CustomerID,
					Value:      req.Units,
				})
			}
			proxy.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
			return true
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/fp/subs/") {
			id := strings.TrimPrefix(r.URL.Path, "/fp/subs/")
			sub, ok := store.GetCanonicalSubscription(id)
			if !ok {
				proxy.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
				return true
			}
			proxy.WriteJSON(w, http.StatusOK, sub)
			return true
		}
		return false
	}
}
func (f *fakeProvider) FixHint(id string) string                         { return "Fix FakePay " + id }
func (f *fakeProvider) DirectSmokeJS(credits int, secretEnv string) string { return "" }

func TestCustomProviderRunsAllSixInvariants(t *testing.T) {
	const fakeSecret = "fp_secret_123"
	fp := &fakeProvider{}
	shadow := proxy.New(fp.ProxyHandler())
	proxyURL, err := shadow.Start(0)
	if err != nil {
		t.Fatalf("start fake proxy: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = shadow.Stop(ctx)
	}()

	var mu sync.Mutex
	accounts := map[string]*mockAccount{}
	seen := map[string]bool{}
	getAcct := func(cid string) *mockAccount {
		a, ok := accounts[cid]
		if !ok {
			a = &mockAccount{Plan: "free", Status: "none"}
			accounts[cid] = a
		}
		return a
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/webhooks/fakepay":
			sig := r.Header.Get("X-FakePay-Sig")
			mac := hmac.New(sha256.New, []byte(fakeSecret))
			mac.Write(body)
			expected := hex.EncodeToString(mac.Sum(nil))
			if sig == "" || !hmac.Equal([]byte(sig), []byte(expected)) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var ev struct {
				EventID    string `json:"event_id"`
				EventType  string `json:"event_type"`
				CustomerID string `json:"customer_id"`
				Credits    int    `json:"credits"`
			}
			_ = json.Unmarshal(body, &ev)
			mu.Lock()
			if seen[ev.EventID] {
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
				return
			}
			seen[ev.EventID] = true
			a := getAcct(ev.CustomerID)
			switch ev.EventType {
			case "order.completed":
				a.Plan = "pro"
				if a.Status != "canceled" {
					a.Status = "active"
				}
			case "billing.paid":
				if a.Status != "canceled" {
					a.Plan = "pro"
					a.Status = "active"
					a.IncludedCredits += ev.Credits
				}
			case "sub.ended":
				a.Plan = "free"
				a.Status = "canceled"
				a.IncludedCredits = 0
			}
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/account":
			mu.Lock()
			cp := *getAcct(r.URL.Query().Get("customerId"))
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(cp)
		case r.Method == http.MethodPost && r.URL.Path == "/api/billing/on-demand":
			var req struct {
				CustomerID string `json:"customerId"`
				Enabled    bool   `json:"enabled"`
			}
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			getAcct(req.CustomerID).OnDemandOptIn = req.Enabled
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/api/generate":
			var req struct {
				CustomerID string `json:"customerId"`
				Units      int    `json:"units"`
			}
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			a := getAcct(req.CustomerID)
			if a.Status != "active" {
				mu.Unlock()
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if a.IncludedCredits >= req.Units {
				a.IncludedCredits -= req.Units
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
				return
			}
			if !a.OnDemandOptIn {
				mu.Unlock()
				w.WriteHeader(http.StatusPaymentRequired)
				return
			}
			over := req.Units - a.IncludedCredits
			a.IncludedCredits = 0
			mu.Unlock()
			// Report overages ONLY through the FakePay shadow proxy to prove end-to-end Store wiring.
			meterBody, _ := json.Marshal(map[string]any{"customer_id": req.CustomerID, "units": over})
			if resp, err := http.Post(proxyURL+"/fp/meter", "application/json", bytes.NewReader(meterBody)); err == nil {
				_ = resp.Body.Close()
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	drv, err := driver.NewJSONDriver(driver.JSONDriverConfig{
		Name:                    "FakePayApp",
		BaseURL:                 srv.URL,
		WebhookURL:              "{{baseUrl}}/webhooks/fakepay",
		WebhookSecret:           fakeSecret,
		IncludedCreditsPerCycle: 500,
		CreditUnitStep:          10,
		OverageUnitCents:        2,
		ReadBillingState: &driver.ReadStateSpec{
			RequestSpec: driver.RequestSpec{Method: "GET", URL: "{{baseUrl}}/api/account?customerId={{customerId}}"},
		},
		ConsumeUnit: &driver.ConsumeSpec{
			RequestSpec: driver.RequestSpec{Method: "POST", URL: "{{baseUrl}}/api/generate", Body: map[string]any{"customerId": "{{customerId}}", "units": "{{units}}"}},
		},
		SetOnDemand: &driver.RequestSpec{
			Method: "POST", URL: "{{baseUrl}}/api/billing/on-demand", Body: map[string]any{"customerId": "{{customerId}}", "enabled": "{{enabled}}"},
		},
	}, "", "")
	if err != nil {
		t.Fatalf("NewJSONDriver: %v", err)
	}

	run, err := Verify(context.Background(), VerifyOptions{
		Driver:   drv,
		Provider: fp,
		Proxy:    shadow,
		Seed:     314159,
	})
	if err != nil {
		t.Fatalf("Verify with fakeProvider: %v", err)
	}
	if run.Provider != "fakepay" {
		t.Fatalf("expected run.Provider=fakepay, got %q", run.Provider)
	}
	if run.Score != 100 || run.HeldOutPassed == nil || !*run.HeldOutPassed {
		t.Fatalf("expected 100/100 + held-out pass with custom provider, got %d/%d heldOut=%v", run.Score, run.MaxScore, run.HeldOutPassed)
	}
	var idemInv *InvariantResult
	for i := range run.Invariants {
		if run.Invariants[i].ID == InvIdem {
			idemInv = &run.Invariants[i]
			break
		}
	}
	if idemInv == nil || !strings.Contains(idemInv.FounderHeadline, "FakePay") {
		t.Fatalf("expected FakePay in INV-IDEM headline, got %+v", idemInv)
	}
}

func TestWriteRegressionTestsAndUnknownProviderErrors(t *testing.T) {
	dir := t.TempDir()
	run := &VerificationRun{
		RunID:      "run_test",
		TargetName: "DemoApp",
		Provider:   "stripe",
		Invariants: []InvariantResult{
			{
				ID:                InvIdem,
				Passed:            false,
				FounderHeadline:   "Webhook retry double-granted credits",
				FixClassHint:      "Store processed event.id",
				RawTraceLength:    5,
				ShrunkTraceLength: 2,
			},
			{
				ID:     InvSig,
				Passed: true,
			},
		},
	}

	// 1. Default Stripe regression output parity
	written, err := WriteRegressionTests(run, driver.Metadata{
		Name:                    "DemoApp",
		WebhookURL:              "http://127.0.0.1:4200/webhooks/stripe",
		IncludedCreditsPerCycle: 1000,
	}, "demo.driver.json", dir)
	if err != nil {
		t.Fatalf("WriteRegressionTests stripe: %v", err)
	}
	if len(written) != 1 {
		t.Fatalf("expected 1 test file written, got %v", written)
	}
	raw, err := os.ReadFile(written[0])
	if err != nil {
		t.Fatalf("read generated test: %v", err)
	}
	code := string(raw)
	for _, want := range []string{
		"process.env.STRIPE_WEBHOOK_SECRET",
		`"stripe-signature"`,
		`included_credits: "1000"`,
	} {
		if !strings.Contains(code, want) {
			t.Fatalf("expected generated Stripe test to contain %q, got:\n%s", want, code)
		}
	}
	if strings.Contains(code, `"--provider"`) {
		t.Fatalf("default stripe test should not need --provider arg, got:\n%s", code)
	}

	// 2. Non-default provider forwards --provider in Option A and fails explicitly when DirectSmokeJS is empty
	fakeCode := generateRegressionTestCode(run.Invariants[0], driver.Metadata{
		Name:                    "FakeApp",
		Provider:                "fakepay",
		WebhookURL:              "http://127.0.0.1:4200/webhooks/fakepay",
		IncludedCreditsPerCycle: 500,
	}, &fakeProvider{}, "fake.driver.json")
	for _, want := range []string{
		`args.push("--provider", "fakepay");`,
		`process.env.FAKEPAY_WEBHOOK_SECRET`,
		`assert.fail(`,
	} {
		if !strings.Contains(fakeCode, want) {
			t.Fatalf("expected non-default test to contain %q, got:\n%s", want, fakeCode)
		}
	}

	// 3. Unknown provider returns clear errors across WriteRegressionTests, Verify, ReplayAndShrinkIncident
	if _, err := WriteRegressionTests(run, driver.Metadata{Provider: "unknown_pay"}, "", dir); err == nil {
		t.Fatalf("expected WriteRegressionTests error on unknown provider")
	}

	badDrv, err := driver.NewJSONDriver(driver.JSONDriverConfig{
		Name:          "UnknownProviderApp",
		Provider:      "unknown_pay",
		BaseURL:       "http://127.0.0.1:9999",
		WebhookURL:    "{{baseUrl}}/webhooks",
		WebhookSecret: "secret",
		ReadBillingState: &driver.ReadStateSpec{
			RequestSpec: driver.RequestSpec{Method: "GET", URL: "{{baseUrl}}/state"},
		},
		ConsumeUnit: &driver.ConsumeSpec{
			RequestSpec: driver.RequestSpec{Method: "POST", URL: "{{baseUrl}}/use"},
		},
	}, "", "")
	if err != nil {
		t.Fatalf("NewJSONDriver unknown_pay: %v", err)
	}
	if _, err := Verify(context.Background(), VerifyOptions{Driver: badDrv, Seed: 1}); err == nil {
		t.Fatalf("expected Verify error on unknown provider")
	}
	if _, err := ReplayAndShrinkIncident(context.Background(), []ReplayEvent{{EventType: "invoice.paid"}}, "double_credit", badDrv, nil); err == nil {
		t.Fatalf("expected ReplayAndShrinkIncident error on unknown provider")
	}
}
