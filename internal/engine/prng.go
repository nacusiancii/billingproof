package engine

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// RNG implements the Mulberry32 deterministic PRNG, bit-compatible with JS.
type RNG struct {
	state uint32
}

func NewRNG(seed uint32) *RNG {
	return &RNG{state: seed}
}

func (r *RNG) Float64() float64 {
	r.state += 0x6d2b79f5
	t := (r.state ^ (r.state >> 15)) * (1 | r.state)
	t = (t + (t^(t>>7))*(61|t)) ^ t
	return float64(t^(t>>14)) / 4294967296.0
}

func (r *RNG) Intn(n int) int {
	if n <= 0 {
		return 0
	}
	return int(math.Floor(r.Float64() * float64(n)))
}

func randHexBytes(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randID(prefix string, rng *RNG) string {
	v := uint32(math.Floor(rng.Float64() * float64(0xffffffff)))
	salt := randHexBytes(3)
	return fmt.Sprintf("%s_%08x%s", prefix, v, salt)
}

func RandomSeed(minVal, maxVal uint32) uint32 {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	span := maxVal - minVal + 1
	return minVal + (n % span)
}

type TenantIDs struct {
	CustomerID     string
	Email          string
	SubscriptionID string
	InvoiceID      string
	ReplayEventIDs map[string]string
}

func createFreshTenant(rng *RNG) *TenantIDs {
	custID := randID("cus_bp", rng)
	return &TenantIDs{
		CustomerID:     custID,
		Email:          fmt.Sprintf("%s@billingproof.test", custID),
		SubscriptionID: randID("sub_bp", rng),
		InvoiceID:      randID("in_bp", rng),
		ReplayEventIDs: make(map[string]string),
	}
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

func BuildSignedStripePayload(
	step ChaosStep,
	tenant *TenantIDs,
	webhookSecret string,
	defaultCredits int,
	rng *RNG,
) (payload []byte, signatureHeader string, eventID string, err error) {
	if step.ReplayKey != "" {
		if existing, ok := tenant.ReplayEventIDs[step.ReplayKey]; ok {
			eventID = existing
		} else {
			eventID = randID("evt_bp", rng)
			tenant.ReplayEventIDs[step.ReplayKey] = eventID
		}
	} else {
		eventID = randID("evt_bp", rng)
	}

	now := time.Now().Unix()
	amount := step.AmountCents
	if amount == 0 {
		amount = 2900
	}
	planCredits := step.PlanCredits
	if planCredits == 0 {
		planCredits = defaultCredits
	}

	var dataObject map[string]any
	switch step.EventType {
	case "checkout.session.completed":
		dataObject = map[string]any{
			"id":             randID("cs_bp", rng),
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
	case "invoice.paid":
		invID := randID("in_bp", rng)
		if step.ReplayKey != "" {
			invID = tenant.InvoiceID
		}
		billingReason := "subscription_create"
		if step.Stale {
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
	case "invoice.payment_failed":
		dataObject = map[string]any{
			"id":            randID("in_bp", rng),
			"object":        "invoice",
			"customer":      tenant.CustomerID,
			"subscription":  tenant.SubscriptionID,
			"amount_due":    amount,
			"status":        "open",
			"attempt_count": 3,
		}
	case "customer.subscription.deleted":
		dataObject = map[string]any{
			"id":          tenant.SubscriptionID,
			"object":      "subscription",
			"customer":    tenant.CustomerID,
			"status":      "canceled",
			"canceled_at": now,
		}
	case "customer.subscription.updated":
		st := step.CanonicalSubStatus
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
		return nil, "", "", fmt.Errorf("unsupported webhook event type: %q", step.EventType)
	}

	created := now
	if step.Stale {
		created = now - 120
	}

	event := map[string]any{
		"id":          eventID,
		"object":      "event",
		"api_version": "2024-12-18.acacia",
		"created":     created,
		"livemode":    false,
		"type":        step.EventType,
		"data":        map[string]any{"object": dataObject},
	}

	payload, err = json.Marshal(event)
	if err != nil {
		return nil, "", "", err
	}

	switch step.TamperSignature {
	case "missing":
		return payload, "", eventID, nil
	case "invalid":
		return payload, fmt.Sprintf("t=%d,v1=%s", now, strings.Repeat("0", 64)), eventID, nil
	default:
		return payload, SignStripeWebhook(payload, webhookSecret, now), eventID, nil
	}
}
