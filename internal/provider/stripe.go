package provider

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nacusiancii/billingproof/internal/proxy"
)

type stripeEventMapping struct {
	canonical CanonicalEvent
	wire      string
}

// Single source of truth for Stripe canonical <-> wire event names and replay enum order.
var stripeEvents = []stripeEventMapping{
	{EventCheckoutCompleted, "checkout.session.completed"},
	{EventInvoicePaid, "invoice.paid"},
	{EventPaymentFailed, "invoice.payment_failed"},
	{EventSubCanceled, "customer.subscription.deleted"},
	{EventSubUpdated, "customer.subscription.updated"},
}

type stripeProvider struct{}

func newStripeProvider() Provider {
	return &stripeProvider{}
}

func (s *stripeProvider) Name() string        { return "stripe" }
func (s *stripeProvider) DisplayName() string { return "Stripe" }
func (s *stripeProvider) ProxyEnvVar() string { return "STRIPE_API_BASE" }
func (s *stripeProvider) ProxyExampleEnv(proxyURL string) string {
	return fmt.Sprintf("STRIPE_API_BASE=%s STRIPE_SECRET_KEY=sk_test_local", proxyURL)
}
func (s *stripeProvider) SignatureHeader() string { return "Stripe-Signature" }

func (s *stripeProvider) NewTenant(randFloat func() float64) *TenantIDs {
	custID := randID("cus_bp", randFloat)
	return &TenantIDs{
		CustomerID:     custID,
		Email:          fmt.Sprintf("%s@billingproof.test", custID),
		SubscriptionID: randID("sub_bp", randFloat),
		InvoiceID:      randID("in_bp", randFloat),
		ReplayEventIDs: make(map[string]string),
	}
}

func (s *stripeProvider) EventName(ev CanonicalEvent) string {
	for _, m := range stripeEvents {
		if m.canonical == ev {
			return m.wire
		}
	}
	return string(ev)
}

func (s *stripeProvider) ParseEvent(wireName string) (CanonicalEvent, bool) {
	trimmed := strings.TrimSpace(wireName)
	for _, m := range stripeEvents {
		if m.wire == trimmed {
			return m.canonical, true
		}
	}
	return "", false
}

func (s *stripeProvider) ReplayEventNames() []string {
	out := make([]string, len(stripeEvents))
	for i, m := range stripeEvents {
		out[i] = m.wire
	}
	return out
}

// SignStripeWebhook computes Stripe's standard v1 HMAC-SHA256 header:
// "t=<unix>,v1=<hex(hmac_sha256(secret, "<unix>.<payload>"))>"
func SignStripeWebhook(payload []byte, secret string, timestamp int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(payload)
	sig := hex.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("t=%d,v1=%s", timestamp, sig)
}

func (s *stripeProvider) BuildWebhook(
	req WebhookRequest,
	tenant *TenantIDs,
	secret string,
	defaultCredits int,
	randFloat func() float64,
) (*BuiltWebhook, error) {
	if tenant == nil {
		return nil, fmt.Errorf("stripe webhook requires non-nil tenant")
	}
	var eventID string
	if req.ReplayKey != "" {
		if tenant.ReplayEventIDs == nil {
			tenant.ReplayEventIDs = make(map[string]string)
		}
		if existing, ok := tenant.ReplayEventIDs[req.ReplayKey]; ok {
			eventID = existing
		} else {
			eventID = randID("evt_bp", randFloat)
			tenant.ReplayEventIDs[req.ReplayKey] = eventID
		}
	} else {
		eventID = randID("evt_bp", randFloat)
	}

	now := time.Now().Unix()
	amount := req.AmountCents
	if amount == 0 {
		amount = 2900
	}
	planCredits := req.PlanCredits
	if planCredits == 0 {
		planCredits = defaultCredits
	}

	wireType := s.EventName(req.Event)
	var dataObject map[string]any
	switch req.Event {
	case EventCheckoutCompleted:
		dataObject = map[string]any{
			"id":             randID("cs_bp", randFloat),
			"object":         "checkout.session",
			"customer":       tenant.CustomerID,
			"customer_email": tenant.Email,
			"subscription":   tenant.SubscriptionID,
			"payment_status": "paid",
			"status":         "complete",
			"metadata": map[string]string{
				"plan":             "pro",
				"included_credits": strconv.Itoa(planCredits),
			},
		}
	case EventInvoicePaid:
		invID := randID("in_bp", randFloat)
		if req.ReplayKey != "" {
			invID = tenant.InvoiceID
		}
		billingReason := "subscription_create"
		if req.Stale {
			billingReason = "subscription_cycle"
		}
		dataObject = map[string]any{
			"id":             invID,
			"object":         "invoice",
			"customer":       tenant.CustomerID,
			"customer_email": tenant.Email,
			"subscription":   tenant.SubscriptionID,
			"amount_paid":    amount,
			"status":         "paid",
			"billing_reason": billingReason,
			"lines": map[string]any{
				"data": []map[string]any{
					{
						"metadata": map[string]string{
							"plan":             "pro",
							"included_credits": strconv.Itoa(planCredits),
						},
					},
				},
			},
		}
	case EventPaymentFailed:
		dataObject = map[string]any{
			"id":            randID("in_bp", randFloat),
			"object":        "invoice",
			"customer":      tenant.CustomerID,
			"subscription":  tenant.SubscriptionID,
			"amount_due":    amount,
			"status":        "open",
			"attempt_count": 3,
		}
	case EventSubCanceled:
		dataObject = map[string]any{
			"id":          tenant.SubscriptionID,
			"object":      "subscription",
			"customer":    tenant.CustomerID,
			"status":      "canceled",
			"canceled_at": now,
		}
	case EventSubUpdated:
		st := req.CanonicalSubStatus
		if st == "" {
			st = "active"
		}
		dataObject = map[string]any{
			"id":                   tenant.SubscriptionID,
			"object":               "subscription",
			"customer":             tenant.CustomerID,
			"status":               st,
			"cancel_at_period_end": st == "canceled",
		}
	default:
		return nil, fmt.Errorf("unsupported stripe webhook event: %q", req.Event)
	}

	created := now
	if req.Stale {
		created = now - 120
	}

	event := map[string]any{
		"id":          eventID,
		"object":      "event",
		"api_version": "2024-12-18.acacia",
		"created":     created,
		"livemode":    false,
		"type":        wireType,
		"data":        map[string]any{"object": dataObject},
	}

	payload, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}

	headers := map[string]string{}
	sigKey := s.SignatureHeader()
	switch req.TamperSignature {
	case "":
		headers[sigKey] = SignStripeWebhook(payload, secret, now)
	case "missing":
		// Omit signature header intentionally.
	case "invalid":
		headers[sigKey] = fmt.Sprintf("t=%d,v1=%s", now, strings.Repeat("0", 64))
	default:
		return nil, fmt.Errorf("unsupported tamperSignature mode: %q", req.TamperSignature)
	}

	return &BuiltWebhook{
		Payload: payload,
		Headers: headers,
		EventID: eventID,
	}, nil
}

func (s *stripeProvider) ProxyHandler() proxy.RouteHandler {
	return func(w http.ResponseWriter, r *http.Request, body []byte, store *proxy.Store) bool {
		pathname := r.URL.Path

		if r.Method == http.MethodPost && (pathname == "/v1/billing/meter_events" || pathname == "/v2/billing/meter_events") {
			handleStripeMeterEvent(w, string(body), store)
			return true
		}

		if r.Method == http.MethodGet && strings.HasPrefix(pathname, "/v1/subscriptions/") {
			subID := strings.TrimPrefix(pathname, "/v1/subscriptions/")
			if subID != "" && !strings.Contains(subID, "/") {
				handleStripeGetSubscription(w, subID, store)
				return true
			}
		}

		if r.Method == http.MethodGet && strings.HasPrefix(pathname, "/v1/customers/") {
			custID := strings.TrimPrefix(pathname, "/v1/customers/")
			if custID != "" && !strings.Contains(custID, "/") {
				proxy.WriteJSON(w, http.StatusOK, map[string]any{
					"id":     custID,
					"object": "customer",
					"email":  fmt.Sprintf("%s@billingproof.test", custID),
				})
				return true
			}
		}

		// One-time payment flows (one-time-checkout profile).
		return proxy.StripePaymentRoutes(w, r, body, store)
	}
}

func handleStripeMeterEvent(w http.ResponseWriter, rawBody string, store *proxy.Store) {
	eventName := "overage_credits"
	customerID := "unknown"
	value := 0
	identifier := ""

	trimmed := strings.TrimSpace(rawBody)
	if strings.HasPrefix(trimmed, "{") {
		var parsed struct {
			EventName  string         `json:"event_name"`
			Identifier string         `json:"identifier"`
			Payload    map[string]any `json:"payload"`
		}
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			if parsed.EventName != "" {
				eventName = parsed.EventName
			}
			identifier = parsed.Identifier
			if parsed.Payload != nil {
				if v, ok := parsed.Payload["stripe_customer_id"]; ok && v != nil {
					customerID = fmt.Sprint(v)
				} else if v, ok := parsed.Payload["customer_id"]; ok && v != nil {
					customerID = fmt.Sprint(v)
				}
				if v, ok := parsed.Payload["value"]; ok && v != nil {
					value = proxy.ParseIntAny(v)
				}
			}
		}
	} else {
		vals, err := url.ParseQuery(rawBody)
		if err == nil {
			if v := vals.Get("event_name"); v != "" {
				eventName = v
			}
			identifier = vals.Get("identifier")
			if v := vals.Get("payload[stripe_customer_id]"); v != "" {
				customerID = v
			} else if v := vals.Get("payload[customer_id]"); v != "" {
				customerID = v
			}
			if v := vals.Get("payload[value]"); v != "" {
				if n, err := strconv.Atoi(v); err == nil {
					value = n
				}
			}
		}
	}

	store.RecordMeterEvent(proxy.RecordedMeterEvent{
		Timestamp:  time.Now().UnixMilli(),
		EventName:  eventName,
		CustomerID: customerID,
		Value:      value,
		Identifier: identifier,
	})

	respID := identifier
	if respID == "" {
		respID = fmt.Sprintf("mev_%d", time.Now().UnixMilli())
	}

	proxy.WriteJSON(w, http.StatusOK, map[string]any{
		"object":     "billing.meter_event",
		"identifier": respID,
		"event_name": eventName,
		"payload": map[string]string{
			"stripe_customer_id": customerID,
			"value":              strconv.Itoa(value),
		},
		"timestamp": time.Now().Unix(),
	})
}

func handleStripeGetSubscription(w http.ResponseWriter, subID string, store *proxy.Store) {
	sub, ok := store.GetCanonicalSubscription(subID)
	if !ok {
		proxy.WriteJSON(w, http.StatusNotFound, map[string]any{
			"error": map[string]any{
				"type":    "invalid_request_error",
				"message": fmt.Sprintf("No such subscription: '%s'", subID),
			},
		})
		return
	}
	proxy.WriteJSON(w, http.StatusOK, map[string]any{
		"id":                 sub.ID,
		"object":             "subscription",
		"customer":           sub.Customer,
		"status":             sub.Status,
		"current_period_end": sub.CurrentPeriodEnd,
		"metadata":           map[string]string{"plan": sub.Plan},
	})
}

func (s *stripeProvider) FixHint(invariantID string) string {
	switch invariantID {
	case "INV-SIG":
		return "Verify raw request body with stripe.webhooks.constructEvent(req.body, sig, secret) and return 400 on error."
	case "INV-IDEM":
		return "Persist processed Stripe event.id (and/or invoice.id) in an idempotency store and short-circuit duplicate deliveries before mutating credits."
	case "INV-MONO":
		return "Guard terminal states (never transition canceled -> active from invoice.paid) OR re-fetch canonical state via stripe.subscriptions.retrieve(subId)."
	case "INV-REVOKE":
		return "Revoke entitlement on customer.subscription.deleted (zero includedCredits) AND enforce account.status === 'active' in usage routes."
	case "INV-OVERAGE":
		return "Check account.onDemandOptIn === true before emitting Stripe meter events (return 402 if false), AND atomically reserve/decrement credits synchronously BEFORE any await."
	case "INV-COMMUTE":
		return "Upsert the customer record in both checkout.session.completed and invoice.paid, and never reset includedCredits=0 inside checkout.session.completed."
	default:
		return ""
	}
}

func (s *stripeProvider) DirectSmokeJS(credits int, secretEnvVar string) string {
	return fmt.Sprintf(`  // Option B: Direct signed webhook smoke check (requires %s)
  assert.ok(webhookSecret, "Set %s to run direct webhook check");
  const ts = Math.floor(Date.now() / 1000);
  const payload = JSON.stringify({
    id: "evt_reg_" + crypto.randomBytes(4).toString("hex"),
    object: "event",
    created: ts,
    type: "invoice.paid",
    data: { object: { customer: "cus_reg_" + crypto.randomBytes(4).toString("hex"), lines: { data: [{ metadata: { included_credits: "%d" } }] } } },
  });
  const sig = "t=" + ts + ",v1=" + crypto.createHmac("sha256", webhookSecret).update(ts + "." + payload).digest("hex");
  const res = await fetch(webhookUrl, {
    method: "POST",
    headers: { "Content-Type": "application/json", "stripe-signature": sig },
    body: payload,
  });
  assert.ok(res.status >= 200 && res.status < 300, "Expected 2xx webhook response, got " + res.status);`, secretEnvVar, secretEnvVar, credits)
}
