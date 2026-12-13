package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	ProfileSubscriptionMetered = "subscription-metered"
	ProfileOneTimeCheckout     = "one-time-checkout"
)

// CheckoutDriverConfig is billingproof.driver.json for "profile": "one-time-checkout":
// apps that sell a single payment (Stripe Checkout in payment mode, a hosted
// invoice, or a PaymentIntent) rather than a subscription.
type CheckoutDriverConfig struct {
	Profile       string `json:"profile"`
	Name          string `json:"name"`
	Provider      string `json:"provider,omitempty"`
	BaseURL       string `json:"baseUrl,omitempty"`
	WebhookURL    string `json:"webhookUrl,omitempty"`
	WebhookSecret string `json:"webhookSecret,omitempty"`
	// CreatePayment is the request the real client sends to buy something.
	// Body may use {{customerId}}, {{email}} and {{orderRef}} (unique per call).
	// Fields maps response dot-paths: orderId, amountCents, stripeId.
	CreatePayment *ReadStateSpec `json:"createPayment"`
	// PriceFields lists body dot-paths a client could tamper with (e.g.
	// "seaRate", "items.0.unitPrice"). Default: every numeric body field whose
	// name looks like a price.
	PriceFields []string `json:"priceFields,omitempty"`
	// ReadOrderState reads one order. URL may use {{orderId}}.
	// Fields: paid (bool, or a status string), fulfillCount (int).
	ReadOrderState *ReadStateSpec `json:"readOrderState,omitempty"`
	// PaymentEvent is the webhook that marks the order paid when BillingProof
	// cannot see which Stripe object the app created: checkout.session.completed
	// (default), invoice.paid or payment_intent.succeeded.
	PaymentEvent string `json:"paymentEvent,omitempty"`
}

// PaymentRequest is one createPayment call: the body plus the values its
// URL and headers may reference.
type PaymentRequest struct {
	Body       any
	CustomerID string
	Email      string
	OrderRef   string
}

type CreateOutcome struct {
	StatusCode  int
	OrderID     string
	StripeID    string
	AmountCents *int64 // from the response, when fields.amountCents is mapped
}

type OrderState struct {
	Paid         bool
	FulfillCount *int
}

// CheckoutDriver is what the one-time-checkout invariants need.
type CheckoutDriver interface {
	Meta() Metadata
	CreateBody(customerID, email, orderRef string) any
	CreatePayment(ctx context.Context, req PaymentRequest) (CreateOutcome, error)
	// PriceFields returns the body paths to tamper with, and configured
	// priceFields that are not in the body.
	PriceFields(body any) (fields, missing []string)
	HasOrderState() bool
	MapsFulfillCount() bool
	ReadOrderState(ctx context.Context, orderID string) (OrderState, error)
	PaymentEvent() string
}

// CheckoutJSONDriver implements both Driver (so the CLI and MCP load it the
// same way) and CheckoutDriver. The subscription methods are never called for
// this profile.
type CheckoutJSONDriver struct {
	cfg     CheckoutDriverConfig
	inner   *JSONDriver // reuses doRequest and templating
	meta    Metadata
	baseURL string
}

// LoadDriverFile reads a driver JSON and returns the driver for its profile.
func LoadDriverFile(filePath, targetURLOverride, webhookSecretOverride string) (Driver, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read driver %s: %w", filePath, err)
	}
	var head struct {
		Profile string `json:"profile"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, fmt.Errorf("parse driver %s: %w", filePath, err)
	}
	switch head.Profile {
	case "", ProfileSubscriptionMetered:
		return LoadJSONDriver(filePath, targetURLOverride, webhookSecretOverride)
	case ProfileOneTimeCheckout:
		var cfg CheckoutDriverConfig
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, fmt.Errorf("parse driver %s: %w", filePath, err)
		}
		return NewCheckoutDriver(cfg, targetURLOverride, webhookSecretOverride)
	default:
		return nil, fmt.Errorf("driver %s: unknown profile %q (valid: %s, %s)", filePath, head.Profile, ProfileSubscriptionMetered, ProfileOneTimeCheckout)
	}
}

func NewCheckoutDriver(cfg CheckoutDriverConfig, targetURLOverride, webhookSecretOverride string) (*CheckoutJSONDriver, error) {
	if cfg.CreatePayment == nil || cfg.CreatePayment.URL == "" {
		return nil, fmt.Errorf("one-time-checkout driver requires createPayment")
	}
	baseURL := strings.TrimRight(expandEnvPlaceholder(cfg.BaseURL), "/")
	if baseURL == "" {
		if u, err := url.Parse(strings.ReplaceAll(cfg.CreatePayment.URL, "{{baseUrl}}", "")); err == nil && u.Scheme != "" && u.Host != "" {
			baseURL = fmt.Sprintf("%s://%s", u.Scheme, u.Host)
		}
	}
	if targetURLOverride != "" {
		baseURL = strings.TrimRight(targetURLOverride, "/")
	}
	webhookURL := strings.ReplaceAll(cfg.WebhookURL, "{{baseUrl}}", baseURL)
	if targetURLOverride != "" {
		webhookURL = overrideURLOrigin(webhookURL, baseURL)
	}
	secret := expandEnvPlaceholder(cfg.WebhookSecret)
	if webhookSecretOverride != "" {
		secret = webhookSecretOverride
	}
	name := cfg.Name
	if name == "" {
		name = "TargetApp"
	}
	inner := &JSONDriver{baseURL: baseURL, client: &http.Client{Timeout: 15 * time.Second}}
	return &CheckoutJSONDriver{
		cfg:     cfg,
		inner:   inner,
		baseURL: baseURL,
		meta: Metadata{
			Profile:       ProfileOneTimeCheckout,
			Name:          name,
			Provider:      normalizeProvider(cfg.Provider),
			WebhookURL:    webhookURL,
			WebhookSecret: secret,
		},
	}, nil
}

func (d *CheckoutJSONDriver) Meta() Metadata { return d.meta }

func (d *CheckoutJSONDriver) ProvisionTenant(context.Context, string, string) error { return nil }
func (d *CheckoutJSONDriver) ReadBillingState(context.Context, string) (BillingStateView, error) {
	return BillingStateView{}, fmt.Errorf("one-time-checkout driver has no billing state")
}
func (d *CheckoutJSONDriver) ConsumeUnit(context.Context, string, int) (ConsumeOutcome, error) {
	return ConsumeOutcome{}, fmt.Errorf("one-time-checkout driver has no metered usage")
}
func (d *CheckoutJSONDriver) SetOnDemand(context.Context, string, bool) error { return nil }

func (d *CheckoutJSONDriver) CreateBody(customerID, email, orderRef string) any {
	if d.cfg.CreatePayment.Body == nil {
		return nil
	}
	b := replaceInValue(d.cfg.CreatePayment.Body, "{{orderRef}}", orderRef)
	return interpolateValue(b, templateVars{baseURL: d.baseURL, customerID: customerID, email: email})
}

func (d *CheckoutJSONDriver) CreatePayment(ctx context.Context, req PaymentRequest) (CreateOutcome, error) {
	spec := d.cfg.CreatePayment.RequestSpec
	spec.Body = req.Body
	spec.URL = strings.ReplaceAll(spec.URL, "{{orderRef}}", url.QueryEscape(req.OrderRef))
	if len(spec.Headers) > 0 {
		h := make(map[string]string, len(spec.Headers))
		for k, v := range spec.Headers {
			h[k] = strings.ReplaceAll(v, "{{orderRef}}", req.OrderRef)
		}
		spec.Headers = h
	}
	resp, data, err := d.inner.doRequest(ctx, spec, templateVars{baseURL: d.baseURL, customerID: req.CustomerID, email: req.Email})
	if err != nil {
		return CreateOutcome{}, err
	}
	out := CreateOutcome{StatusCode: resp.StatusCode}
	var parsed any
	if json.Unmarshal(data, &parsed) != nil {
		return out, nil
	}
	fields := d.cfg.CreatePayment.Fields
	path := func(key, def string) string {
		if p, ok := fields[key]; ok && p != "" {
			return p
		}
		return def
	}
	out.OrderID = getStringAtPath(parsed, path("orderId", "orderId"), "")
	if out.OrderID == "" {
		out.OrderID = getStringAtPath(parsed, "id", "")
	}
	out.StripeID = getStringAtPath(parsed, path("stripeId", "stripeId"), "")
	if p, ok := fields["amountCents"]; ok && p != "" {
		if v, ok := extractPath(parsed, p); ok {
			if n, ok := toInt64(v); ok {
				out.AmountCents = &n
			}
		}
	}
	return out, nil
}

var (
	// Words are matched whole after splitting camelCase/snake_case keys, so
	// "squareFeet" is not a fee and "seaRatePerKg" is a rate.
	priceWords    = wordSet("price", "prices", "rate", "rates", "amount", "cost", "costs", "fee", "fees", "discount", "coupon", "charge", "tariff")
	weakWords     = wordSet("total", "subtotal")
	quantityWords = wordSet("weight", "qty", "quantity", "count", "units", "items", "kg", "lbs", "hours", "seats", "feet", "ft", "area", "length", "distance", "miles", "km")
)

func wordSet(ws ...string) map[string]bool {
	m := make(map[string]bool, len(ws))
	for _, w := range ws {
		m[w] = true
	}
	return m
}

// keyWords splits "seaRatePerKg", "unit_amount" or "URLRate" into lowercase
// words.
func keyWords(key string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	rs := []rune(key)
	for i, r := range rs {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
			continue
		case unicode.IsUpper(r) && len(cur) > 0:
			prevLower := unicode.IsLower(rs[i-1]) || unicode.IsDigit(rs[i-1])
			nextLower := i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if prevLower || (unicode.IsUpper(rs[i-1]) && nextLower) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return out
}

// gluedPriceWord catches run-together lowercase keys such as "unitprice" or
// "totalamount". fee and rate are left out ("coffee", "accurate").
func gluedPriceWord(w string) bool {
	for _, stem := range []string{"price", "amount", "cost", "discount"} {
		if len(w) > len(stem) && (strings.HasPrefix(w, stem) || strings.HasSuffix(w, stem)) {
			return true
		}
	}
	return false
}

// looksLikePrice: any price word; or a total/subtotal that isn't a quantity
// (totalWeightKg is a quantity).
func looksLikePrice(key string) bool {
	weak, qty := false, false
	for _, w := range keyWords(key) {
		switch {
		case priceWords[w]:
			return true
		case gluedPriceWord(w):
			return true
		case weakWords[w]:
			weak = true
		case quantityWords[w]:
			qty = true
		}
	}
	return weak && !qty
}

// PriceFields returns every numeric body field whose name looks like a price,
// plus the configured priceFields. Configured fields add to auto-detection;
// they never replace it.
func (d *CheckoutJSONDriver) PriceFields(body any) (fields, missing []string) {
	seen := map[string]bool{}
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				p := k
				if prefix != "" {
					p = prefix + "." + k
				}
				if _, isNum := toFloat(val); isNum && looksLikePrice(k) {
					seen[p] = true
					continue
				}
				walk(p, val)
			}
		case []any:
			for i, val := range x {
				walk(prefix+"."+strconv.Itoa(i), val)
			}
		}
	}
	walk("", body)
	for _, p := range d.cfg.PriceFields {
		if v, ok := GetAtPath(body, p); ok {
			if _, isNum := toFloat(v); isNum {
				seen[p] = true
				continue
			}
		}
		missing = append(missing, p)
	}
	for p := range seen {
		fields = append(fields, p)
	}
	sort.Strings(fields)
	return fields, missing
}

func (d *CheckoutJSONDriver) HasOrderState() bool { return d.cfg.ReadOrderState != nil }

func (d *CheckoutJSONDriver) MapsFulfillCount() bool {
	return d.cfg.ReadOrderState != nil && d.cfg.ReadOrderState.Fields["fulfillCount"] != ""
}

func (d *CheckoutJSONDriver) ReadOrderState(ctx context.Context, orderID string) (OrderState, error) {
	if d.cfg.ReadOrderState == nil {
		return OrderState{}, fmt.Errorf("readOrderState not configured")
	}
	spec := d.cfg.ReadOrderState.RequestSpec
	spec.URL = strings.ReplaceAll(spec.URL, "{{orderId}}", url.PathEscape(orderID))
	if spec.Body != nil {
		spec.Body = replaceInValue(spec.Body, "{{orderId}}", orderID)
	}
	resp, data, err := d.inner.doRequest(ctx, spec, templateVars{baseURL: d.baseURL})
	if err != nil {
		return OrderState{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return OrderState{}, fmt.Errorf("readOrderState returned HTTP %d", resp.StatusCode)
	}
	var parsed any
	if err := json.Unmarshal(data, &parsed); err != nil {
		return OrderState{}, fmt.Errorf("readOrderState: %w", err)
	}
	fields := d.cfg.ReadOrderState.Fields
	paidPath := fields["paid"]
	if paidPath == "" {
		paidPath = "paid"
	}
	st := OrderState{Paid: isPaidValue(parsed, paidPath)}
	if p := fields["fulfillCount"]; p != "" {
		n := getIntAtPath(parsed, p, 0)
		st.FulfillCount = &n
	}
	return st, nil
}

func (d *CheckoutJSONDriver) PaymentEvent() string {
	if d.cfg.PaymentEvent != "" {
		return d.cfg.PaymentEvent
	}
	return "checkout.session.completed"
}

var paidWords = map[string]bool{
	"paid": true, "fulfilled": true, "complete": true, "completed": true,
	"succeeded": true, "success": true, "shipped": true, "delivered": true, "true": true,
}

func isPaidValue(root any, path string) bool {
	v, ok := extractPath(root, path)
	if !ok {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return paidWords[strings.ToLower(strings.TrimSpace(x))]
	case float64:
		return x != 0
	}
	return false
}

func replaceInValue(v any, placeholder, value string) any {
	switch x := v.(type) {
	case string:
		return strings.ReplaceAll(x, placeholder, value)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = replaceInValue(val, placeholder, value)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = replaceInValue(val, placeholder, value)
		}
		return out
	default:
		return v
	}
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

func toInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		return int64(math.Round(x)), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, false
		}
		return int64(math.Round(f)), true
	}
	return 0, false
}

// SetAtPath returns a deep copy of body with the dot-path set to value,
// creating the key if it is missing. Numeric segments index arrays.
func SetAtPath(body any, path string, value any) any {
	parts := strings.Split(path, ".")
	var set func(cur any, i int) any
	set = func(cur any, i int) any {
		if i == len(parts) {
			return value
		}
		switch x := cur.(type) {
		case []any:
			idx, err := strconv.Atoi(parts[i])
			out := make([]any, len(x))
			copy(out, x)
			if err == nil && idx >= 0 && idx < len(out) {
				out[idx] = set(out[idx], i+1)
			}
			return out
		case map[string]any:
			out := make(map[string]any, len(x)+1)
			for k, v := range x {
				out[k] = v
			}
			out[parts[i]] = set(x[parts[i]], i+1)
			return out
		default:
			return set(map[string]any{}, i)
		}
	}
	return set(body, 0)
}

// GetAtPath reads a dot-path (numeric segments index arrays).
func GetAtPath(body any, path string) (any, bool) {
	cur := body
	for _, part := range strings.Split(path, ".") {
		switch x := cur.(type) {
		case map[string]any:
			v, ok := x[part]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			idx, err := strconv.Atoi(part)
			if err != nil || idx < 0 || idx >= len(x) {
				return nil, false
			}
			cur = x[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}
