package driver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestJSONDriverDotPathsAndTieredConsume(t *testing.T) {
	var mu sync.Mutex
	var consumedKinds []string
	onDemandVal := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/billing/status":
			mu.Lock()
			od := onDemandVal
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"account": map[string]any{
					"subscriptionStatus": "active",
					"planName":           "pro",
				},
				"credits": map[string]any{
					"includedRemaining":     950,
					"onDemandEnabled":       od,
					"overageCredits":        20,
					"estimatedOverageCents": 40,
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/billing/on-demand":
			var body struct {
				Enabled bool `json:"enabled"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			onDemandVal = body.Enabled
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/api/render":
			var body struct {
				Kind string `json:"kind"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			consumedKinds = append(consumedKinds, body.Kind)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := JSONDriverConfig{
		Name:                    "TieredApp",
		BaseURL:                 srv.URL,
		WebhookURL:              "{{baseUrl}}/webhooks/stripe",
		WebhookSecret:           "whsec_test",
		IncludedCreditsPerCycle: 1000,
		CreditUnitStep:          10,
		OverageUnitCents:        2,
		ReadBillingState: &ReadStateSpec{
			RequestSpec: RequestSpec{
				Method: "GET",
				URL:    "{{baseUrl}}/api/billing/status?customerId={{customerId}}",
			},
			Fields: map[string]string{
				"status":             "account.subscriptionStatus",
				"plan":               "account.planName",
				"includedCredits":    "credits.includedRemaining",
				"onDemandOptIn":      "credits.onDemandEnabled",
				"overageUnitsBilled": "credits.overageCredits",
				"overageCostCents":   "credits.estimatedOverageCents",
			},
		},
		ConsumeUnit: &ConsumeSpec{
			Tiers: []ConsumeTierSpec{
				{
					Units:  10,
					Method: "POST",
					URL:    "{{baseUrl}}/api/render?customerId={{customerId}}",
					Body:   map[string]any{"kind": "single_card"},
				},
				{
					Units:  40,
					Method: "POST",
					URL:    "{{baseUrl}}/api/render?customerId={{customerId}}",
					Body:   map[string]any{"kind": "launch_pack"},
				},
			},
		},
		SetOnDemand: &RequestSpec{
			Method: "POST",
			URL:    "{{baseUrl}}/api/billing/on-demand?customerId={{customerId}}",
			Body:   map[string]any{"enabled": "{{enabled}}"},
		},
	}

	drv, err := NewJSONDriver(cfg, "", "")
	if err != nil {
		t.Fatalf("NewJSONDriver: %v", err)
	}

	ctx := context.Background()
	if err := drv.SetOnDemand(ctx, "cus_1", true); err != nil {
		t.Fatalf("SetOnDemand: %v", err)
	}
	st, err := drv.ReadBillingState(ctx, "cus_1")
	if err != nil {
		t.Fatalf("ReadBillingState: %v", err)
	}
	if st.Status != "active" || st.IncludedCredits != 950 || !st.OnDemandOptIn || st.OverageUnitsBilled != 20 || st.OverageCostCents != 40 {
		t.Fatalf("unexpected billing state: %+v", st)
	}

	// 90 credits -> 40 + 40 + 10
	out, err := drv.ConsumeUnit(ctx, "cus_1", 90)
	if err != nil || !out.Allowed || out.StatusCode != 200 {
		t.Fatalf("ConsumeUnit failed: out=%+v err=%v", out, err)
	}
	if len(consumedKinds) != 3 || consumedKinds[0] != "launch_pack" || consumedKinds[1] != "launch_pack" || consumedKinds[2] != "single_card" {
		t.Fatalf("unexpected tier breakdown: %v", consumedKinds)
	}
}

func TestCmdDriverProtocol(t *testing.T) {
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "driver.sh")
	script := `#!/bin/sh
read line
case "$line" in
  *'"describe"'*)
    echo '{"name":"ShellApp","webhookUrl":"http://127.0.0.1:9999/hooks","webhookSecret":"whsec_sh","includedCreditsPerCycle":500,"creditUnitStep":5,"overageUnitCents":3}'
    ;;
  *'"readBillingState"'*)
    echo '{"status":"active","plan":"pro","includedCredits":500,"onDemandOptIn":true,"overageUnitsBilled":0,"overageCostCents":0}'
    ;;
  *'"consumeUnit"'*)
    echo '{"allowed":true,"statusCode":200}'
    ;;
  *)
    echo '{"ok":true}'
    ;;
esac
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}

	ctx := context.Background()
	drv, err := Load(ctx, LoadOptions{DriverCmd: scriptPath})
	if err != nil {
		t.Fatalf("Load cmd driver: %v", err)
	}
	meta := drv.Meta()
	if meta.Name != "ShellApp" || meta.IncludedCreditsPerCycle != 500 || meta.CreditUnitStep != 5 {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	st, err := drv.ReadBillingState(ctx, "cus_sh")
	if err != nil || st.Status != "active" || st.IncludedCredits != 500 {
		t.Fatalf("unexpected state: %+v err=%v", st, err)
	}
	out, err := drv.ConsumeUnit(ctx, "cus_sh", 10)
	if err != nil || !out.Allowed || out.StatusCode != 200 {
		t.Fatalf("unexpected consume: %+v err=%v", out, err)
	}
}

func TestExpandEnvPlaceholderEmbedded(t *testing.T) {
	t.Setenv("BP_TEST_TOKEN", "tok_secret_123")
	if got := expandEnvPlaceholder("Bearer ${BP_TEST_TOKEN}"); got != "Bearer tok_secret_123" {
		t.Fatalf("expected embedded env expansion, got %q", got)
	}
	if got := expandEnvPlaceholder("Bearer ${BP_UNSET_VAR:-fallback_tok}"); got != "Bearer fallback_tok" {
		t.Fatalf("expected embedded default expansion, got %q", got)
	}
}

func TestDriverProviderDefaultAndOverride(t *testing.T) {
	baseCfg := JSONDriverConfig{
		Name:          "ProviderTestApp",
		BaseURL:       "http://127.0.0.1:4200",
		WebhookURL:    "{{baseUrl}}/webhooks/stripe",
		WebhookSecret: "whsec_test",
		ReadBillingState: &ReadStateSpec{
			RequestSpec: RequestSpec{Method: "GET", URL: "{{baseUrl}}/api/account?customerId={{customerId}}"},
		},
		ConsumeUnit: &ConsumeSpec{
			RequestSpec: RequestSpec{Method: "POST", URL: "{{baseUrl}}/api/generate"},
		},
	}

	drvDefault, err := NewJSONDriver(baseCfg, "", "")
	if err != nil {
		t.Fatalf("NewJSONDriver default: %v", err)
	}
	if drvDefault.Meta().Provider != "stripe" {
		t.Fatalf("expected default provider stripe, got %q", drvDefault.Meta().Provider)
	}

	explicitCfg := baseCfg
	explicitCfg.Provider = " Paddle "
	drvExplicit, err := NewJSONDriver(explicitCfg, "", "")
	if err != nil {
		t.Fatalf("NewJSONDriver explicit: %v", err)
	}
	if drvExplicit.Meta().Provider != "paddle" {
		t.Fatalf("expected normalized provider paddle, got %q", drvExplicit.Meta().Provider)
	}

	// Test Load() with JSON file: whitespace-only override must NOT clobber declared provider.
	dir := t.TempDir()
	driverFile := filepath.Join(dir, "paddle.driver.json")
	raw, _ := json.Marshal(explicitCfg)
	if err := os.WriteFile(driverFile, raw, 0o644); err != nil {
		t.Fatalf("write driver file: %v", err)
	}

	ctx := context.Background()
	loadedWS, err := Load(ctx, LoadOptions{DriverPath: driverFile, Provider: "   "})
	if err != nil {
		t.Fatalf("Load whitespace override: %v", err)
	}
	if loadedWS.Meta().Provider != "paddle" {
		t.Fatalf("whitespace Provider override clobbered driver provider: got %q", loadedWS.Meta().Provider)
	}

	loadedOverride, err := Load(ctx, LoadOptions{DriverPath: driverFile, Provider: "Stripe"})
	if err != nil {
		t.Fatalf("Load explicit override: %v", err)
	}
	if loadedOverride.Meta().Provider != "stripe" {
		t.Fatalf("expected Load override stripe, got %q", loadedOverride.Meta().Provider)
	}

	// Test CmdDriver provider from describe + default /webhooks/<provider> URL + whitespace guard.
	scriptPath := filepath.Join(dir, "cmd-driver.sh")
	script := `#!/bin/sh
read line
case "$line" in
  *'"describe"'*)
    echo '{"name":"PaddleShell","provider":"paddle"}'
    ;;
  *)
    echo '{"ok":true}'
    ;;
esac
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write cmd script: %v", err)
	}
	cmdDrv, err := Load(ctx, LoadOptions{
		DriverCmd: scriptPath,
		TargetURL: "http://127.0.0.1:4555",
		Provider:  "   ",
	})
	if err != nil {
		t.Fatalf("Load cmd driver: %v", err)
	}
	if cmdDrv.Meta().Provider != "paddle" {
		t.Fatalf("expected cmd driver provider paddle, got %q", cmdDrv.Meta().Provider)
	}
	if cmdDrv.Meta().WebhookURL != "http://127.0.0.1:4555/webhooks/paddle" {
		t.Fatalf("expected default webhook URL for paddle, got %q", cmdDrv.Meta().WebhookURL)
	}
}

func TestLooksLikePrice(t *testing.T) {
	cases := map[string]bool{
		"seaRate": true, "seaRatePerKg": true, "unit_amount": true, "unitAmount": true, "priceCents": true,
		"shippingFee": true, "discount": true, "discountPercent": true, "couponCode": true, "total": true, "subtotal": true,
		"totalWeightKg": false, "squareFeet": false, "weightKg": false, "itemCount": false, "quantity": false, "totalItems": false,
		"URLRate": true, "unitprice": true, "totalamount": true, "amountcents": true, "accurate": false, "coffee": false,
	}
	for k, want := range cases {
		if got := looksLikePrice(k); got != want {
			t.Errorf("looksLikePrice(%q) = %v, want %v", k, got, want)
		}
	}
}
