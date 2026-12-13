package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nacusiancii/billingproof/internal/driver"
	"github.com/nacusiancii/billingproof/internal/provider"
	"github.com/nacusiancii/billingproof/internal/proxy"
)

// freightApp is a one-time hosted-invoice app shaped like the pilot: the
// client posts a weight and a sea rate, the server creates a Stripe invoice.
type freightBugs struct {
	trustClientRate bool // the pilot bug: uses the caller's seaRate
	noSig           bool
	paidOnCreate    bool
	noIdem          bool
	checkout        bool // use a Checkout Session instead of an invoice

	dedupeByRef       bool // returns the existing order for a known orderRef (fine on its own)
	freeIfNonPositive bool // with trustClientRate: a <=0 total skips Stripe and returns 200
	catalogPrice      bool // correct: Checkout with a dashboard price id + server-side quantity
	retrieveInWebhook bool // correct: re-retrieves the Stripe object in the webhook handler
	pendingItems      bool // correct: creates the invoice item before the invoice
	trustDiscount     bool // bug: applies the client's discount percent
}

type freightOrder struct {
	Paid         bool `json:"paid"`
	Fulfillments int  `json:"fulfillments"`
	AmountCents  int  `json:"amountCents"`
	stripeID     string
}

const serverSeaRateCents = 100 // $1 per kg

func startFreightApp(t *testing.T, stripeBase string, bugs freightBugs) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	orders := map[string]*freightOrder{}
	seen := map[string]bool{}
	stripeGet := func(path string) map[string]any {
		resp, err := http.Get(stripeBase + path)
		if err != nil {
			return nil
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	stripe := func(path string, form url.Values) map[string]any {
		resp, err := http.Post(stripeBase+path, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
		if err != nil {
			t.Errorf("stripe call: %v", err)
			return nil
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/invoices":
			var in struct {
				OrderRef string  `json:"orderRef"`
				WeightKg float64 `json:"weightKg"`
				SeaRate  float64 `json:"seaRate"`
				Discount float64 `json:"discount"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if bugs.dedupeByRef {
				mu.Lock()
				existing := orders[in.OrderRef]
				mu.Unlock()
				if existing != nil {
					_ = json.NewEncoder(w).Encode(map[string]any{"orderId": in.OrderRef})
					return
				}
			}
			rate := float64(serverSeaRateCents)
			if bugs.trustClientRate && in.SeaRate != 0 {
				rate = in.SeaRate * 100
			}
			amount := int(in.WeightKg*rate + 0.5)
			if bugs.trustDiscount && in.Discount > 0 && in.Discount <= 100 {
				amount -= amount * int(in.Discount) / 100
			}
			if bugs.freeIfNonPositive && amount <= 0 {
				mu.Lock()
				orders[in.OrderRef] = &freightOrder{Paid: true}
				mu.Unlock()
				// Reports the list price, though nothing was charged.
				_ = json.NewEncoder(w).Encode(map[string]any{"orderId": in.OrderRef, "amountCents": int(in.WeightKg) * serverSeaRateCents})
				return
			}
			var stripeID string
			if bugs.catalogPrice {
				cs := stripe("/v1/checkout/sessions", url.Values{
					"mode": {"payment"}, "client_reference_id": {in.OrderRef},
					"line_items[0][price]":    {"price_sea_freight_per_kg"},
					"line_items[0][quantity]": {fmt.Sprint(int(in.WeightKg))},
				})
				stripeID, _ = cs["id"].(string)
			} else if bugs.checkout {
				cs := stripe("/v1/checkout/sessions", url.Values{
					"mode": {"payment"}, "client_reference_id": {in.OrderRef},
					"line_items[0][price_data][currency]":    {"usd"},
					"line_items[0][price_data][unit_amount]": {fmt.Sprint(amount)},
					"line_items[0][quantity]":                {"1"},
				})
				stripeID, _ = cs["id"].(string)
			} else {
				cust := "cus_" + in.OrderRef
				invForm := url.Values{"customer": {cust}, "metadata[orderId]": {in.OrderRef}}
				if bugs.pendingItems {
					stripe("/v1/invoiceitems", url.Values{"customer": {cust}, "amount": {fmt.Sprint(amount)}, "currency": {"usd"}})
					invForm.Set("pending_invoice_items_behavior", "include")
				}
				inv := stripe("/v1/invoices", invForm)
				invID, _ := inv["id"].(string)
				if !bugs.pendingItems {
					stripe("/v1/invoiceitems", url.Values{"customer": {cust}, "invoice": {invID}, "amount": {fmt.Sprint(amount)}, "currency": {"usd"}})
				}
				stripe("/v1/invoices/"+invID+"/finalize", url.Values{})
				stripeID = invID
			}
			mu.Lock()
			orders[in.OrderRef] = &freightOrder{Paid: bugs.paidOnCreate, AmountCents: amount, stripeID: stripeID}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"orderId": in.OrderRef, "amountCents": amount})

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/orders/"):
			mu.Lock()
			o := orders[strings.TrimPrefix(r.URL.Path, "/api/orders/")]
			var cp freightOrder
			if o != nil {
				cp = *o
			}
			mu.Unlock()
			if o == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(cp)

		case r.Method == http.MethodPost && r.URL.Path == "/webhooks/stripe":
			payload, _ := io.ReadAll(r.Body)
			if !bugs.noSig && !verifySig(payload, r.Header.Get("Stripe-Signature"), testWebhookSecret) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var ev struct {
				ID   string `json:"id"`
				Type string `json:"type"`
				Data struct {
					Object struct {
						ID                string            `json:"id"`
						Object            string            `json:"object"`
						ClientReferenceID string            `json:"client_reference_id"`
						PaymentStatus     string            `json:"payment_status"`
						Metadata          map[string]string `json:"metadata"`
					} `json:"object"`
				} `json:"data"`
			}
			_ = json.Unmarshal(payload, &ev)
			mu.Lock()
			defer mu.Unlock()
			if !bugs.noIdem && seen[ev.ID] {
				w.WriteHeader(http.StatusOK)
				return
			}
			seen[ev.ID] = true
			ref := ev.Data.Object.Metadata["orderId"]
			paid := ev.Type == "invoice.paid"
			if ev.Type == "checkout.session.completed" {
				ref = ev.Data.Object.ClientReferenceID
				paid = ev.Data.Object.PaymentStatus == "paid"
			}
			if bugs.retrieveInWebhook {
				// Stripe's recommended pattern: trust the API, not the payload.
				obj := ev.Data.Object
				switch obj.Object {
				case "checkout.session":
					// Stripe's fulfillment guide: retrieve with line items.
					got := stripeGet("/v1/checkout/sessions/" + obj.ID + "?expand[]=line_items")
					items, _ := got["line_items"].(map[string]any)
					data, _ := items["data"].([]any)
					paid = got["payment_status"] == "paid" && len(data) > 0
				case "invoice":
					got := stripeGet("/v1/invoices/" + obj.ID)
					o := orders[ref]
					paid = got["status"] == "paid" && o != nil && got["amount_paid"] == float64(o.AmountCents)
				}
			}
			if o := orders[ref]; o != nil && paid {
				o.Paid = true
				o.Fulfillments++
			}
			w.WriteHeader(http.StatusOK)

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func freightDriverConfig(baseURL string, withWebhook bool) driver.CheckoutDriverConfig {
	cfg := driver.CheckoutDriverConfig{
		Profile: driver.ProfileOneTimeCheckout,
		Name:    "Freight",
		BaseURL: baseURL,
		CreatePayment: &driver.ReadStateSpec{
			RequestSpec: driver.RequestSpec{
				Method: "POST",
				URL:    "{{baseUrl}}/api/invoices",
				Body:   map[string]any{"orderRef": "{{orderRef}}", "customerEmail": "{{email}}", "weightKg": float64(1435), "seaRate": float64(1), "discount": float64(0)},
			},
			Fields: map[string]string{"orderId": "orderId"},
		},
	}
	if withWebhook {
		cfg.WebhookURL = "{{baseUrl}}/webhooks/stripe"
		cfg.WebhookSecret = testWebhookSecret
		cfg.ReadOrderState = &driver.ReadStateSpec{
			RequestSpec: driver.RequestSpec{Method: "GET", URL: "{{baseUrl}}/api/orders/{{orderId}}"},
			Fields:      map[string]string{"paid": "paid", "fulfillCount": "fulfillments"},
		}
	}
	return cfg
}

func runFreight(t *testing.T, bugs freightBugs, withWebhook bool) *VerificationRun {
	t.Helper()
	sp := proxy.New(provider.Default().ProxyHandler())
	stripeBase, err := sp.Start(0)
	if err != nil {
		t.Fatalf("start proxy: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = sp.Stop(ctx)
	})
	app := startFreightApp(t, stripeBase, bugs)
	t.Cleanup(app.Close)
	drv, err := driver.NewCheckoutDriver(freightDriverConfig(app.URL, withWebhook), "", "")
	if err != nil {
		t.Fatalf("NewCheckoutDriver: %v", err)
	}
	run, err := Verify(context.Background(), VerifyOptions{Driver: drv, Proxy: sp, Seed: 4242})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	return run
}

func invByID(run *VerificationRun, id InvariantID) InvariantResult {
	for _, inv := range run.Invariants {
		if inv.ID == id {
			return inv
		}
	}
	return InvariantResult{}
}

func TestCheckoutPilotPriceTamperingIsCaught(t *testing.T) {
	run := runFreight(t, freightBugs{trustClientRate: true}, false)
	price := invByID(run, InvPrice)
	if price.Passed || price.Skipped {
		t.Fatalf("expected INV-PRICE to fail, got %+v", price)
	}
	if !strings.Contains(price.Observed, "$1435.00") || !strings.Contains(price.Observed, "seaRate") {
		t.Fatalf("observed should name the honest charge and the tampered field: %s", price.Observed)
	}
	for _, id := range []InvariantID{InvPaySig, InvFulfill, InvPayIdem} {
		if inv := invByID(run, id); !inv.Skipped || inv.EarnedPoints != 0 {
			t.Fatalf("%s should be skipped without a webhook, got %+v", id, inv)
		}
	}
	if run.Score != 0 || run.MaxScore != 100 || run.FailingCount != 1 || run.SkippedCount != 3 {
		t.Fatalf("score=%d/%d failing=%d skipped=%d", run.Score, run.MaxScore, run.FailingCount, run.SkippedCount)
	}
}

func TestCheckoutWebhooklessFixedAppEarnsOnlyWhatIsVerified(t *testing.T) {
	run := runFreight(t, freightBugs{}, false)
	if !invByID(run, InvPrice).Passed {
		t.Fatalf("INV-PRICE should pass: %+v", invByID(run, InvPrice))
	}
	if run.Score != 40 || run.MaxScore != 100 || run.FailingCount != 0 || run.HeldOutPassed != nil {
		t.Fatalf("expected 40/100 with no failures and no held-out run, got %d/%d failing=%d", run.Score, run.MaxScore, run.FailingCount)
	}
	if !strings.Contains(run.SummaryLine, "not configured") {
		t.Fatalf("summary should say what was not verified: %s", run.SummaryLine)
	}
}

func TestCheckoutCorrectAppScores100(t *testing.T) {
	for _, bugs := range []freightBugs{{}, {checkout: true}} {
		run := runFreight(t, bugs, true)
		if run.Score != 100 || run.HeldOutPassed == nil || !*run.HeldOutPassed {
			for _, inv := range run.Invariants {
				t.Logf("%s passed=%v observed=%s", inv.ID, inv.Passed, inv.Observed)
			}
			t.Fatalf("checkout=%v: expected 100 with held-out pass, got %d/%d", bugs.checkout, run.Score, run.MaxScore)
		}
	}
}

func TestCheckoutEachBugFailsItsInvariant(t *testing.T) {
	cases := []struct {
		bugs freightBugs
		id   InvariantID
	}{
		{freightBugs{noSig: true}, InvPaySig},
		{freightBugs{paidOnCreate: true}, InvFulfill},
		{freightBugs{noIdem: true}, InvPayIdem},
		{freightBugs{checkout: true, trustClientRate: true}, InvPrice},
		{freightBugs{trustDiscount: true}, InvPrice},
	}
	for _, c := range cases {
		run := runFreight(t, c.bugs, true)
		for _, inv := range run.Invariants {
			if inv.ID == c.id && inv.Passed {
				t.Errorf("%+v: expected %s to fail, observed %s", c.bugs, c.id, inv.Observed)
			}
			if inv.ID != c.id && !inv.Passed && !(c.bugs.paidOnCreate && inv.ID == InvPaySig) {
				t.Errorf("%+v: unexpected failure of %s: %s", c.bugs, inv.ID, inv.Observed)
			}
		}
	}
}

func TestCheckoutOnlyRejectsOtherProfileInvariants(t *testing.T) {
	drv, err := driver.NewCheckoutDriver(freightDriverConfig("http://127.0.0.1:1", false), "", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Verify(context.Background(), VerifyOptions{Driver: drv, Only: []InvariantID{InvIdem}})
	if err == nil || !strings.Contains(err.Error(), "INV-PRICE") {
		t.Fatalf("expected profile error listing checkout IDs, got %v", err)
	}
}

func TestCheckoutDoNothingServerScoresZero(t *testing.T) {
	dumb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
	}))
	defer dumb.Close()
	drv, err := driver.NewCheckoutDriver(freightDriverConfig(dumb.URL, true), "", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := Verify(context.Background(), VerifyOptions{Driver: drv, Proxy: proxy.New(provider.Default().ProxyHandler()), Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	if run.Score != 0 {
		t.Fatalf("do-nothing checkout app must score 0, got %d", run.Score)
	}
}

func TestCheckoutReviewerFalsePassesAreCaught(t *testing.T) {
	// Order-level dedupe must not hide client price trust.
	run := runFreight(t, freightBugs{trustClientRate: true, dedupeByRef: true}, false)
	if invByID(run, InvPrice).Passed {
		t.Fatalf("dedupe by orderRef hid the price bug: %s", invByID(run, InvPrice).Observed)
	}
	// A tamper that yields a free order (2xx, no Stripe charge) is a violation.
	run = runFreight(t, freightBugs{trustClientRate: true, freeIfNonPositive: true}, false)
	if p := invByID(run, InvPrice); p.Passed || !strings.Contains(p.Observed, "charged nothing") {
		t.Fatalf("free order on negative rate not caught: %+v", p)
	}
}

func TestCheckoutPriceFieldsAddToAutoDetection(t *testing.T) {
	sp := proxy.New(provider.Default().ProxyHandler())
	stripeBase, err := sp.Start(0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sp.Stop(context.Background()) }()
	app := startFreightApp(t, stripeBase, freightBugs{trustClientRate: true})
	defer app.Close()
	cfg := freightDriverConfig(app.URL, false)
	cfg.PriceFields = []string{"nope"}
	drv, err := driver.NewCheckoutDriver(cfg, "", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := Verify(context.Background(), VerifyOptions{Driver: drv, Proxy: sp, Seed: 9})
	if err != nil {
		t.Fatal(err)
	}
	p := invByID(run, InvPrice)
	if p.Passed || !strings.Contains(p.Observed, "priceFields not in body (ignored): nope") {
		t.Fatalf("priceFields must not disable auto-detection: %+v", p)
	}
}

func TestCheckoutCorrectPatternsScore100(t *testing.T) {
	for _, bugs := range []freightBugs{
		{catalogPrice: true},
		{retrieveInWebhook: true},
		{checkout: true, retrieveInWebhook: true},
		{pendingItems: true, retrieveInWebhook: true},
		{catalogPrice: true, retrieveInWebhook: true},
		{dedupeByRef: true},
	} {
		run := runFreight(t, bugs, true)
		if run.Score != 100 {
			for _, inv := range run.Invariants {
				t.Logf("%s passed=%v observed=%s", inv.ID, inv.Passed, inv.Observed)
			}
			t.Fatalf("%+v: expected 100, got %d", bugs, run.Score)
		}
	}
}

func TestCheckoutResponseAmountDoesNotMaskSkippedStripeCall(t *testing.T) {
	sp := proxy.New(provider.Default().ProxyHandler())
	stripeBase, err := sp.Start(0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sp.Stop(context.Background()) }()
	app := startFreightApp(t, stripeBase, freightBugs{trustClientRate: true, freeIfNonPositive: true})
	defer app.Close()
	cfg := freightDriverConfig(app.URL, false)
	cfg.CreatePayment.Fields["amountCents"] = "amountCents"
	drv, err := driver.NewCheckoutDriver(cfg, "", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := Verify(context.Background(), VerifyOptions{Driver: drv, Proxy: sp, Seed: 5})
	if err != nil {
		t.Fatal(err)
	}
	if p := invByID(run, InvPrice); p.Passed || !strings.Contains(p.Observed, "charged nothing") {
		t.Fatalf("free order hidden by response amountCents: %+v", p)
	}
}

// flakyProxy fails every payments read after the first two (the honest call).
type flakyProxy struct {
	*proxy.ShadowProxy
	reads int
}

func (f *flakyProxy) Payments() []proxy.RecordedPayment {
	f.reads++
	if f.reads > 2 {
		return nil
	}
	return f.ShadowProxy.Payments()
}

func TestCheckoutFailedProxyReadIsNotAViolation(t *testing.T) {
	sp := proxy.New(provider.Default().ProxyHandler())
	stripeBase, err := sp.Start(0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sp.Stop(context.Background()) }()
	app := startFreightApp(t, stripeBase, freightBugs{})
	defer app.Close()
	drv, err := driver.NewCheckoutDriver(freightDriverConfig(app.URL, false), "", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := Verify(context.Background(), VerifyOptions{Driver: drv, Proxy: &flakyProxy{ShadowProxy: sp}, Seed: 3, Only: []InvariantID{InvPrice}})
	if err != nil {
		t.Fatal(err)
	}
	if p := invByID(run, InvPrice); p.Passed || !p.Skipped {
		t.Fatalf("unreadable proxy must skip INV-PRICE, not judge it: passed=%v skipped=%v %s", p.Passed, p.Skipped, p.Observed)
	}
}
