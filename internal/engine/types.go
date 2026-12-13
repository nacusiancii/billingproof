package engine

import (
	"strings"

	"github.com/nacusiancii/billingproof/internal/provider"
)

type InvariantID string

const (
	InvSig     InvariantID = "INV-SIG"
	InvIdem    InvariantID = "INV-IDEM"
	InvMono    InvariantID = "INV-MONO"
	InvRevoke  InvariantID = "INV-REVOKE"
	InvOverage InvariantID = "INV-OVERAGE"
	InvCommute InvariantID = "INV-COMMUTE"

	// one-time-checkout profile
	InvPrice   InvariantID = "INV-PRICE"
	InvPaySig  InvariantID = "INV-PAY-SIG"
	InvFulfill InvariantID = "INV-FULFILL"
	InvPayIdem InvariantID = "INV-PAY-IDEM"
)

var AllInvariants = []InvariantID{
	InvSig,
	InvIdem,
	InvMono,
	InvRevoke,
	InvOverage,
	InvCommute,
}

// CheckoutInvariants is the one-time-checkout profile (hosted invoices,
// Stripe Checkout in payment mode, PaymentIntents).
var CheckoutInvariants = []InvariantID{
	InvPrice,
	InvPaySig,
	InvFulfill,
	InvPayIdem,
}

// ProfileInvariants returns the invariants a driver profile is scored on.
func ProfileInvariants(profile string) []InvariantID {
	if profile == "one-time-checkout" {
		return CheckoutInvariants
	}
	return AllInvariants
}

// InvariantIDsFor lists a profile's invariant IDs for help and error text.
func InvariantIDsFor(profile string) string {
	ids := ProfileInvariants(profile)
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = string(id)
	}
	return strings.Join(parts, ", ")
}

var InvariantWeights = map[InvariantID]int{
	InvSig:     10,
	InvIdem:    20,
	InvMono:    20,
	InvRevoke:  15,
	InvOverage: 20,
	InvCommute: 15,

	InvPrice:   40,
	InvPaySig:  15,
	InvFulfill: 25,
	InvPayIdem: 20,
}

func IsValidInvariant(id InvariantID) bool {
	_, ok := InvariantWeights[id]
	return ok
}

type StepKind string

const (
	StepWebhook            StepKind = "webhook"
	StepSetOnDemand        StepKind = "set_on_demand"
	StepGenerate           StepKind = "generate"
	StepGenerateConcurrent StepKind = "generate_concurrent"
	StepCreatePayment      StepKind = "create_payment"
	StepReadOrder          StepKind = "read_order"
)

type ChaosStep struct {
	Kind               StepKind                `json:"kind"`
	ID                 string                  `json:"id"`
	Label              string                  `json:"label"`
	CanonicalEvent     provider.CanonicalEvent `json:"-"`
	EventType          string                  `json:"eventType,omitempty"`
	ReplayKey          string                  `json:"replayKey,omitempty"`
	TamperSignature    string                  `json:"tamperSignature,omitempty"` // "", "missing", "invalid"
	AmountCents        int                     `json:"amountCents,omitempty"`
	PlanCredits        int                     `json:"planCredits,omitempty"`
	CanonicalSubStatus string                  `json:"canonicalSubStatus,omitempty"`
	Stale              bool                    `json:"stale,omitempty"`
	Enabled            bool                    `json:"enabled,omitempty"`
	Units              int                     `json:"units,omitempty"`
	Parallel           int                     `json:"parallel,omitempty"`
	UnitsEach          int                     `json:"unitsEach,omitempty"`
}

type ReproStep struct {
	Kind      StepKind `json:"kind"`
	Label     string   `json:"label"`
	EventType string   `json:"eventType,omitempty"`
}

type CustomerSnapshot struct {
	CustomerID          string `json:"customerId"`
	Plan                string `json:"plan"`
	Status              string `json:"status"`
	IncludedCredits     int    `json:"includedCredits"`
	OnDemandOptIn       bool   `json:"onDemandOptIn"`
	OverageUnitsBilled  int    `json:"overageUnitsBilled"`
	OverageCostCents    int    `json:"overageCostCents"`
	LastGenerateStatus  *int   `json:"lastGenerateStatus"`
	LastGenerateAllowed *bool  `json:"lastGenerateAllowed"`
}

type ObservedTransition struct {
	From        string      `json:"from"`
	To          string      `json:"to"`
	Event       string      `json:"event"`
	InvariantID InvariantID `json:"invariantId"`
	Hazardous   bool        `json:"hazardous"`
	Count       int         `json:"count"`
}

type ConcurrencyTrials struct {
	Trials   int `json:"trials"`
	Failures int `json:"failures"`
}

type InvariantResult struct {
	ID                          InvariantID        `json:"id"`
	Weight                      int                `json:"weight"`
	EarnedPoints                int                `json:"earnedPoints"`
	Passed                      bool               `json:"passed"`
	Skipped                     bool               `json:"skipped,omitempty"`
	SkipReason                  string             `json:"skipReason,omitempty"`
	LivenessPassed              bool               `json:"livenessPassed"`
	FounderHeadline             string             `json:"founderHeadline"`
	FounderDetail               string             `json:"founderDetail"`
	EstimatedLeakPerIncidentUSD float64            `json:"estimatedLeakPerIncidentUsd"`
	MinimalRepro                []ReproStep        `json:"minimalRepro"`
	RawTraceLength              int                `json:"rawTraceLength"`
	ShrunkTraceLength           int                `json:"shrunkTraceLength"`
	DDMinEvaluations            int                `json:"ddminEvaluations"`
	Expected                    string             `json:"expected"`
	Observed                    string             `json:"observed"`
	FixClassHint                string             `json:"fixClassHint"`
	CustomerSnapshot            *CustomerSnapshot  `json:"customerSnapshot"`
	ConcurrencyTrials           *ConcurrencyTrials `json:"concurrencyTrials,omitempty"`
}

type StripeMeterReceipt struct {
	Mode                  string   `json:"mode"`
	TransitionsMetered    int      `json:"transitionsMetered"`
	ComputeCostCents      int      `json:"computeCostCents"`
	DefectsMetered        int      `json:"defectsMetered"`
	OutcomeCostCents      int      `json:"outcomeCostCents"`
	CostCents             int      `json:"costCents"`
	MeterEventID          string   `json:"meterEventId"`
	DefectMeterEventIDs   []string `json:"defectMeterEventIds"`
	LiveSubmitted         bool     `json:"liveSubmitted"`
	RemainingCreditsCents int      `json:"remainingCreditsCents"`
	BreakerUsed           int      `json:"breakerUsed"`
	BreakerLimit          int      `json:"breakerLimit"`
	BreakerTripped        bool     `json:"breakerTripped"`
}

type VerificationRun struct {
	Version             string               `json:"version"`
	RunID               string               `json:"runId"`
	Timestamp           string               `json:"timestamp"`
	TargetName          string               `json:"targetName"`
	Provider            string               `json:"provider,omitempty"`
	Profile             string               `json:"profile,omitempty"`
	SummaryLine         string               `json:"summaryLine"`
	Seed                uint32               `json:"seed"`
	HeldOutSeed         *uint32              `json:"heldOutSeed,omitempty"`
	HeldOutPassed       *bool                `json:"heldOutPassed,omitempty"`
	Only                []InvariantID        `json:"only,omitempty"`
	Score               int                  `json:"score"`
	MaxScore            int                  `json:"maxScore"`
	FailingCount        int                  `json:"failingCount"`
	SkippedCount        int                  `json:"skippedCount,omitempty"`
	TotalTransitions    int                  `json:"totalTransitions"`
	MeteredTransitions  int                  `json:"meteredTransitions"`
	DurationMs          int64                `json:"durationMs"`
	Invariants          []InvariantResult    `json:"invariants"`
	ObservedTransitions []ObservedTransition `json:"observedTransitions"`
	StripeReceipt       *StripeMeterReceipt  `json:"stripeReceipt,omitempty"`
}

type ReplayEvent struct {
	EventType string `json:"eventType"`
	ReplayKey string `json:"replayKey,omitempty"`
	Stale     bool   `json:"stale,omitempty"`
}

type ReplayStepSummary struct {
	Label     string `json:"label"`
	EventType string `json:"eventType"`
}

type ReplayResult struct {
	OriginalLength int                 `json:"originalLength"`
	MinimalLength  int                 `json:"minimalLength"`
	Evaluations    int                 `json:"evaluations"`
	MinimalSteps   []ReplayStepSummary `json:"minimalSteps"`
	Reproduced     bool                `json:"reproduced"`
}
