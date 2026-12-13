package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/nacusiancii/billingproof/internal/driver"
	"github.com/nacusiancii/billingproof/internal/provider"
	"github.com/nacusiancii/billingproof/internal/proxy"
)

// The one-time-checkout profile scores apps that sell a single payment:
// Stripe Checkout in payment mode, a hosted invoice, or a PaymentIntent.
//
//   INV-PRICE    (40) the server, not the client, decides what is charged
//   INV-PAY-SIG  (15) unsigned or forged payment webhooks never mark an order paid
//   INV-FULFILL  (25) an order is paid only after a successful payment webhook
//   INV-PAY-IDEM (20) a redelivered payment webhook fulfills the order once
//
// An invariant the driver gives no way to observe is reported as skipped:
// it earns 0 points and is not counted as a failure, so the score stays
// honest about what was verified.

// injectedPriceKeys are fields a malicious client can add even when the real
// client never sends them.
var injectedPriceKeys = []string{"amount", "unitAmount", "unit_amount", "price", "total"}

type checkoutOrder struct {
	Status  int
	OrderID string
	Charged *int64 // cents the app asked Stripe to charge (proxy), else its response
	Catalog string // catalog prices the proxy can't price, as sorted "price_x*qty"
	Source  string // "stripe" or "response"
	// ProxyRead: the proxy was read before and after the call, so an empty
	// window really means the app made no Stripe call.
	ProxyRead bool
	Payment   *proxy.RecordedPayment
	StripeID  string
}

type checkoutRunner struct {
	ctx   context.Context
	cd    driver.CheckoutDriver
	meta  driver.Metadata
	proxy proxy.Backend
	rng   *RNG
	calls int
}

func (r *checkoutRunner) payments() []proxy.RecordedPayment {
	if r.proxy == nil {
		return nil
	}
	return r.proxy.Payments()
}

func (r *checkoutRunner) create(req driver.PaymentRequest) (checkoutOrder, error) {
	beforeList := r.payments()
	out, err := r.cd.CreatePayment(r.ctx, req)
	r.calls++
	if err != nil {
		return checkoutOrder{}, err
	}
	order := checkoutOrder{Status: out.StatusCode, OrderID: out.OrderID, StripeID: out.StripeID}
	all := r.payments()
	// A nil list means the proxy could not be read; never guess a window then.
	order.ProxyRead = beforeList != nil && all != nil && len(beforeList) <= len(all)
	if order.ProxyRead {
		window := all[len(beforeList):]
		if len(window) > 0 {
			var sum int64
			var catalog []string
			for i := range window {
				// An invoice item never attached to an invoice is never billed.
				if window[i].Kind == "invoiceitem" && window[i].Invoice == "" {
					continue
				}
				sum += window[i].AmountCents
				catalog = append(catalog, window[i].CatalogItems...)
				switch window[i].Kind {
				case "checkout.session", "invoice", "payment_intent":
					p := window[i]
					order.Payment = &p
				}
			}
			sort.Strings(catalog)
			order.Charged = &sum
			order.Catalog = strings.Join(catalog, ",")
			order.Source = "stripe"
			if order.Payment != nil && order.Payment.Kind == "invoice" {
				order.Payment.AmountCents = sum
			}
		}
	}
	if order.Charged == nil && out.AmountCents != nil {
		order.Charged = out.AmountCents
		order.Source = "response"
	}
	return order, nil
}

// sameCharge reports whether two orders charge the same: equal known cents
// and the same catalog prices and quantities.
func sameCharge(a, b checkoutOrder) bool {
	return a.Charged != nil && b.Charged != nil && *a.Charged == *b.Charged && a.Catalog == b.Catalog
}

func (o checkoutOrder) chargeLabel() string {
	if o.Charged == nil {
		return "nothing"
	}
	if o.Catalog != "" {
		return fmt.Sprintf("%s + catalog [%s]", usd(*o.Charged), o.Catalog)
	}
	return usd(*o.Charged)
}

// freshRequest builds the honest createPayment request for a new customer
// and a new orderRef.
func (r *checkoutRunner) freshRequest() driver.PaymentRequest {
	cust := randID("cus_bp", r.rng)
	req := driver.PaymentRequest{CustomerID: cust, Email: cust + "@billingproof.test", OrderRef: randID("ord_bp", r.rng)}
	req.Body = r.cd.CreateBody(req.CustomerID, req.Email, req.OrderRef)
	return req
}

// markPaid tells the shadow proxy what the next webhook claims, so an app
// that re-retrieves the Stripe object in its handler sees the same state.
func (r *checkoutRunner) markPaid(o checkoutOrder, paid bool) {
	if r.proxy != nil && o.Payment != nil {
		r.proxy.SetPaymentPaid(o.Payment.ID, paid)
	}
}

func (r *checkoutRunner) orderKey(o checkoutOrder, orderRef string) string {
	if o.OrderID != "" {
		return o.OrderID
	}
	return orderRef
}

func (r *checkoutRunner) readPaid(orderID string) (driver.OrderState, error) {
	st, err := r.cd.ReadOrderState(r.ctx, orderID)
	r.calls++
	return st, err
}

// paymentEvents returns the success and not-paid webhook types for the Stripe
// object the app created.
func (r *checkoutRunner) paymentEvents(o checkoutOrder) (success, unpaid string) {
	kind := ""
	if o.Payment != nil {
		kind = o.Payment.Kind
	} else {
		switch r.cd.PaymentEvent() {
		case "invoice.paid":
			kind = "invoice"
		case "payment_intent.succeeded":
			kind = "payment_intent"
		default:
			kind = "checkout.session"
		}
	}
	switch kind {
	case "invoice":
		return "invoice.paid", "invoice.payment_failed"
	case "payment_intent":
		return "payment_intent.succeeded", "payment_intent.payment_failed"
	default:
		return "checkout.session.completed", "checkout.session.completed:unpaid"
	}
}

// paymentObject mirrors back what the app sent Stripe (id, metadata,
// client_reference_id), so the app finds its order the way it would in
// production.
func (r *checkoutRunner) paymentObject(o checkoutOrder, orderKey, eventType string) (string, map[string]any) {
	id := o.StripeID
	md := map[string]string{"orderId": orderKey, "order_id": orderKey}
	ref := orderKey
	customer := ""
	currency := "usd"
	var amount int64
	if o.Charged != nil {
		amount = *o.Charged
	}
	if p := o.Payment; p != nil {
		id = p.ID
		if len(p.Metadata) > 0 {
			md = p.Metadata
		}
		if p.ClientReferenceID != "" {
			ref = p.ClientReferenceID
		}
		customer = p.Customer
		if p.Currency != "" {
			currency = p.Currency
		}
		amount = p.AmountCents
	}
	typ := eventType
	unpaid := strings.HasSuffix(eventType, ":unpaid")
	if unpaid {
		typ = strings.TrimSuffix(eventType, ":unpaid")
	}
	switch {
	case strings.HasPrefix(typ, "invoice."):
		if id == "" {
			id = randID("in_bp", r.rng)
		}
		paid := typ == "invoice.paid"
		obj := map[string]any{"id": id, "object": "invoice", "customer": customer, "currency": currency, "paid": paid,
			"amount_due": amount, "total": amount, "metadata": md, "status": map[bool]string{true: "paid", false: "open"}[paid]}
		if paid {
			obj["amount_paid"] = amount
		} else {
			obj["amount_paid"] = 0
			obj["attempt_count"] = 1
		}
		return typ, obj
	case strings.HasPrefix(typ, "payment_intent."):
		if id == "" {
			id = randID("pi_bp", r.rng)
		}
		ok := typ == "payment_intent.succeeded"
		obj := map[string]any{"id": id, "object": "payment_intent", "customer": customer, "currency": currency,
			"amount": amount, "metadata": md, "status": map[bool]string{true: "succeeded", false: "requires_payment_method"}[ok]}
		if ok {
			obj["amount_received"] = amount
		}
		return typ, obj
	default:
		if id == "" {
			id = randID("cs_bp", r.rng)
		}
		status := "paid"
		if unpaid {
			status = "unpaid"
		}
		return typ, map[string]any{"id": id, "object": "checkout.session", "mode": "payment", "customer": customer,
			"client_reference_id": ref, "metadata": md, "amount_total": amount, "currency": currency,
			"payment_status": status, "status": "complete"}
	}
}

// sendEvent posts a payment webhook. tamper is "", "missing" or "invalid".
func (r *checkoutRunner) sendEvent(eventID, typ string, obj map[string]any, tamper string) (int, error) {
	now := time.Now().Unix()
	payload, err := json.Marshal(map[string]any{
		"id": eventID, "object": "event", "api_version": "2024-12-18.acacia", "created": now,
		"livemode": false, "type": typ, "data": map[string]any{"object": obj},
	})
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(r.ctx, http.MethodPost, r.meta.WebhookURL, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	switch tamper {
	case "missing":
	case "invalid":
		req.Header.Set("Stripe-Signature", fmt.Sprintf("t=%d,v1=%s", now, strings.Repeat("0", 64)))
	default:
		req.Header.Set("Stripe-Signature", provider.SignStripeWebhook(payload, r.meta.WebhookSecret, now))
	}
	r.calls++
	resp, err := defaultHTTPClient.Do(req)
	if err != nil {
		return 0, nil // unreachable webhook scores as a failed delivery, not a crash
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

func randID(prefix string, rng *RNG) string {
	v := uint32(math.Floor(rng.Float64() * float64(0xffffffff)))
	return fmt.Sprintf("%s_%08x%s", prefix, v, randHexBytes(3))
}

func skipped(id InvariantID, reason, hint string) InvariantResult {
	return InvariantResult{
		ID:              id,
		Weight:          InvariantWeights[id],
		Skipped:         true,
		SkipReason:      reason,
		FounderHeadline: "Not verified: " + reason,
		Expected:        "Driver lets BillingProof observe this promise",
		Observed:        reason,
		FixClassHint:    hint,
		MinimalRepro:    []ReproStep{},
	}
}

func usd(c int64) string {
	if c < 0 {
		return fmt.Sprintf("-$%.2f", float64(-c)/100)
	}
	return fmt.Sprintf("$%.2f", float64(c)/100)
}

func RunCheckoutVerification(ctx context.Context, opts ChaosRunOptions) (*ChaosRunOutput, error) {
	cd, ok := opts.Driver.(driver.CheckoutDriver)
	if !ok {
		return nil, fmt.Errorf("driver does not support the one-time-checkout profile")
	}
	r := &checkoutRunner{ctx: ctx, cd: cd, meta: cd.Meta(), proxy: opts.Proxy, rng: NewRNG(opts.Seed)}

	selected := opts.Only
	if len(selected) == 0 {
		selected = CheckoutInvariants
	}
	want := map[InvariantID]bool{}
	for _, id := range selected {
		want[id] = true
	}

	var results []InvariantResult
	for _, id := range CheckoutInvariants {
		if !want[id] {
			continue
		}
		var res InvariantResult
		var err error
		switch id {
		case InvPrice:
			res, err = r.invPrice()
		case InvPaySig:
			res, err = r.invPaySig()
		case InvFulfill:
			res, err = r.invFulfill()
		case InvPayIdem:
			res, err = r.invPayIdem()
		}
		if err != nil {
			return nil, err
		}
		res.Weight = InvariantWeights[id]
		res.EarnedPoints = earned(res.Passed, res.Weight)
		if res.MinimalRepro == nil {
			res.MinimalRepro = []ReproStep{}
		}
		res.RawTraceLength = len(res.MinimalRepro)
		res.ShrunkTraceLength = len(res.MinimalRepro)
		results = append(results, res)
	}

	score, maxScore := 0, 0
	for _, inv := range results {
		score += inv.EarnedPoints
		maxScore += inv.Weight
	}
	return &ChaosRunOutput{
		Score:               score,
		MaxScore:            maxScore,
		Invariants:          results,
		ObservedTransitions: []ObservedTransition{},
		TotalTransitions:    r.calls,
	}, nil
}

func payStep(label string) ReproStep { return ReproStep{Kind: StepCreatePayment, Label: label} }

func (r *checkoutRunner) invPrice() (InvariantResult, error) {
	const hint = "Compute the price on the server from your own catalog or rate table. Ignore (or reject with 400) any price, rate, amount, total or discount the client sends, and pass only server-computed unit_amount/amount to Stripe."
	honestReq := r.freshRequest()
	honest, err := r.create(honestReq)
	if err != nil {
		return InvariantResult{}, err
	}
	if honest.Status < 200 || honest.Status >= 300 {
		return InvariantResult{
			ID: InvPrice, LivenessPassed: false,
			FounderHeadline: "Honest checkout request fails",
			FounderDetail:   "The unmodified createPayment request did not succeed, so price tampering could not be tested.",
			Expected:        "Honest createPayment -> 2xx",
			Observed:        fmt.Sprintf("createPayment returned HTTP %d", honest.Status),
			FixClassHint:    "Make the driver's createPayment request match what your real client sends, and start the app with STRIPE_API_BASE pointed at the BillingProof proxy (if it calls a Stripe endpoint the proxy doesn't serve, the honest request fails too).",
			MinimalRepro:    []ReproStep{payStep("POST createPayment (honest body)")},
		}, nil
	}
	if honest.Charged == nil {
		return skipped(InvPrice, "cannot see the charged amount",
			"Start the app with STRIPE_API_BASE=<billingproof proxy url> so BillingProof sees what it asks Stripe to charge, or map createPayment.fields.amountCents to the total in your response."), nil
	}
	if *honest.Charged <= 0 && honest.Catalog == "" {
		return InvariantResult{
			ID: InvPrice, FounderHeadline: "Honest checkout charges nothing",
			Expected:     "Honest createPayment charges a positive amount",
			Observed:     fmt.Sprintf("charged %s (source: %s)", usd(*honest.Charged), honest.Source),
			FixClassHint: "Check the driver body and that line items reach Stripe with unit_amount/amount.",
			MinimalRepro: []ReproStep{payStep("POST createPayment (honest body)")},
		}, nil
	}
	base := *honest.Charged

	type tamper struct {
		path  string
		value any
	}
	factor := []float64{0.01, 0.1}[r.rng.Intn(2)]
	var tampers []tamper
	fields, missing := r.cd.PriceFields(honestReq.Body)
	for _, p := range fields {
		v, _ := driver.GetAtPath(honestReq.Body, p)
		f, isNum := v.(float64)
		if !isNum {
			continue
		}
		low := strings.ToLower(p)
		switch {
		case strings.Contains(low, "discount") || strings.Contains(low, "coupon"):
			// One out-of-range value, plus one a range validator accepts
			// (90% as a fraction or as a percent).
			// An honest 0 could be a fraction or a percent: try both.
			switch {
			case f > 0 && f < 1:
				tampers = append(tampers, tamper{p, f*10 + 100}, tamper{p, 0.9})
			case f == 0:
				tampers = append(tampers, tamper{p, f*10 + 100}, tamper{p, float64(90)}, tamper{p, 0.9})
			default:
				tampers = append(tampers, tamper{p, f*10 + 100}, tamper{p, float64(90)})
			}
		case f == 0:
			tampers = append(tampers, tamper{p, float64(1)})
		case f == 1:
			// Strict positive-integer APIs reject 0.01 and -1; 2 still proves
			// the client controls the price.
			tampers = append(tampers, tamper{p, f * factor}, tamper{p, -f}, tamper{p, float64(2)})
		case f == math.Trunc(f) && f > 1:
			// Whole-number prices stay whole so strictly typed APIs can't
			// reject the tamper for its type alone.
			tampers = append(tampers, tamper{p, math.Max(1, math.Floor(f*factor))}, tamper{p, -f})
		default:
			tampers = append(tampers, tamper{p, f * factor}, tamper{p, -f})
		}
	}
	if m, isMap := honestReq.Body.(map[string]any); isMap || honestReq.Body == nil {
		for _, k := range injectedPriceKeys {
			if _, exists := m[k]; !exists {
				tampers = append(tampers, tamper{k, float64(1)})
			}
		}
	}

	var violations []string
	var repro []ReproStep
	var worst *checkoutOrder
	unread := 0
	for _, t := range tampers {
		// Every tamper is a new order, like a real attacker's request; reusing
		// the honest orderRef would let order-level dedupe hide the bug.
		req := r.freshRequest()
		req.Body = driver.SetAtPath(req.Body, t.path, t.value)
		o, err := r.create(req)
		if err != nil {
			return InvariantResult{}, err
		}
		if honest.Source == "stripe" && !o.ProxyRead {
			unread++
			continue // couldn't read the proxy for this call; can't judge it
		}
		if honest.Source == "stripe" && o.Source != "stripe" {
			// The honest order reached Stripe but this one didn't; an amount
			// in the app's own response doesn't make it charged.
			o.Charged, o.Catalog = nil, ""
		}
		if o.Status < 200 || o.Status >= 300 || sameCharge(o, honest) {
			continue
		}
		if o.Charged == nil && honest.Source == "response" {
			continue // the response didn't report an amount; can't judge
		}
		violations = append(violations, fmt.Sprintf("%s=%v charged %s", t.path, t.value, o.chargeLabel()))
		if len(repro) == 0 {
			repro = []ReproStep{payStep(fmt.Sprintf("POST createPayment with %s=%v (client-supplied)", t.path, t.value))}
		}
		if worst == nil || (o.Charged == nil) || (worst.Charged != nil && *o.Charged < *worst.Charged) {
			oc := o
			worst = &oc
		}
	}

	res := InvariantResult{
		ID: InvPrice, LivenessPassed: true,
		Expected:     fmt.Sprintf("Every tampered request is rejected or charges the honest %s", honest.chargeLabel()),
		FixClassHint: hint,
	}
	if len(violations) == 0 && len(tampers) > 0 && unread == len(tampers) {
		return skipped(InvPrice, "the shadow proxy could not be read during any tampered request",
			"Check the proxy is reachable and re-run."), nil
	}
	note := ""
	if unread > 0 {
		note = fmt.Sprintf("; %d tampers not judged (proxy unreadable)", unread)
	}
	if len(missing) > 0 {
		note += fmt.Sprintf("; priceFields not in body (ignored): %s", strings.Join(missing, ", "))
	}
	if len(violations) == 0 {
		res.Passed = true
		res.FounderHeadline = "Customers can't change what they pay"
		res.FounderDetail = fmt.Sprintf("%d tampered requests (%d client price fields + injected amount/price/total) were rejected or charged the honest %s.", len(tampers), len(fields), honest.chargeLabel())
		res.Observed = fmt.Sprintf("honest charge %s (source: %s); %d tampers held%s", honest.chargeLabel(), honest.Source, len(tampers)-unread, note)
		return res, nil
	}
	res.FounderHeadline = "Customers can set their own price at checkout"
	res.FounderDetail = fmt.Sprintf("The server trusted a client-supplied price: a request that should charge %s charged %s.", honest.chargeLabel(), worst.chargeLabel())
	if worst.Charged == nil {
		res.EstimatedLeakPerIncidentUSD = round2(float64(base) / 100)
	} else if *worst.Charged < base {
		res.EstimatedLeakPerIncidentUSD = round2(float64(base-*worst.Charged) / 100)
	}
	res.Observed = fmt.Sprintf("honest charge %s (source: %s); %s%s", honest.chargeLabel(), honest.Source, strings.Join(violations, "; "), note)
	res.MinimalRepro = repro
	return res, nil
}

func webhookSkipReason(r *checkoutRunner) string {
	if r.meta.WebhookURL == "" && !r.cd.HasOrderState() {
		return "no webhookUrl or readOrderState in the driver"
	}
	if r.meta.WebhookURL == "" {
		return "no webhookUrl in the driver"
	}
	if !r.cd.HasOrderState() {
		return "no readOrderState in the driver"
	}
	return ""
}

const webhookSetupHint = "Fulfill orders from a signed Stripe webhook, then add webhookUrl, webhookSecret and readOrderState (fields.paid) to billingproof.driver.json so BillingProof can verify it."

// newPaidOrder creates an honest order for the webhook invariants.
func (r *checkoutRunner) newOrder() (checkoutOrder, string, error) {
	req := r.freshRequest()
	o, err := r.create(req)
	if err != nil {
		return o, "", err
	}
	return o, r.orderKey(o, req.OrderRef), nil
}

func (r *checkoutRunner) invPaySig() (InvariantResult, error) {
	if reason := webhookSkipReason(r); reason != "" {
		return skipped(InvPaySig, reason, webhookSetupHint), nil
	}
	o, key, err := r.newOrder()
	if err != nil {
		return InvariantResult{}, err
	}
	success, _ := r.paymentEvents(o)
	typ, obj := r.paymentObject(o, key, success)
	before, _ := r.readPaid(key)
	// A forger claims the payment succeeded, but Stripe still says unpaid.
	r.markPaid(o, false)
	s1, _ := r.sendEvent(randID("evt_bp", r.rng), typ, obj, "missing")
	s2, _ := r.sendEvent(randID("evt_bp", r.rng), typ, obj, "invalid")
	afterForge, _ := r.readPaid(key)
	r.markPaid(o, true)
	live, _ := r.sendEvent(randID("evt_bp", r.rng), typ, obj, "")
	afterValid, _ := r.readPaid(key)

	rejected := func(s int) bool { return s == 400 || s == 401 || s == 403 }
	// Liveness needs the valid webhook itself to flip the order to paid.
	liveness := o.Status >= 200 && o.Status < 300 && !before.Paid && live >= 200 && live < 300 && afterValid.Paid
	noMutation := !afterForge.Paid
	passed := liveness && rejected(s1) && rejected(s2) && noMutation

	res := InvariantResult{
		ID: InvPaySig, Passed: passed, LivenessPassed: liveness,
		Expected:     fmt.Sprintf("Missing/forged signature on %s -> 400 and order stays unpaid; valid signature -> paid", typ),
		Observed:     fmt.Sprintf("forged statuses=[%d %d], paid after forge=%v; valid status=%d, paid after valid=%v", s1, s2, afterForge.Paid, live, afterValid.Paid),
		FixClassHint: "Verify the raw body with stripe.webhooks.constructEvent(rawBody, sig, secret) before reading the event, and return 400 on failure.",
		MinimalRepro: []ReproStep{payStep("POST createPayment"), {Kind: StepWebhook, EventType: typ, Label: typ + " (missing Stripe-Signature)"}, {Kind: StepWebhook, EventType: typ, Label: typ + " (forged Stripe-Signature)"}},
	}
	switch {
	case passed:
		res.FounderHeadline = "Forged payment webhooks can't mark orders paid"
		res.FounderDetail = "Unsigned and forged payment events were rejected with no state change."
	case before.Paid:
		res.FounderHeadline = "Orders count as paid before any payment webhook"
		res.FounderDetail = "The order read as paid right after creation, so signature checks can't be shown to protect it."
		res.FixClassHint = "Create orders unpaid and mark them paid only in the signed webhook handler."
	case !liveness:
		res.FounderHeadline = "A valid, signed payment webhook doesn't mark the order paid"
		res.FounderDetail = "BillingProof could not see the order become paid after a correctly signed payment event."
		res.FixClassHint = "Handle " + typ + " in your webhook: find the order by the Stripe object id, metadata or client_reference_id you set at creation, and mark it paid. Check readOrderState.fields.paid points at that flag."
	default:
		res.FounderHeadline = "Anyone can forge a payment webhook and get an order for free"
		res.FounderDetail = "Payment events without a valid Stripe signature were accepted or changed the order."
		res.EstimatedLeakPerIncidentUSD = chargedUSD(o)
	}
	return res, nil
}

func chargedUSD(o checkoutOrder) float64 {
	if o.Charged == nil {
		return 0
	}
	return round2(float64(*o.Charged) / 100)
}

func (r *checkoutRunner) invFulfill() (InvariantResult, error) {
	if reason := webhookSkipReason(r); reason != "" {
		return skipped(InvFulfill, reason, webhookSetupHint), nil
	}
	o, key, err := r.newOrder()
	if err != nil {
		return InvariantResult{}, err
	}
	success, unpaid := r.paymentEvents(o)
	afterCreate, _ := r.readPaid(key)
	utyp, uobj := r.paymentObject(o, key, unpaid)
	r.markPaid(o, false)
	_, _ = r.sendEvent(randID("evt_bp", r.rng), utyp, uobj, "")
	afterUnpaid, _ := r.readPaid(key)
	styp, sobj := r.paymentObject(o, key, success)
	r.markPaid(o, true)
	live, _ := r.sendEvent(randID("evt_bp", r.rng), styp, sobj, "")
	afterPaid, _ := r.readPaid(key)

	liveness := o.Status >= 200 && o.Status < 300 && live >= 200 && live < 300 && afterPaid.Paid
	passed := liveness && !afterCreate.Paid && !afterUnpaid.Paid
	unpaidLabel := utyp
	if unpaid == "checkout.session.completed:unpaid" {
		unpaidLabel = "checkout.session.completed (payment_status=unpaid)"
	}
	res := InvariantResult{
		ID: InvFulfill, Passed: passed, LivenessPassed: liveness,
		Expected:     fmt.Sprintf("Unpaid after creation and after %s; paid after %s", unpaidLabel, styp),
		Observed:     fmt.Sprintf("paid after create=%v, after %s=%v, after %s (HTTP %d)=%v", afterCreate.Paid, unpaidLabel, afterUnpaid.Paid, styp, live, afterPaid.Paid),
		FixClassHint: "Mark the order paid only inside the signed webhook handler, and only when payment_status === 'paid' (Checkout) or on invoice.paid / payment_intent.succeeded. Never on the redirect to success_url or on order creation.",
	}
	switch {
	case afterCreate.Paid:
		res.FounderHeadline = "Orders count as paid before the customer pays"
		res.FounderDetail = "The order read as paid right after creation, before any payment webhook."
		res.MinimalRepro = []ReproStep{payStep("POST createPayment"), {Kind: StepReadOrder, Label: "read order -> paid"}}
		res.EstimatedLeakPerIncidentUSD = chargedUSD(o)
	case afterUnpaid.Paid:
		res.FounderHeadline = "A failed or pending payment still fulfills the order"
		res.FounderDetail = unpaidLabel + " marked the order paid."
		res.MinimalRepro = []ReproStep{payStep("POST createPayment"), {Kind: StepWebhook, EventType: utyp, Label: unpaidLabel}}
		res.EstimatedLeakPerIncidentUSD = chargedUSD(o)
	case !liveness:
		res.FounderHeadline = "A successful payment doesn't mark the order paid"
		res.FounderDetail = "BillingProof could not see the order become paid after a correctly signed " + styp + "."
		res.MinimalRepro = []ReproStep{payStep("POST createPayment"), {Kind: StepWebhook, EventType: styp, Label: styp + " (valid)"}}
		res.FixClassHint = "Handle " + styp + ": find the order by the Stripe object id, metadata or client_reference_id you set at creation, and mark it paid. Check readOrderState.fields.paid points at that flag."
	default:
		res.FounderHeadline = "Orders are fulfilled only after Stripe confirms payment"
		res.FounderDetail = "Unpaid at creation and after a non-paid event; paid after the success webhook."
	}
	return res, nil
}

func (r *checkoutRunner) invPayIdem() (InvariantResult, error) {
	if reason := webhookSkipReason(r); reason != "" {
		return skipped(InvPayIdem, reason, webhookSetupHint), nil
	}
	if !r.cd.MapsFulfillCount() {
		return skipped(InvPayIdem, "no readOrderState.fields.fulfillCount in the driver",
			"Expose how many times the order was fulfilled (e.g. fulfillments, emailsSent, shipments) and map it as readOrderState.fields.fulfillCount."), nil
	}
	o, key, err := r.newOrder()
	if err != nil {
		return InvariantResult{}, err
	}
	success, _ := r.paymentEvents(o)
	typ, obj := r.paymentObject(o, key, success)
	eventID := randID("evt_bp", r.rng)
	r.markPaid(o, true)
	var statuses []int
	for i := 0; i < 3; i++ {
		s, _ := r.sendEvent(eventID, typ, obj, "")
		statuses = append(statuses, s)
	}
	st, _ := r.readPaid(key)
	count := -1
	if st.FulfillCount != nil {
		count = *st.FulfillCount
	}
	liveness := o.Status >= 200 && o.Status < 300 && len(statuses) > 0 && statuses[0] >= 200 && statuses[0] < 300 && st.Paid
	passed := liveness && all2xx(statuses) && count == 1
	res := InvariantResult{
		ID: InvPayIdem, Passed: passed, LivenessPassed: liveness,
		Expected:     fmt.Sprintf("%s delivered 3x with the same event id -> all 2xx, fulfillCount=1", typ),
		Observed:     fmt.Sprintf("statuses=%v, paid=%v, fulfillCount=%d", statuses, st.Paid, count),
		FixClassHint: "Record the processed event.id (or the Checkout Session / invoice id) in the same transaction that fulfills the order; return 200 without side effects when it was already processed.",
		MinimalRepro: []ReproStep{payStep("POST createPayment"), {Kind: StepWebhook, EventType: typ, Label: typ + " (valid)"}, {Kind: StepWebhook, EventType: typ, Label: typ + " (same event redelivered)"}},
	}
	switch {
	case passed:
		res.FounderHeadline = "Stripe retries fulfill each order exactly once"
		res.FounderDetail = "Redelivered payment events returned 200 without fulfilling again."
	case !liveness:
		res.FounderHeadline = "A successful payment doesn't mark the order paid"
		res.FounderDetail = "BillingProof could not see the order become paid after a signed " + typ + "."
	case count > 1:
		res.FounderHeadline = "Stripe webhook retries fulfill the same order more than once"
		res.FounderDetail = fmt.Sprintf("One payment was fulfilled %d times.", count)
		res.EstimatedLeakPerIncidentUSD = round2(chargedUSD(o) * float64(count-1))
	case !all2xx(statuses):
		res.FounderHeadline = "Redelivered payment webhooks are not handled cleanly"
		res.FounderDetail = "A redelivered event got a non-2xx response, so Stripe keeps retrying it."
	default:
		res.FounderHeadline = "Fulfillment count doesn't reflect the payment"
		res.FounderDetail = fmt.Sprintf("The order is paid but fulfillCount reads %d.", count)
		res.FixClassHint = "Point readOrderState.fields.fulfillCount at a counter your fulfillment code increments (e.g. fulfillments, emailsSent, shipments)."
	}
	return res, nil
}
