package provider

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/nacusiancii/billingproof/internal/proxy"
)

const DefaultName = "stripe"

// CanonicalEvent identifies a provider-agnostic billing lifecycle event used
// by the chaos engine and ddmin predicates.
type CanonicalEvent string

const (
	EventCheckoutCompleted CanonicalEvent = "checkout_completed"
	EventInvoicePaid       CanonicalEvent = "invoice_paid"
	EventPaymentFailed     CanonicalEvent = "payment_failed"
	EventSubUpdated        CanonicalEvent = "subscription_updated"
	EventSubCanceled       CanonicalEvent = "subscription_canceled"
)

// TenantIDs holds synthetic provider identifiers for one isolated verification trace.
type TenantIDs struct {
	CustomerID     string
	Email          string
	SubscriptionID string
	InvoiceID      string
	ReplayEventIDs map[string]string
}

// WebhookRequest describes a canonical webhook delivery for a provider to encode and sign.
type WebhookRequest struct {
	Event              CanonicalEvent
	ReplayKey          string
	TamperSignature    string // "", "missing", "invalid"
	AmountCents        int
	PlanCredits        int
	CanonicalSubStatus string
	Stale              bool
}

// BuiltWebhook is a provider-encoded HTTP webhook payload and headers ready to POST.
type BuiltWebhook struct {
	Payload []byte
	Headers map[string]string
	EventID string
}

// Provider adapts a payment provider's wire format (webhooks, signing, shadow proxy
// endpoints, and fix hints) to BillingProof's provider-agnostic chaos engine.
type Provider interface {
	Name() string
	DisplayName() string
	ProxyEnvVar() string
	ProxyExampleEnv(proxyURL string) string
	SignatureHeader() string

	NewTenant(randFloat func() float64) *TenantIDs
	EventName(ev CanonicalEvent) string
	ParseEvent(wireName string) (CanonicalEvent, bool)
	ReplayEventNames() []string

	BuildWebhook(req WebhookRequest, tenant *TenantIDs, secret string, defaultCredits int, randFloat func() float64) (*BuiltWebhook, error)
	ProxyHandler() proxy.RouteHandler

	FixHint(invariantID string) string
	DirectSmokeJS(credits int, secretEnvVar string) string
}

var registry = map[string]Provider{
	"stripe": newStripeProvider(),
}

// Get returns the registered provider for name (defaulting empty string to "stripe").
func Get(name string) (Provider, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		key = DefaultName
	}
	p, ok := registry[key]
	if !ok {
		return nil, fmt.Errorf("unknown provider %q (supported: %s)", name, strings.Join(Names(), ", "))
	}
	return p, nil
}

// Default returns the default Stripe provider.
func Default() Provider {
	return registry[DefaultName]
}

// Names returns all registered provider names in sorted order.
func Names() []string {
	names := make([]string, 0, len(registry))
	for k := range registry {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// AllProxyHandlers returns proxy route handlers for every registered provider in
// deterministic order.
func AllProxyHandlers() []proxy.RouteHandler {
	names := Names()
	handlers := make([]proxy.RouteHandler, 0, len(names))
	for _, name := range names {
		if h := registry[name].ProxyHandler(); h != nil {
			handlers = append(handlers, h)
		}
	}
	return handlers
}

// AllReplayEventNames returns the deduplicated union of wire webhook event names
// accepted by all registered providers.
func AllReplayEventNames() []string {
	seen := make(map[string]struct{})
	var out []string
	for _, name := range Names() {
		for _, ev := range registry[name].ReplayEventNames() {
			if _, ok := seen[ev]; ok {
				continue
			}
			seen[ev] = struct{}{}
			out = append(out, ev)
		}
	}
	return out
}

func randHexBytes(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randID(prefix string, randFloat func() float64) string {
	var f float64
	if randFloat != nil {
		f = randFloat()
	}
	v := uint32(math.Floor(f * float64(0xffffffff)))
	salt := randHexBytes(3)
	return fmt.Sprintf("%s_%08x%s", prefix, v, salt)
}
