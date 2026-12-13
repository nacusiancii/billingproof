package proxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
)

// RecordedPayment is one money-moving object a target app asked Stripe to
// create through the shadow proxy. The one-time-checkout profile reads these
// to see what the app actually charged, independent of what its API returns.
//
// Kind is one of "checkout.session", "invoice", "invoiceitem",
// "payment_intent". Line items of a checkout session are summed into its
// AmountCents; invoice items are recorded separately and the invoice itself
// carries 0 (callers sum a window of records).
type RecordedPayment struct {
	Kind              string            `json:"kind"`
	ID                string            `json:"id"`
	AmountCents       int64             `json:"amountCents"`
	Currency          string            `json:"currency,omitempty"`
	Customer          string            `json:"customer,omitempty"`
	ClientReferenceID string            `json:"clientReferenceId,omitempty"`
	Metadata          map[string]string `json:"metadata,omitempty"`
	// CatalogItems lists prices the proxy never saw created, as "price_x*qty".
	// Their amount is unknown, so callers compare them by id and quantity.
	CatalogItems []string   `json:"catalogItems,omitempty"`
	Invoice      string     `json:"invoice,omitempty"` // invoice items only
	Paid         bool       `json:"paid,omitempty"`
	LineItems    []LineItem `json:"lineItems,omitempty"` // checkout sessions only
}

// LineItem is one checkout session line, served back on retrieve with
// expand[]=line_items and from /line_items.
type LineItem struct {
	Price      string `json:"price,omitempty"`
	UnitAmount int64  `json:"unitAmount"`
	Quantity   int64  `json:"quantity"`
}

var paymentSeq atomic.Int64

func nextPaymentID(prefix string) string {
	return fmt.Sprintf("%s_bp%06d", prefix, paymentSeq.Add(1))
}

// Payments returns every recorded payment object, oldest first.
func (p *Store) Payments() []RecordedPayment {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]RecordedPayment, len(p.payments))
	copy(out, p.payments)
	return out
}

// SetPaymentPaid marks a recorded checkout session, invoice or payment intent
// paid or unpaid, so an app that re-retrieves it in its webhook handler sees
// the same state the webhook claims.
func (p *Store) SetPaymentPaid(id string, paid bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.payments {
		if p.payments[i].ID == id {
			p.payments[i].Paid = paid
		}
	}
}

func (p *Store) recordPayment(rec RecordedPayment) {
	p.mu.Lock()
	p.payments = append(p.payments, rec)
	p.mu.Unlock()
}

// parseStripeBody reads a Stripe API request body. The official SDKs send
// application/x-www-form-urlencoded with bracket keys; hand-rolled clients may
// send JSON, which is flattened to the same bracket keys.
func parseStripeBody(raw string) url.Values {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") {
		var parsed map[string]any
		out := url.Values{}
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			flattenInto(out, "", parsed)
		}
		return out
	}
	vals, _ := url.ParseQuery(raw)
	if vals == nil {
		vals = url.Values{}
	}
	return vals
}

func flattenInto(out url.Values, prefix string, v any) {
	key := func(k string) string {
		if prefix == "" {
			return k
		}
		return prefix + "[" + k + "]"
	}
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			flattenInto(out, key(k), val)
		}
	case []any:
		for i, val := range x {
			flattenInto(out, key(strconv.Itoa(i)), val)
		}
	case nil:
	default:
		out.Set(prefix, fmt.Sprint(x))
	}
}

func metadataOf(vals url.Values, prefix string) map[string]string {
	md := map[string]string{}
	p := prefix + "metadata["
	for k, v := range vals {
		if strings.HasPrefix(k, p) && strings.HasSuffix(k, "]") && len(v) > 0 {
			md[strings.TrimSuffix(strings.TrimPrefix(k, p), "]")] = v[0]
		}
	}
	return md
}

func centsOf(vals url.Values, key string) (int64, bool) {
	s := vals.Get(key)
	if s == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return int64(f + 0.5*sign(f)), true
}

func sign(f float64) float64 {
	if f < 0 {
		return -1
	}
	return 1
}

func qtyOf(vals url.Values, key string) int64 {
	if n, ok := centsOf(vals, key); ok {
		return n
	}
	return 1
}

// bk builds a Stripe bracket key: bk("", "price_data", "unit_amount") is
// "price_data[unit_amount]"; bk("line_items[0]", "quantity") is
// "line_items[0][quantity]".
func bk(base string, segs ...string) string {
	out := base
	for _, s := range segs {
		if out == "" {
			out = s
		} else {
			out += "[" + s + "]"
		}
	}
	return out
}

// unitAmount resolves an inline price (price_data / unit_amount) or a price
// created earlier through this proxy. A catalog price the proxy never saw is
// server-authoritative by construction and counts as unknown (ok=false).
func (p *Store) unitAmount(vals url.Values, base string) (int64, bool) {
	for _, k := range []string{
		bk(base, "price_data", "unit_amount"), bk(base, "price_data", "unit_amount_decimal"),
		bk(base, "unit_amount"), bk(base, "unit_amount_decimal"),
	} {
		if n, ok := centsOf(vals, k); ok {
			return n, true
		}
	}
	if id := vals.Get(bk(base, "price")); id != "" {
		p.mu.RLock()
		n, ok := p.prices[id]
		p.mu.RUnlock()
		return n, ok
	}
	return 0, false
}

// StripePaymentRoutes serves the Stripe create/retrieve/list calls of a
// one-time payment flow. The Stripe provider mounts it on the shadow proxy.
func StripePaymentRoutes(w http.ResponseWriter, r *http.Request, body []byte, store *Store) bool {
	return store.handlePayments(w, r, string(body)) || store.handlePaymentReads(w, r)
}

// handlePayments serves the create endpoints a one-time payment flow calls.
// It returns false when the route is not a payment route.
func (p *Store) handlePayments(w http.ResponseWriter, r *http.Request, rawBody string) bool {
	path := r.URL.Path
	if r.Method != http.MethodPost {
		return false
	}
	vals := parseStripeBody(rawBody)
	currency := vals.Get("currency")

	switch {
	case path == "/v1/customers":
		id := nextPaymentID("cus")
		WriteJSON(w, http.StatusOK, map[string]any{"id": id, "object": "customer", "email": vals.Get("email"), "metadata": metadataOf(vals, "")})
		return true

	case path == "/v1/products":
		WriteJSON(w, http.StatusOK, map[string]any{"id": nextPaymentID("prod"), "object": "product", "name": vals.Get("name")})
		return true

	case path == "/v1/prices":
		id := nextPaymentID("price")
		amt, _ := centsOf(vals, "unit_amount")
		if amt == 0 {
			amt, _ = centsOf(vals, "unit_amount_decimal")
		}
		p.mu.Lock()
		p.prices[id] = amt
		p.mu.Unlock()
		WriteJSON(w, http.StatusOK, map[string]any{"id": id, "object": "price", "unit_amount": amt, "currency": currency})
		return true

	case path == "/v1/checkout/sessions":
		id := nextPaymentID("cs")
		var total int64
		var catalog []string
		var lines []LineItem
		for i := 0; ; i++ {
			base := fmt.Sprintf("line_items[%d]", i)
			found := false
			for k := range vals {
				if strings.HasPrefix(k, base+"[") {
					found = true
					break
				}
			}
			if !found {
				break
			}
			qty := qtyOf(vals, bk(base, "quantity"))
			priceID := vals.Get(bk(base, "price"))
			unit, ok := p.unitAmount(vals, base)
			if ok {
				total += unit * qty
			} else if priceID != "" {
				catalog = append(catalog, fmt.Sprintf("%s*%d", priceID, qty))
			}
			lines = append(lines, LineItem{Price: priceID, UnitAmount: unit, Quantity: qty})
			if c := vals.Get(bk(base, "price_data", "currency")); c != "" && currency == "" {
				currency = c
			}
		}
		mode := vals.Get("mode")
		if mode == "" {
			mode = "payment"
		}
		rec := RecordedPayment{Kind: "checkout.session", ID: id, AmountCents: total, Currency: currency,
			Customer: vals.Get("customer"), ClientReferenceID: vals.Get("client_reference_id"), Metadata: metadataOf(vals, ""),
			CatalogItems: catalog, LineItems: lines}
		p.recordPayment(rec)
		obj := p.paymentJSON(rec)
		obj["mode"] = mode
		WriteJSON(w, http.StatusOK, obj)
		return true

	case path == "/v1/payment_intents":
		id := nextPaymentID("pi")
		amt, _ := centsOf(vals, "amount")
		rec := RecordedPayment{Kind: "payment_intent", ID: id, AmountCents: amt, Currency: currency,
			Customer: vals.Get("customer"), Metadata: metadataOf(vals, "")}
		p.recordPayment(rec)
		WriteJSON(w, http.StatusOK, p.paymentJSON(rec))
		return true

	case path == "/v1/invoiceitems":
		id := nextPaymentID("ii")
		amt, ok := centsOf(vals, "amount")
		var catalog []string
		if !ok {
			qty := qtyOf(vals, "quantity")
			if unit, known := p.unitAmount(vals, ""); known {
				amt = unit * qty
			} else if pid := vals.Get("price"); pid != "" {
				catalog = []string{fmt.Sprintf("%s*%d", pid, qty)}
			}
		}
		p.recordPayment(RecordedPayment{Kind: "invoiceitem", ID: id, AmountCents: amt, Currency: currency,
			Customer: vals.Get("customer"), Metadata: metadataOf(vals, ""), CatalogItems: catalog, Invoice: vals.Get("invoice")})
		WriteJSON(w, http.StatusOK, map[string]any{"id": id, "object": "invoiceitem", "amount": amt, "currency": currency, "invoice": vals.Get("invoice")})
		return true

	case path == "/v1/invoices":
		id := nextPaymentID("in")
		rec := RecordedPayment{Kind: "invoice", ID: id, Currency: currency, Customer: vals.Get("customer"), Metadata: metadataOf(vals, "")}
		// Since API 2022-08-01 Stripe leaves pending items off unless asked.
		if vals.Get("pending_invoice_items_behavior") == "include" {
			p.attachPendingItems(rec.Customer, id)
		}
		p.recordPayment(rec)
		obj := p.paymentJSON(rec)
		obj["status"] = "draft"
		WriteJSON(w, http.StatusOK, obj)
		return true

	case strings.HasPrefix(path, "/v1/invoices/"):
		parts := strings.Split(strings.TrimPrefix(path, "/v1/invoices/"), "/")
		if len(parts) == 2 && (parts[1] == "finalize" || parts[1] == "send" || parts[1] == "pay") {
			rec := p.findPayment(parts[0])
			rec.ID = parts[0]
			rec.Kind = "invoice"
			WriteJSON(w, http.StatusOK, p.paymentJSON(rec))
			return true
		}
	}
	return false
}

var paymentRetrievePrefixes = map[string]string{
	"/v1/checkout/sessions/": "checkout.session",
	"/v1/invoices/":          "invoice",
	"/v1/payment_intents/":   "payment_intent",
}

var listPaths = map[string]bool{
	"/v1/customers": true, "/v1/prices": true, "/v1/products": true, "/v1/checkout/sessions": true,
	"/v1/invoices": true, "/v1/invoiceitems": true, "/v1/payment_intents": true, "/v1/charges": true,
}

// handlePaymentReads answers GET retrieve calls for recorded payment objects
// and list calls (empty), which apps commonly make before creating a payment
// or inside their webhook handler.
func (p *Store) handlePaymentReads(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	path := r.URL.Path
	if strings.HasPrefix(path, "/v1/prices/") {
		id := strings.TrimPrefix(path, "/v1/prices/")
		p.mu.RLock()
		amt, ok := p.prices[id]
		p.mu.RUnlock()
		if ok {
			WriteJSON(w, http.StatusOK, map[string]any{"id": id, "object": "price", "unit_amount": amt})
			return true
		}
		return false
	}
	if listPaths[path] {
		WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": []any{}, "has_more": false, "url": path})
		return true
	}
	for prefix, kind := range paymentRetrievePrefixes {
		if !strings.HasPrefix(path, prefix) {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(path, prefix), "/")
		rec := p.findPayment(parts[0])
		if rec.Kind != kind {
			return false
		}
		if len(parts) == 2 && parts[1] == "line_items" {
			WriteJSON(w, http.StatusOK, lineItemsJSON(rec))
			return true
		}
		if len(parts) == 1 {
			WriteJSON(w, http.StatusOK, p.paymentJSON(rec))
			return true
		}
	}
	return false
}

func lineItemsJSON(rec RecordedPayment) map[string]any {
	data := []any{}
	for i, li := range rec.LineItems {
		data = append(data, map[string]any{
			"id": fmt.Sprintf("li_%s_%d", rec.ID, i), "object": "item", "quantity": li.Quantity,
			"amount_total": li.UnitAmount * li.Quantity, "amount_subtotal": li.UnitAmount * li.Quantity, "currency": rec.Currency,
			"price": map[string]any{"id": li.Price, "object": "price", "unit_amount": li.UnitAmount},
		})
	}
	return map[string]any{"object": "list", "data": data, "has_more": false}
}

// attachPendingItems moves a customer's unattached invoice items onto a new
// invoice, as Stripe does when an invoice is created after its items.
func (p *Store) attachPendingItems(customer, invoiceID string) {
	if customer == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.payments {
		if p.payments[i].Kind == "invoiceitem" && p.payments[i].Invoice == "" && p.payments[i].Customer == customer {
			p.payments[i].Invoice = invoiceID
		}
	}
}

// invoiceTotal sums the invoice items attached to an invoice.
func (p *Store) invoiceTotal(id string) int64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var sum int64
	for _, rec := range p.payments {
		if rec.Kind == "invoiceitem" && rec.Invoice == id {
			sum += rec.AmountCents
		}
	}
	return sum
}

func (p *Store) paymentJSON(rec RecordedPayment) map[string]any {
	switch rec.Kind {
	case "invoice":
		total := p.invoiceTotal(rec.ID)
		status := "open"
		paid := int64(0)
		if rec.Paid {
			status, paid = "paid", total
		}
		return map[string]any{
			"id": rec.ID, "object": "invoice", "status": status, "paid": rec.Paid, "customer": rec.Customer, "currency": rec.Currency,
			"metadata": rec.Metadata, "amount_due": total, "total": total, "subtotal": total, "amount_paid": paid,
			"amount_remaining": total - paid, "hosted_invoice_url": "https://invoice.stripe.test/i/" + rec.ID,
			"invoice_pdf": "https://invoice.stripe.test/i/" + rec.ID + "/pdf",
		}
	case "payment_intent":
		status := "requires_payment_method"
		if rec.Paid {
			status = "succeeded"
		}
		received := int64(0)
		if rec.Paid {
			received = rec.AmountCents
		}
		return map[string]any{
			"id": rec.ID, "object": "payment_intent", "amount": rec.AmountCents, "amount_received": received, "currency": rec.Currency, "status": status,
			"client_secret": rec.ID + "_secret_bp", "metadata": rec.Metadata, "customer": rec.Customer,
		}
	default:
		ps := "unpaid"
		if rec.Paid {
			ps = "paid"
		}
		return map[string]any{
			"id": rec.ID, "object": "checkout.session", "url": "https://checkout.stripe.test/c/pay/" + rec.ID,
			"amount_total": rec.AmountCents, "currency": rec.Currency, "payment_status": ps, "status": map[bool]string{true: "complete", false: "open"}[rec.Paid],
			"client_reference_id": rec.ClientReferenceID, "metadata": rec.Metadata, "mode": "payment", "customer": rec.Customer,
			"line_items": lineItemsJSON(rec),
		}
	}
}

func (p *Store) findPayment(id string) RecordedPayment {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, rec := range p.payments {
		if rec.ID == id {
			return rec
		}
	}
	return RecordedPayment{ID: id}
}
