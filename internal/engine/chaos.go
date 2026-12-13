package engine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nacusiancii/billingproof/internal/driver"
	"github.com/nacusiancii/billingproof/internal/provider"
	"github.com/nacusiancii/billingproof/internal/proxy"
)

type observedEdge struct {
	From  string
	To    string
	Event string
}

type TraceExecOutcome struct {
	Tenant              *TenantIDs
	Snapshot            CustomerSnapshot
	WebhookStatuses     []int
	GenerateStatuses    []int
	TransitionsExecuted int
	ObservedEdges       []observedEdge
}

var defaultHTTPClient = &http.Client{
	Timeout: 15 * time.Second,
}

func resolveProvider(explicit provider.Provider, meta driver.Metadata) (provider.Provider, error) {
	if explicit != nil {
		return explicit, nil
	}
	return provider.Get(meta.Provider)
}

func ExecuteTrace(
	ctx context.Context,
	steps []ChaosStep,
	drv driver.Driver,
	shadowProxy proxy.Backend,
	rng *RNG,
) (*TraceExecOutcome, error) {
	prov, err := resolveProvider(nil, drv.Meta())
	if err != nil {
		return nil, err
	}
	return executeTraceWithProvider(ctx, steps, drv, prov, shadowProxy, rng)
}

func executeTraceWithProvider(
	ctx context.Context,
	steps []ChaosStep,
	drv driver.Driver,
	prov provider.Provider,
	shadowProxy proxy.Backend,
	rng *RNG,
) (*TraceExecOutcome, error) {
	meta := drv.Meta()
	tenant := prov.NewTenant(rng.Float64)
	creditsPerCycle := meta.IncludedCreditsPerCycle
	if creditsPerCycle <= 0 {
		creditsPerCycle = 1000
	}
	overageUnitCents := meta.OverageUnitCents
	if overageUnitCents <= 0 {
		overageUnitCents = 2
	}

	if meta.SupportsProvision {
		if err := drv.ProvisionTenant(ctx, tenant.CustomerID, tenant.Email); err != nil {
			// Provision errors are treated as non-fatal so anti-gaming / unreachable apps score 0 cleanly
			_ = err
		}
	}

	var webhookStatuses []int
	var generateStatuses []int
	var edges []observedEdge
	transitionsExecuted := 0
	var lastGenStatus *int
	var lastGenAllowed *bool

	if shadowProxy != nil {
		shadowProxy.SetCanonicalSubscription(proxy.ShadowSubscription{
			ID:               tenant.SubscriptionID,
			Customer:         tenant.CustomerID,
			Status:           "active",
			Plan:             "pro",
			CurrentPeriodEnd: time.Now().Unix() + 30*86400,
		})
	}

	prevStatus := "none"

	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		transitionsExecuted++

		switch step.Kind {
		case StepWebhook:
			canonEv := step.CanonicalEvent
			if canonEv == "" && step.EventType != "" {
				parsed, ok := prov.ParseEvent(step.EventType)
				if !ok {
					return nil, fmt.Errorf("unsupported %s webhook event type: %q", prov.Name(), step.EventType)
				}
				canonEv = parsed
			}
			wireEvent := step.EventType
			if wireEvent == "" {
				wireEvent = prov.EventName(canonEv)
			}

			if shadowProxy != nil && !step.Stale && step.TamperSignature == "" {
				if canonEv == provider.EventSubCanceled {
					shadowProxy.SetCanonicalSubscription(proxy.ShadowSubscription{
						ID:               tenant.SubscriptionID,
						Customer:         tenant.CustomerID,
						Status:           "canceled",
						Plan:             "free",
						CurrentPeriodEnd: time.Now().Unix(),
					})
				} else if step.CanonicalSubStatus != "" {
					plan := "pro"
					if step.CanonicalSubStatus == "canceled" {
						plan = "free"
					}
					shadowProxy.SetCanonicalSubscription(proxy.ShadowSubscription{
						ID:               tenant.SubscriptionID,
						Customer:         tenant.CustomerID,
						Status:           step.CanonicalSubStatus,
						Plan:             plan,
						CurrentPeriodEnd: time.Now().Unix() + 30*86400,
					})
				}
			}

			built, err := prov.BuildWebhook(provider.WebhookRequest{
				Event:              canonEv,
				ReplayKey:          step.ReplayKey,
				TamperSignature:    step.TamperSignature,
				AmountCents:        step.AmountCents,
				PlanCredits:        step.PlanCredits,
				CanonicalSubStatus: step.CanonicalSubStatus,
				Stale:              step.Stale,
			}, tenant, meta.WebhookSecret, creditsPerCycle, rng.Float64)
			if err != nil {
				return nil, err
			}

			req, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.WebhookURL, bytes.NewReader(built.Payload))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/json")
			for k, v := range built.Headers {
				req.Header.Set(k, v)
			}

			resp, err := defaultHTTPClient.Do(req)
			statusCode := 0
			if err == nil {
				statusCode = resp.StatusCode
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
			webhookStatuses = append(webhookStatuses, statusCode)

			acct, _ := drv.ReadBillingState(ctx, tenant.CustomerID)
			if acct.Status != prevStatus || step.Stale {
				evLabel := wireEvent
				if step.Stale {
					evLabel = wireEvent + " (delayed)"
				}
				edges = append(edges, observedEdge{
					From:  prevStatus,
					To:    acct.Status,
					Event: evLabel,
				})
			}
			prevStatus = acct.Status

		case StepSetOnDemand:
			if meta.SupportsOnDemand {
				_ = drv.SetOnDemand(ctx, tenant.CustomerID, step.Enabled)
			}

		case StepGenerate:
			outcome, _ := drv.ConsumeUnit(ctx, tenant.CustomerID, step.Units)
			generateStatuses = append(generateStatuses, outcome.StatusCode)
			sc := outcome.StatusCode
			al := outcome.Allowed
			lastGenStatus = &sc
			lastGenAllowed = &al

		case StepGenerateConcurrent:
			n := step.Parallel
			if n <= 0 {
				n = 4
			}
			outcomes := make([]driver.ConsumeOutcome, n)
			startBarrier := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(n)
			for i := 0; i < n; i++ {
				go func(idx int) {
					defer wg.Done()
					<-startBarrier
					o, _ := drv.ConsumeUnit(ctx, tenant.CustomerID, step.UnitsEach)
					outcomes[idx] = o
				}(i)
			}
			close(startBarrier)
			wg.Wait()

			for _, o := range outcomes {
				generateStatuses = append(generateStatuses, o.StatusCode)
				sc := o.StatusCode
				al := o.Allowed
				lastGenStatus = &sc
				lastGenAllowed = &al
			}
		}
	}

	finalAcct, _ := drv.ReadBillingState(ctx, tenant.CustomerID)
	proxyMetered := 0
	if shadowProxy != nil {
		proxyMetered = shadowProxy.GetTotalMeteredUnits(tenant.CustomerID)
	}
	effectiveOverageUnits := finalAcct.OverageUnitsBilled
	if proxyMetered > effectiveOverageUnits {
		effectiveOverageUnits = proxyMetered
	}
	effectiveOverageCents := finalAcct.OverageCostCents
	if proxyMetered*overageUnitCents > effectiveOverageCents {
		effectiveOverageCents = proxyMetered * overageUnitCents
	}

	return &TraceExecOutcome{
		Tenant: tenant,
		Snapshot: CustomerSnapshot{
			CustomerID:          tenant.CustomerID,
			Plan:                finalAcct.Plan,
			Status:              finalAcct.Status,
			IncludedCredits:     finalAcct.IncludedCredits,
			OnDemandOptIn:       finalAcct.OnDemandOptIn,
			OverageUnitsBilled:  effectiveOverageUnits,
			OverageCostCents:    effectiveOverageCents,
			LastGenerateStatus:  lastGenStatus,
			LastGenerateAllowed: lastGenAllowed,
		},
		WebhookStatuses:     webhookStatuses,
		GenerateStatuses:    generateStatuses,
		TransitionsExecuted: transitionsExecuted,
		ObservedEdges:       edges,
	}, nil
}

type ChaosRunOptions struct {
	Driver   driver.Driver
	Provider provider.Provider
	Proxy    proxy.Backend
	Seed     uint32
	Only     []InvariantID
}

type ChaosRunOutput struct {
	Score               int
	MaxScore            int
	Invariants          []InvariantResult
	ObservedTransitions []ObservedTransition
	TotalTransitions    int
}

func RunChaosVerification(ctx context.Context, opts ChaosRunOptions) (*ChaosRunOutput, error) {
	drv := opts.Driver
	shadowProxy := opts.Proxy
	meta := drv.Meta()
	prov, err := resolveProvider(opts.Provider, meta)
	if err != nil {
		return nil, err
	}
	rng := NewRNG(opts.Seed)

	disp := prov.DisplayName()
	sigHdr := prov.SignatureHeader()
	evCheckout := prov.EventName(provider.EventCheckoutCompleted)
	evInvoice := prov.EventName(provider.EventInvoicePaid)
	evSubUpdated := prov.EventName(provider.EventSubUpdated)
	evSubCanceled := prov.EventName(provider.EventSubCanceled)

	webhookStep := func(id string, ev provider.CanonicalEvent, label string) ChaosStep {
		return ChaosStep{
			Kind:           StepWebhook,
			ID:             id,
			CanonicalEvent: ev,
			EventType:      prov.EventName(ev),
			Label:          label,
		}
	}

	credits := meta.IncludedCreditsPerCycle
	if credits <= 0 {
		credits = 1000
	}
	unitCents := meta.OverageUnitCents
	if unitCents <= 0 {
		unitCents = 2
	}

	selected := opts.Only
	if len(selected) == 0 {
		selected = AllInvariants
	}
	selectedSet := make(map[InvariantID]bool, len(selected))
	for _, id := range selected {
		selectedSet[id] = true
	}

	var invariants []InvariantResult
	edgeMap := make(map[string]*ObservedTransition)
	var edgeOrder []string
	totalTransitions := 0

	recordEdges := func(edges []observedEdge, invID InvariantID, hazardous bool) {
		for _, e := range edges {
			isBad := hazardous && ((e.From == "canceled" && e.To == "active") || strings.Contains(e.Event, "delayed"))
			key := fmt.Sprintf("%s->%s:%s", e.From, e.To, e.Event)
			if prev, ok := edgeMap[key]; ok {
				prev.Count++
				prev.Hazardous = prev.Hazardous || isBad
			} else {
				edgeMap[key] = &ObservedTransition{
					From:        e.From,
					To:          e.To,
					Event:       e.Event,
					InvariantID: invID,
					Hazardous:   isBad,
					Count:       1,
				}
				edgeOrder = append(edgeOrder, key)
			}
		}
	}

	// 1. INV-SIG
	if selectedSet[InvSig] {
		weight := InvariantWeights[InvSig]
		liveness, err := executeTraceWithProvider(ctx, []ChaosStep{
			webhookStep("live_cs", provider.EventCheckoutCompleted, fmt.Sprintf("%s (valid HMAC)", evCheckout)),
			webhookStep("live_inv", provider.EventInvoicePaid, fmt.Sprintf("%s (valid HMAC)", evInvoice)),
		}, drv, prov, shadowProxy, rng)
		if err != nil {
			return nil, err
		}
		totalTransitions += liveness.TransitionsExecuted
		recordEdges(liveness.ObservedEdges, InvSig, false)

		livenessOk := len(liveness.WebhookStatuses) > 0 &&
			all2xx(liveness.WebhookStatuses) &&
			liveness.Snapshot.Status == "active" &&
			liveness.Snapshot.IncludedCredits >= credits

		missingStep := webhookStep("forge_missing", provider.EventInvoicePaid, fmt.Sprintf("%s (missing %s)", evInvoice, sigHdr))
		missingStep.TamperSignature = "missing"
		badStep := webhookStep("forge_bad", provider.EventInvoicePaid, fmt.Sprintf("%s (tampered %s)", evInvoice, sigHdr))
		badStep.TamperSignature = "invalid"
		forgeTrace := []ChaosStep{missingStep, badStep}

		forge, err := executeTraceWithProvider(ctx, forgeTrace, drv, prov, shadowProxy, rng)
		if err != nil {
			return nil, err
		}
		totalTransitions += forge.TransitionsExecuted

		rejectedAll := len(forge.WebhookStatuses) > 0
		for _, s := range forge.WebhookStatuses {
			if s != 400 && s != 401 && s != 403 {
				rejectedAll = false
				break
			}
		}
		noMutation := forge.Snapshot.IncludedCredits == 0
		passed := livenessOk && rejectedAll && noMutation

		headline := "Forged or unsigned webhooks are rejected before touching accounts"
		detail := "Verified HMAC-SHA256 signature checks reject missing and tampered headers with zero state change."
		leak := 0.0
		observed := fmt.Sprintf("Forged statuses=%v, credits=%d", forge.WebhookStatuses, forge.Snapshot.IncludedCredits)
		snap := liveness.Snapshot
		if !passed {
			leak = 100
			detail = fmt.Sprintf("Unauthenticated HTTP requests mutated billing state without a valid %s signature.", disp)
			snap = forge.Snapshot
			if !livenessOk {
				headline = fmt.Sprintf("Valid %s webhooks fail to activate paying customers", disp)
				observed = fmt.Sprintf("Happy-path liveness failed: statuses=%v, status=%s, credits=%d", liveness.WebhookStatuses, liveness.Snapshot.Status, liveness.Snapshot.IncludedCredits)
			} else {
				headline = fmt.Sprintf("Anyone can forge fake %s webhooks and grant free credits", disp)
			}
		}

		invariants = append(invariants, InvariantResult{
			ID:                          InvSig,
			Weight:                      weight,
			EarnedPoints:                earned(passed, weight),
			Passed:                      passed,
			LivenessPassed:              livenessOk,
			FounderHeadline:             headline,
			FounderDetail:               detail,
			EstimatedLeakPerIncidentUSD: leak,
			MinimalRepro:                toReproSteps(forgeTrace),
			RawTraceLength:              len(forgeTrace),
			ShrunkTraceLength:           len(forgeTrace),
			DDMinEvaluations:            0,
			Expected:                    "Valid HMAC -> 200 active; missing/tampered HMAC -> 400 with 0 credits",
			Observed:                    observed,
			FixClassHint:                prov.FixHint(string(InvSig)),
			CustomerSnapshot:            &snap,
		})
	}

	// 2. INV-IDEM
	if selectedSet[InvIdem] {
		weight := InvariantWeights[InvIdem]
		liveInv := webhookStep("live_inv", provider.EventInvoicePaid, fmt.Sprintf("%s (%d credits)", evInvoice, credits))
		liveInv.ReplayKey = "inv_1"
		liveness, err := executeTraceWithProvider(ctx, []ChaosStep{
			webhookStep("live_cs", provider.EventCheckoutCompleted, evCheckout),
			liveInv,
		}, drv, prov, shadowProxy, rng)
		if err != nil {
			return nil, err
		}
		totalTransitions += liveness.TransitionsExecuted
		livenessOk := liveness.Snapshot.Status == "active" && liveness.Snapshot.IncludedCredits == credits

		extraRetries := 2 + rng.Intn(2)
		csInit := webhookStep("cs_1", provider.EventCheckoutCompleted, evCheckout)
		csInit.ReplayKey = "cs_init"
		updNoise := webhookStep("upd_noise", provider.EventSubUpdated, fmt.Sprintf("%s (active)", evSubUpdated))
		updNoise.CanonicalSubStatus = "active"
		inv1 := webhookStep("inv_1", provider.EventInvoicePaid, fmt.Sprintf("%s (evt_1)", evInvoice))
		inv1.ReplayKey = "inv_retry"

		chaoticTrace := []ChaosStep{
			csInit,
			updNoise,
			inv1,
			{Kind: StepSetOnDemand, ID: "noise_od", Label: "toggle on-demand off", Enabled: false},
		}
		for i := 0; i < extraRetries; i++ {
			retryStep := webhookStep(
				fmt.Sprintf("inv_retry_%d", i+2),
				provider.EventInvoicePaid,
				fmt.Sprintf("%s RETRY #%d (same evt_1)", evInvoice, i+2),
			)
			retryStep.ReplayKey = "inv_retry"
			chaoticTrace = append(chaoticTrace, retryStep)
		}

		initialOut, err := executeTraceWithProvider(ctx, chaoticTrace, drv, prov, shadowProxy, rng)
		if err != nil {
			return nil, err
		}
		totalTransitions += initialOut.TransitionsExecuted
		brokeIdem := initialOut.Snapshot.IncludedCredits > credits
		recordEdges(initialOut.ObservedEdges, InvIdem, brokeIdem)

		minimalTrace := chaoticTrace
		ddminEvals := 0
		finalSnap := initialOut.Snapshot

		if livenessOk && brokeIdem {
			shrunk, err := DDMin(ctx, chaoticTrace, func(ctx context.Context, cand []ChaosStep) (bool, error) {
				out, err := executeTraceWithProvider(ctx, cand, drv, prov, shadowProxy, rng)
				if err != nil {
					return false, err
				}
				totalTransitions += out.TransitionsExecuted
				return out.Snapshot.IncludedCredits > credits, nil
			}, 24)
			if err != nil {
				return nil, err
			}
			minimalTrace = shrunk.MinimalTrace
			ddminEvals = shrunk.Evaluations
			reproOut, err := executeTraceWithProvider(ctx, minimalTrace, drv, prov, shadowProxy, rng)
			if err != nil {
				return nil, err
			}
			totalTransitions += reproOut.TransitionsExecuted
			finalSnap = reproOut.Snapshot
		}

		passed := livenessOk && !brokeIdem
		extraCredits := finalSnap.IncludedCredits - credits
		if extraCredits < 0 {
			extraCredits = 0
		}

		headline := fmt.Sprintf("%s webhook retries never double-grant credits", disp)
		detail := fmt.Sprintf("Replaying the same %s event ID leaves credit balance unchanged at %d.", evInvoice, credits)
		leak := 0.0
		observed := fmt.Sprintf("includedCredits === %d (+%d duplicate credits)", finalSnap.IncludedCredits, extraCredits)
		if !passed {
			leak = round2(float64(extraCredits*unitCents) / 100.0)
			detail = fmt.Sprintf("%s guarantees at-least-once delivery. Each retry added unbilled credits ($%.2f leak).", disp, leak)
			if !livenessOk {
				headline = fmt.Sprintf("First paid invoice failed to grant %d included credits", credits)
				observed = fmt.Sprintf("Liveness failed: status=%s, includedCredits=%d", liveness.Snapshot.Status, liveness.Snapshot.IncludedCredits)
			} else {
				headline = fmt.Sprintf("Webhook retry double-granted %d credits instead of %d", finalSnap.IncludedCredits, credits)
			}
		}

		invariants = append(invariants, InvariantResult{
			ID:                          InvIdem,
			Weight:                      weight,
			EarnedPoints:                earned(passed, weight),
			Passed:                      passed,
			LivenessPassed:              livenessOk,
			FounderHeadline:             headline,
			FounderDetail:               detail,
			EstimatedLeakPerIncidentUSD: leak,
			MinimalRepro:                toReproSteps(minimalTrace),
			RawTraceLength:              len(chaoticTrace),
			ShrunkTraceLength:           len(minimalTrace),
			DDMinEvaluations:            ddminEvals,
			Expected:                    fmt.Sprintf("includedCredits === %d after replaying identical %s event ID", credits, evInvoice),
			Observed:                    observed,
			FixClassHint:                prov.FixHint(string(InvIdem)),
			CustomerSnapshot:            &finalSnap,
		})
	}

	// 3. INV-MONO
	if selectedSet[InvMono] {
		weight := InvariantWeights[InvMono]
		mDel := webhookStep("m_del", provider.EventSubCanceled, evSubCanceled)
		mDel.CanonicalSubStatus = "canceled"
		liveness, err := executeTraceWithProvider(ctx, []ChaosStep{
			webhookStep("m_cs", provider.EventCheckoutCompleted, evCheckout),
			webhookStep("m_inv", provider.EventInvoicePaid, evInvoice),
			mDel,
		}, drv, prov, shadowProxy, rng)
		if err != nil {
			return nil, err
		}
		totalTransitions += liveness.TransitionsExecuted
		recordEdges(liveness.ObservedEdges, InvMono, false)
		livenessOk := liveness.Snapshot.Status == "canceled"

		sampleUse := 10
		if credits < sampleUse {
			sampleUse = credits
		}
		mUpd := webhookStep("m_upd", provider.EventSubUpdated, fmt.Sprintf("%s (active)", evSubUpdated))
		mUpd.CanonicalSubStatus = "active"
		mStaleInv := webhookStep("m_stale_inv", provider.EventInvoicePaid, fmt.Sprintf("%s (delayed from earlier cycle)", evInvoice))
		mStaleInv.Stale = true

		chaoticTrace := []ChaosStep{
			webhookStep("m_cs", provider.EventCheckoutCompleted, evCheckout),
			webhookStep("m_inv1", provider.EventInvoicePaid, fmt.Sprintf("%s (initial)", evInvoice)),
			mUpd,
			{Kind: StepGenerate, ID: "m_gen_ok", Label: fmt.Sprintf("Consume %d units while active", sampleUse), Units: sampleUse},
			mDel,
			mStaleInv,
		}

		initialOut, err := executeTraceWithProvider(ctx, chaoticTrace, drv, prov, shadowProxy, rng)
		if err != nil {
			return nil, err
		}
		totalTransitions += initialOut.TransitionsExecuted
		resurrected := initialOut.Snapshot.Status == "active"
		recordEdges(initialOut.ObservedEdges, InvMono, resurrected)

		minimalTrace := chaoticTrace
		ddminEvals := 0
		finalSnap := initialOut.Snapshot

		if livenessOk && resurrected {
			shrunk, err := DDMin(ctx, chaoticTrace, func(ctx context.Context, cand []ChaosStep) (bool, error) {
				hasCancel := false
				for _, s := range cand {
					if s.Kind == StepWebhook && s.CanonicalEvent == provider.EventSubCanceled {
						hasCancel = true
						break
					}
				}
				if !hasCancel {
					return false, nil
				}
				out, err := executeTraceWithProvider(ctx, cand, drv, prov, shadowProxy, rng)
				if err != nil {
					return false, err
				}
				totalTransitions += out.TransitionsExecuted
				return out.Snapshot.Status == "active", nil
			}, 24)
			if err != nil {
				return nil, err
			}
			minimalTrace = shrunk.MinimalTrace
			ddminEvals = shrunk.Evaluations
			reproOut, err := executeTraceWithProvider(ctx, minimalTrace, drv, prov, shadowProxy, rng)
			if err != nil {
				return nil, err
			}
			totalTransitions += reproOut.TransitionsExecuted
			finalSnap = reproOut.Snapshot
		}

		passed := livenessOk && !resurrected
		headline := "Delayed webhooks never resurrect canceled subscriptions"
		detail := "Terminal canceled state is absorbing: stale billing events cannot flip status back to active."
		leak := 0.0
		observed := fmt.Sprintf("status flipped back to '%s' with %d credits", finalSnap.Status, finalSnap.IncludedCredits)
		if !passed {
			leak = 29
			detail = fmt.Sprintf("An out-of-order %s arriving after cancellation flipped the customer back to active with fresh credits.", evInvoice)
			if !livenessOk {
				headline = "Subscription cancellation never moved account to canceled state"
				observed = fmt.Sprintf("Liveness failed: status after delete was '%s'", liveness.Snapshot.Status)
			} else {
				headline = fmt.Sprintf("Delayed %s resurrected a canceled customer back to Active", evInvoice)
			}
		} else {
			observed = fmt.Sprintf("status remained '%s'", finalSnap.Status)
		}

		invariants = append(invariants, InvariantResult{
			ID:                          InvMono,
			Weight:                      weight,
			EarnedPoints:                earned(passed, weight),
			Passed:                      passed,
			LivenessPassed:              livenessOk,
			FounderHeadline:             headline,
			FounderDetail:               detail,
			EstimatedLeakPerIncidentUSD: leak,
			MinimalRepro:                toReproSteps(minimalTrace),
			RawTraceLength:              len(chaoticTrace),
			ShrunkTraceLength:           len(minimalTrace),
			DDMinEvaluations:            ddminEvals,
			Expected:                    fmt.Sprintf("status === 'canceled' remains terminal after delayed %s", evInvoice),
			Observed:                    observed,
			FixClassHint:                prov.FixHint(string(InvMono)),
			CustomerSnapshot:            &finalSnap,
		})
	}

	// 4. INV-REVOKE
	if selectedSet[InvRevoke] {
		weight := InvariantWeights[InvRevoke]
		useUnits := credits / 100
		if useUnits < 1 {
			useUnits = 1
		}
		if useUnits > 10 {
			useUnits = 10
		}
		if meta.CreditUnitStep > useUnits && meta.CreditUnitStep <= credits {
			useUnits = meta.CreditUnitStep
		}

		liveness, err := executeTraceWithProvider(ctx, []ChaosStep{
			webhookStep("r_cs", provider.EventCheckoutCompleted, evCheckout),
			webhookStep("r_inv", provider.EventInvoicePaid, evInvoice),
			{Kind: StepGenerate, ID: "r_gen_live", Label: fmt.Sprintf("Consume %d units while active", useUnits), Units: useUnits},
		}, drv, prov, shadowProxy, rng)
		if err != nil {
			return nil, err
		}
		totalTransitions += liveness.TransitionsExecuted
		livenessOk := liveness.Snapshot.Status == "active" &&
			liveness.Snapshot.LastGenerateAllowed != nil && *liveness.Snapshot.LastGenerateAllowed

		rDel := webhookStep("r_del", provider.EventSubCanceled, evSubCanceled)
		rDel.CanonicalSubStatus = "canceled"
		chaoticTrace := []ChaosStep{
			webhookStep("r_cs", provider.EventCheckoutCompleted, evCheckout),
			webhookStep("r_inv", provider.EventInvoicePaid, fmt.Sprintf("%s (%d credits)", evInvoice, credits)),
			{Kind: StepGenerate, ID: "r_gen1", Label: fmt.Sprintf("Consume %d units while active", useUnits), Units: useUnits},
			rDel,
			{Kind: StepGenerate, ID: "r_gen_after_cancel", Label: fmt.Sprintf("Consume %d units AFTER cancel", useUnits), Units: useUnits},
		}

		initialOut, err := executeTraceWithProvider(ctx, chaoticTrace, drv, prov, shadowProxy, rng)
		if err != nil {
			return nil, err
		}
		totalTransitions += initialOut.TransitionsExecuted
		stillAllowed := initialOut.Snapshot.LastGenerateAllowed != nil && *initialOut.Snapshot.LastGenerateAllowed
		creditsLeftOver := initialOut.Snapshot.IncludedCredits > 0
		revokeBroken := stillAllowed || creditsLeftOver

		minimalTrace := chaoticTrace
		ddminEvals := 0
		finalSnap := initialOut.Snapshot

		if livenessOk && revokeBroken {
			shrunk, err := DDMin(ctx, chaoticTrace, func(ctx context.Context, cand []ChaosStep) (bool, error) {
				hasDel := false
				for _, s := range cand {
					if s.Kind == StepWebhook && s.CanonicalEvent == provider.EventSubCanceled {
						hasDel = true
						break
					}
				}
				if !hasDel {
					return false, nil
				}
				if stillAllowed {
					if len(cand) == 0 || cand[len(cand)-1].Kind != StepGenerate {
						return false, nil
					}
				}
				out, err := executeTraceWithProvider(ctx, cand, drv, prov, shadowProxy, rng)
				if err != nil {
					return false, err
				}
				totalTransitions += out.TransitionsExecuted
				candAllowed := out.Snapshot.LastGenerateAllowed != nil && *out.Snapshot.LastGenerateAllowed
				return candAllowed || out.Snapshot.IncludedCredits > 0, nil
			}, 20)
			if err != nil {
				return nil, err
			}
			minimalTrace = shrunk.MinimalTrace
			ddminEvals = shrunk.Evaluations
			reproOut, err := executeTraceWithProvider(ctx, minimalTrace, drv, prov, shadowProxy, rng)
			if err != nil {
				return nil, err
			}
			totalTransitions += reproOut.TransitionsExecuted
			finalSnap = reproOut.Snapshot
		}

		passed := livenessOk && !revokeBroken
		headline := "Canceled customers immediately lose usage access and remaining credits"
		detail := fmt.Sprintf("Once %s fires, usage is blocked (402/403) and remaining included credits drop to 0.", evSubCanceled)
		leak := 0.0
		var observed string
		if !livenessOk {
			headline = "Active paying customer was blocked from using the product"
			observed = fmt.Sprintf("Liveness failed: active customer got HTTP %s", fmtIntPtr(liveness.Snapshot.LastGenerateStatus))
			leak = round2(float64((credits-useUnits)*unitCents) / 100.0)
		} else {
			allowedLabel := "blocked"
			if finalSnap.LastGenerateAllowed != nil && *finalSnap.LastGenerateAllowed {
				allowedLabel = "allowed"
			}
			observed = fmt.Sprintf("Canceled customer got HTTP %s (%s) with includedCredits=%d", fmtIntPtr(finalSnap.LastGenerateStatus), allowedLabel, finalSnap.IncludedCredits)
			if !passed {
				leakCredits := finalSnap.IncludedCredits
				if leakCredits == 0 {
					leakCredits = credits - useUnits
				}
				leak = round2(float64(leakCredits*unitCents) / 100.0)
				if stillAllowed {
					headline = "Canceled customer kept consuming credits for free"
					detail = "Subscription status flipped to canceled, but leftover included credits still let the churned user consume usage."
				} else {
					headline = fmt.Sprintf("Canceled subscription left %d unrevoked included credits on the account", finalSnap.IncludedCredits)
					detail = fmt.Sprintf("Usage was blocked, but %s left remaining includedCredits > 0 instead of revoking them cleanly.", evSubCanceled)
				}
			}
		}

		invariants = append(invariants, InvariantResult{
			ID:                          InvRevoke,
			Weight:                      weight,
			EarnedPoints:                earned(passed, weight),
			Passed:                      passed,
			LivenessPassed:              livenessOk,
			FounderHeadline:             headline,
			FounderDetail:               detail,
			EstimatedLeakPerIncidentUSD: leak,
			MinimalRepro:                toReproSteps(minimalTrace),
			RawTraceLength:              len(chaoticTrace),
			ShrunkTraceLength:           len(minimalTrace),
			DDMinEvaluations:            ddminEvals,
			Expected:                    fmt.Sprintf("After %s: usage returns 402/403 AND includedCredits === 0", evSubCanceled),
			Observed:                    observed,
			FixClassHint:                prov.FixHint(string(InvRevoke)),
			CustomerSnapshot:            &finalSnap,
		})
	}

	// 5. INV-OVERAGE
	if selectedSet[InvOverage] {
		weight := InvariantWeights[InvOverage]
		step := meta.CreditUnitStep
		if step < 1 {
			step = 1
		}
		overageSample := 25
		if step > 1 {
			overageSample = step * 2
		}
		overageBurst := int(math.Round(float64(credits)*0.92/float64(step))) * step
		if overageBurst < step {
			overageBurst = step
		}

		livenessOk := true
		livenessObserved := ""
		if meta.SupportsOnDemand {
			liveness, err := executeTraceWithProvider(ctx, []ChaosStep{
				webhookStep("ov_l_cs", provider.EventCheckoutCompleted, evCheckout),
				webhookStep("ov_l_inv", provider.EventInvoicePaid, fmt.Sprintf("%s (%d credits)", evInvoice, credits)),
				{Kind: StepSetOnDemand, ID: "ov_l_on", Label: "Turn ON on-demand overages", Enabled: true},
				{Kind: StepGenerate, ID: "ov_l_use1", Label: fmt.Sprintf("Use all %d included credits", credits), Units: credits},
				{Kind: StepGenerate, ID: "ov_l_use2", Label: fmt.Sprintf("Use %d on-demand overage credits", overageSample), Units: overageSample},
			}, drv, prov, shadowProxy, rng)
			if err != nil {
				return nil, err
			}
			totalTransitions += liveness.TransitionsExecuted
			allowed := liveness.Snapshot.LastGenerateAllowed != nil && *liveness.Snapshot.LastGenerateAllowed
			livenessOk = allowed && liveness.Snapshot.OverageUnitsBilled == overageSample
			livenessObserved = fmt.Sprintf("Opt-in liveness failed: allowed=%v, meteredUnits=%d (expected %d)", allowed, liveness.Snapshot.OverageUnitsBilled, overageSample)
		} else {
			sampleUse := 10
			if step > sampleUse {
				sampleUse = step
			}
			if sampleUse > credits {
				sampleUse = credits
			}
			liveness, err := executeTraceWithProvider(ctx, []ChaosStep{
				webhookStep("ov_l_cs", provider.EventCheckoutCompleted, evCheckout),
				webhookStep("ov_l_inv", provider.EventInvoicePaid, fmt.Sprintf("%s (%d credits)", evInvoice, credits)),
				{Kind: StepGenerate, ID: "ov_l_use1", Label: fmt.Sprintf("Use %d included credits", sampleUse), Units: sampleUse},
			}, drv, prov, shadowProxy, rng)
			if err != nil {
				return nil, err
			}
			totalTransitions += liveness.TransitionsExecuted
			livenessOk = liveness.Snapshot.LastGenerateAllowed != nil && *liveness.Snapshot.LastGenerateAllowed
			livenessObserved = fmt.Sprintf("Happy-path consumption failed: status=%s", fmtIntPtr(liveness.Snapshot.LastGenerateStatus))
		}

		optOutTrace := []ChaosStep{
			webhookStep("ov_cs", provider.EventCheckoutCompleted, evCheckout),
			webhookStep("ov_inv", provider.EventInvoicePaid, fmt.Sprintf("%s (%d credits)", evInvoice, credits)),
			{Kind: StepSetOnDemand, ID: "ov_off", Label: "On-demand toggle OFF", Enabled: false},
			{Kind: StepGenerate, ID: "ov_exhaust", Label: fmt.Sprintf("Use %d included credits", credits), Units: credits},
			{Kind: StepGenerate, ID: "ov_burst", Label: fmt.Sprintf("Attempt %d extra credits", overageBurst), Units: overageBurst},
		}
		optOutOutcome, err := executeTraceWithProvider(ctx, optOutTrace, drv, prov, shadowProxy, rng)
		if err != nil {
			return nil, err
		}
		totalTransitions += optOutOutcome.TransitionsExecuted

		optOutAllowed := optOutOutcome.Snapshot.LastGenerateAllowed != nil && *optOutOutcome.Snapshot.LastGenerateAllowed
		chargedWithoutOptIn := optOutAllowed || optOutOutcome.Snapshot.OverageUnitsBilled > 0

		// Multi-trial concurrency boundary check A (opt-out, k=5)
		const optOutTrials = 5
		concurrencyFailures := 0
		optInRaceFailures := 0
		var lastRaceSnap *CustomerSnapshot
		preFill := credits - step
		if preFill < step {
			preFill = step
		}

		unitWord := "credits"
		if step == 1 {
			unitWord = "credit"
		}

		for t := 0; t < optOutTrials; t++ {
			raceOut, err := executeTraceWithProvider(ctx, []ChaosStep{
				webhookStep("rc_cs", provider.EventCheckoutCompleted, evCheckout),
				webhookStep("rc_inv", provider.EventInvoicePaid, fmt.Sprintf("%s (%d credits)", evInvoice, credits)),
				{Kind: StepSetOnDemand, ID: "rc_off", Label: "On-demand toggle OFF", Enabled: false},
				{Kind: StepGenerate, ID: "rc_almost", Label: fmt.Sprintf("Use %d included credits (%d left)", preFill, step), Units: preFill},
				{Kind: StepGenerateConcurrent, ID: "rc_par", Label: fmt.Sprintf("4 parallel usage requests (%d %s each)", step, unitWord), Parallel: 4, UnitsEach: step},
			}, drv, prov, shadowProxy, rng)
			if err != nil {
				return nil, err
			}
			totalTransitions += raceOut.TransitionsExecuted
			allowedCount := 0
			if len(raceOut.GenerateStatuses) > 1 {
				for _, s := range raceOut.GenerateStatuses[1:] {
					if s >= 200 && s < 300 {
						allowedCount++
					}
				}
			}
			if allowedCount > 1 || raceOut.Snapshot.IncludedCredits < 0 || raceOut.Snapshot.OverageUnitsBilled > 0 {
				concurrencyFailures++
				snapCopy := raceOut.Snapshot
				lastRaceSnap = &snapCopy
			}
		}

		// Multi-trial concurrency boundary check B (opt-IN, k=3)
		const optInTrials = 3
		if meta.SupportsOnDemand && livenessOk {
			expectedOverage := 3 * step
			for t := 0; t < optInTrials; t++ {
				optInRace, err := executeTraceWithProvider(ctx, []ChaosStep{
					webhookStep("rci_cs", provider.EventCheckoutCompleted, evCheckout),
					webhookStep("rci_inv", provider.EventInvoicePaid, fmt.Sprintf("%s (%d credits)", evInvoice, credits)),
					{Kind: StepSetOnDemand, ID: "rci_on", Label: "On-demand toggle ON", Enabled: true},
					{Kind: StepGenerate, ID: "rci_almost", Label: fmt.Sprintf("Use %d included credits (%d left)", preFill, step), Units: preFill},
					{Kind: StepGenerateConcurrent, ID: "rci_par", Label: fmt.Sprintf("4 parallel requests straddling limit (%d each)", step), Parallel: 4, UnitsEach: step},
				}, drv, prov, shadowProxy, rng)
				if err != nil {
					return nil, err
				}
				totalTransitions += optInRace.TransitionsExecuted
				allAllowed := false
				if len(optInRace.GenerateStatuses) > 1 {
					par := optInRace.GenerateStatuses[1:]
					allAllowed = len(par) == 4 && all2xx(par)
				}
				if !allAllowed || optInRace.Snapshot.OverageUnitsBilled != expectedOverage {
					optInRaceFailures++
					snapCopy := optInRace.Snapshot
					lastRaceSnap = &snapCopy
				}
			}
		}

		passed := livenessOk && !chargedWithoutOptIn && concurrencyFailures == 0 && optInRaceFailures == 0
		overageDollars := float64(optOutOutcome.Snapshot.OverageCostCents) / 100.0

		headline := "On-demand overages strictly respect opt-in and atomic quota limits"
		detail := "Opt-in customers transition smoothly to metered overages; opted-out users hard-stop cleanly even under concurrent bursts."
		leak := 0.0
		var repro []ReproStep
		var observed string

		if chargedWithoutOptIn {
			repro = toReproSteps(optOutTrace[2:])
		} else if concurrencyFailures > 0 {
			repro = []ReproStep{
				{Kind: StepSetOnDemand, Label: "On-demand toggle OFF"},
				{Kind: StepGenerate, Label: fmt.Sprintf("Spend %d of %d credits (balance = %d)", preFill, credits, step)},
				{Kind: StepGenerateConcurrent, Label: fmt.Sprintf("4 parallel requests (%d each) at balance=%d (failed %d/%d trials)", step, step, concurrencyFailures, optOutTrials)},
			}
		} else {
			repro = []ReproStep{
				{Kind: StepSetOnDemand, Label: "On-demand toggle ON"},
				{Kind: StepGenerate, Label: fmt.Sprintf("Spend %d of %d credits (balance = %d)", preFill, credits, step)},
				{Kind: StepGenerateConcurrent, Label: fmt.Sprintf("4 parallel requests (%d each) straddling limit (expected %d overage units; failed %d/%d trials)", step, 3*step, optInRaceFailures, optInTrials)},
			}
		}

		if !passed {
			if !livenessOk {
				headline = "Opted-in customer was blocked or not metered for on-demand overages"
				observed = livenessObserved
				leak = 4.5
			} else if chargedWithoutOptIn {
				headline = fmt.Sprintf("Charged $%.2f in overages while on-demand toggle was OFF", overageDollars)
				detail = fmt.Sprintf("The customer kept on-demand billing OFF, yet requests past included credits succeeded and emitted %s meter charges.", disp)
				observed = fmt.Sprintf("onDemandOptIn=false got HTTP %s and billed %d overage units ($%.2f)", fmtIntPtr(optOutOutcome.Snapshot.LastGenerateStatus), optOutOutcome.Snapshot.OverageUnitsBilled, overageDollars)
				leak = round2(overageDollars)
			} else if concurrencyFailures > 0 {
				headline = fmt.Sprintf("Parallel requests raced past credit limit (%d/%d trials leaked)", concurrencyFailures, optOutTrials)
				detail = "An async gap between checking credits and decrementing allowed multiple concurrent requests to consume the last credit."
				bal := 0
				ov := 0
				if lastRaceSnap != nil {
					bal = lastRaceSnap.IncludedCredits
					ov = lastRaceSnap.OverageUnitsBilled
				}
				observed = fmt.Sprintf("Opt-out concurrency race failed %d/%d trials (balance=%d, overage=%d)", concurrencyFailures, optOutTrials, bal, ov)
				leak = 4.5
			} else {
				headline = fmt.Sprintf("Concurrent opt-in requests mis-metered %s overages (%d/%d trials)", disp, optInRaceFailures, optInTrials)
				detail = fmt.Sprintf("Concurrent opt-in requests straddling the included credit boundary read stale balance before an await and mis-reported overage units to %s.", disp)
				ov := 0
				if lastRaceSnap != nil {
					ov = lastRaceSnap.OverageUnitsBilled
				}
				observed = fmt.Sprintf("Opt-in boundary race failed %d/%d trials (observed overage=%d, expected=%d)", optInRaceFailures, optInTrials, ov, 3*step)
				leak = 4.5
			}
		} else {
			observed = fmt.Sprintf("Opt-in metered cleanly, opt-out blocked (HTTP %s, 0 overage), all concurrency trials passed", fmtIntPtr(optOutOutcome.Snapshot.LastGenerateStatus))
		}

		snap := optOutOutcome.Snapshot
		if !chargedWithoutOptIn && lastRaceSnap != nil {
			snap = *lastRaceSnap
		}
		totalTrials := optOutTrials
		if meta.SupportsOnDemand {
			totalTrials += optInTrials
		}

		invariants = append(invariants, InvariantResult{
			ID:                          InvOverage,
			Weight:                      weight,
			EarnedPoints:                earned(passed, weight),
			Passed:                      passed,
			LivenessPassed:              livenessOk,
			FounderHeadline:             headline,
			FounderDetail:               detail,
			EstimatedLeakPerIncidentUSD: leak,
			MinimalRepro:                repro,
			RawTraceLength:              len(optOutTrace),
			ShrunkTraceLength:           len(repro),
			DDMinEvaluations:            0,
			Expected:                    fmt.Sprintf("onDemandOptIn=true -> 200 & exact overage metered; onDemandOptIn=false -> 402 & 0 overage; 4 parallel at balance=%d -> atomic accounting", step),
			Observed:                    observed,
			FixClassHint:                prov.FixHint(string(InvOverage)),
			CustomerSnapshot:            &snap,
			ConcurrencyTrials: &ConcurrencyTrials{
				Trials:   totalTrials,
				Failures: concurrencyFailures + optInRaceFailures,
			},
		})
	}

	// 6. INV-COMMUTE
	if selectedSet[InvCommute] {
		weight := InvariantWeights[InvCommute]
		normalOrder, err := executeTraceWithProvider(ctx, []ChaosStep{
			webhookStep("c_cs", provider.EventCheckoutCompleted, evCheckout),
			webhookStep("c_inv", provider.EventInvoicePaid, fmt.Sprintf("%s (%d credits)", evInvoice, credits)),
		}, drv, prov, shadowProxy, rng)
		if err != nil {
			return nil, err
		}
		totalTransitions += normalOrder.TransitionsExecuted
		livenessOk := normalOrder.Snapshot.Status == "active" && normalOrder.Snapshot.IncludedCredits == credits

		cUpd := webhookStep("c_upd_mid", provider.EventSubUpdated, fmt.Sprintf("%s (active)", evSubUpdated))
		cUpd.CanonicalSubStatus = "active"
		reversedTrace := []ChaosStep{
			webhookStep("c_inv_first", provider.EventInvoicePaid, fmt.Sprintf("%s (arrives 1st)", evInvoice)),
			cUpd,
			webhookStep("c_cs_second", provider.EventCheckoutCompleted, fmt.Sprintf("%s (arrives 2nd)", evCheckout)),
		}
		reversedOut, err := executeTraceWithProvider(ctx, reversedTrace, drv, prov, shadowProxy, rng)
		if err != nil {
			return nil, err
		}
		totalTransitions += reversedOut.TransitionsExecuted

		diverged := reversedOut.Snapshot.Status != normalOrder.Snapshot.Status ||
			reversedOut.Snapshot.IncludedCredits != normalOrder.Snapshot.IncludedCredits
		recordEdges(reversedOut.ObservedEdges, InvCommute, diverged)

		minimalTrace := reversedTrace
		ddminEvals := 0
		finalSnap := reversedOut.Snapshot

		if livenessOk && diverged {
			shrunk, err := DDMin(ctx, reversedTrace, func(ctx context.Context, cand []ChaosStep) (bool, error) {
				hasInv := false
				hasCs := false
				for _, s := range cand {
					if s.Kind == StepWebhook && s.CanonicalEvent == provider.EventInvoicePaid {
						hasInv = true
					}
					if s.Kind == StepWebhook && s.CanonicalEvent == provider.EventCheckoutCompleted {
						hasCs = true
					}
				}
				if !hasInv || !hasCs {
					return false, nil
				}
				out, err := executeTraceWithProvider(ctx, cand, drv, prov, shadowProxy, rng)
				if err != nil {
					return false, err
				}
				totalTransitions += out.TransitionsExecuted
				return out.Snapshot.Status != normalOrder.Snapshot.Status ||
					out.Snapshot.IncludedCredits != normalOrder.Snapshot.IncludedCredits, nil
			}, 16)
			if err != nil {
				return nil, err
			}
			minimalTrace = shrunk.MinimalTrace
			ddminEvals = shrunk.Evaluations
			reproOut, err := executeTraceWithProvider(ctx, minimalTrace, drv, prov, shadowProxy, rng)
			if err != nil {
				return nil, err
			}
			totalTransitions += reproOut.TransitionsExecuted
			finalSnap = reproOut.Snapshot
		}

		passed := livenessOk && !diverged
		headline := fmt.Sprintf("Out-of-order %s signup webhooks never strand paying customers", disp)
		detail := fmt.Sprintf("Whether %s arrives before or after %s, the customer ends up active with %d credits.", evInvoice, evCheckout, credits)
		leak := 0.0
		observed := fmt.Sprintf("Reversed order produced status='%s', includedCredits=%d", finalSnap.Status, finalSnap.IncludedCredits)
		if !passed {
			leak = 29
			detail = fmt.Sprintf("%s does not guarantee event ordering. When %s arrived first, %s wiped credits back to 0.", disp, evInvoice, evCheckout)
			if !livenessOk {
				headline = fmt.Sprintf("Standard signup sequence did not reach active + %d credits", credits)
				observed = fmt.Sprintf("Happy-path failed: status=%s, credits=%d", normalOrder.Snapshot.Status, normalOrder.Snapshot.IncludedCredits)
			} else {
				headline = fmt.Sprintf("New subscriber paid $29, but out-of-order webhooks left them with %d credits", finalSnap.IncludedCredits)
			}
		}

		invariants = append(invariants, InvariantResult{
			ID:                          InvCommute,
			Weight:                      weight,
			EarnedPoints:                earned(passed, weight),
			Passed:                      passed,
			LivenessPassed:              livenessOk,
			FounderHeadline:             headline,
			FounderDetail:               detail,
			EstimatedLeakPerIncidentUSD: leak,
			MinimalRepro:                toReproSteps(minimalTrace),
			RawTraceLength:              len(reversedTrace),
			ShrunkTraceLength:           len(minimalTrace),
			DDMinEvaluations:            ddminEvals,
			Expected:                    fmt.Sprintf("Reversed [%s, %s] converges to status='active', includedCredits=%d", evInvoice, evCheckout, credits),
			Observed:                    observed,
			FixClassHint:                prov.FixHint(string(InvCommute)),
			CustomerSnapshot:            &finalSnap,
		})
	}

	score := 0
	maxScore := 0
	for _, inv := range invariants {
		score += inv.EarnedPoints
		maxScore += inv.Weight
	}

	transitions := make([]ObservedTransition, 0, len(edgeOrder))
	for _, k := range edgeOrder {
		transitions = append(transitions, *edgeMap[k])
	}

	return &ChaosRunOutput{
		Score:               score,
		MaxScore:            maxScore,
		Invariants:          invariants,
		ObservedTransitions: transitions,
		TotalTransitions:    totalTransitions,
	}, nil
}

type VerifyOptions struct {
	Version     string
	Driver      driver.Driver
	Provider    provider.Provider
	Proxy       proxy.Backend
	Seed        uint32
	Only        []InvariantID
	SummaryHint string
}

func Verify(ctx context.Context, opts VerifyOptions) (*VerificationRun, error) {
	started := time.Now()
	prov, err := resolveProvider(opts.Provider, opts.Driver.Meta())
	if err != nil {
		return nil, err
	}
	runID := "run_" + randHexBytes(4)
	seed := opts.Seed
	if seed == 0 {
		seed = RandomSeed(100_000, 999_999)
	}

	profile := opts.Driver.Meta().Profile
	if profile == "" {
		profile = "subscription-metered"
	}
	inProfile := map[InvariantID]bool{}
	for _, id := range ProfileInvariants(profile) {
		inProfile[id] = true
	}
	for _, id := range opts.Only {
		if !inProfile[id] {
			return nil, fmt.Errorf("invariant %s is not part of the %s profile (valid: %s)", id, profile, InvariantIDsFor(profile))
		}
	}
	run := RunChaosVerification
	if profile == "one-time-checkout" {
		if prov.Name() != "stripe" {
			return nil, fmt.Errorf("the one-time-checkout profile supports only the stripe provider (got %s)", prov.Name())
		}
		run = RunCheckoutVerification
	}

	chaos, err := run(ctx, ChaosRunOptions{
		Driver:   opts.Driver,
		Provider: prov,
		Proxy:    opts.Proxy,
		Seed:     seed,
		Only:     opts.Only,
	})
	if err != nil {
		return nil, err
	}

	totalTransitions := chaos.TotalTransitions
	var heldOutSeed *uint32
	var heldOutPassed *bool

	if len(opts.Only) == 0 && chaos.Score == chaos.MaxScore {
		hs := RandomSeed(1_000_000, 9_999_999)
		heldOut, err := run(ctx, ChaosRunOptions{
			Driver:   opts.Driver,
			Provider: prov,
			Proxy:    opts.Proxy,
			Seed:     hs,
		})
		if err != nil {
			return nil, err
		}
		totalTransitions += heldOut.TotalTransitions
		passed := heldOut.Score == heldOut.MaxScore
		heldOutSeed = &hs
		heldOutPassed = &passed
	}

	meteredTransitions := (totalTransitions + 4) / 5
	if meteredTransitions < 1 {
		meteredTransitions = 1
	}
	if meteredTransitions > 12 {
		meteredTransitions = 12
	}

	var failing, skippedInvs []InvariantResult
	for _, inv := range chaos.Invariants {
		switch {
		case inv.Skipped:
			skippedInvs = append(skippedInvs, inv)
		case !inv.Passed:
			failing = append(failing, inv)
		}
	}
	skippedPts := 0
	for _, inv := range skippedInvs {
		skippedPts += inv.Weight
	}

	targetName := opts.Driver.Meta().Name
	summaryLine := opts.SummaryHint
	if summaryLine == "" {
		if len(failing) == 0 && len(skippedInvs) > 0 {
			summaryLine = fmt.Sprintf("%d of %d billing promises verified on %s (%d/%d); %d not configured (%d pts unverified)", len(chaos.Invariants)-len(skippedInvs), len(chaos.Invariants), targetName, chaos.Score, chaos.MaxScore, len(skippedInvs), skippedPts)
		} else if len(failing) == 0 {
			extra := ""
			if heldOutPassed != nil && *heldOutPassed {
				extra = " · held-out seed passed"
			}
			summaryLine = fmt.Sprintf("All %d billing promises verified on %s (%d/%d)%s", len(chaos.Invariants), targetName, chaos.Score, chaos.MaxScore, extra)
		} else {
			plural := "s"
			if len(failing) == 1 {
				plural = ""
			}
			summaryLine = fmt.Sprintf("Found %d billing failure%s on %s (%d/%d): %s", len(failing), plural, targetName, chaos.Score, chaos.MaxScore, failing[0].FounderHeadline)
		}
	}

	return &VerificationRun{
		Version:             opts.Version,
		RunID:               runID,
		Timestamp:           time.Now().UTC().Format(time.RFC3339),
		TargetName:          targetName,
		Provider:            prov.Name(),
		Profile:             profile,
		SummaryLine:         summaryLine,
		Seed:                seed,
		HeldOutSeed:         heldOutSeed,
		HeldOutPassed:       heldOutPassed,
		Only:                opts.Only,
		Score:               chaos.Score,
		MaxScore:            chaos.MaxScore,
		FailingCount:        len(failing),
		SkippedCount:        len(skippedInvs),
		TotalTransitions:    totalTransitions,
		MeteredTransitions:  meteredTransitions,
		DurationMs:          time.Since(started).Milliseconds(),
		Invariants:          chaos.Invariants,
		ObservedTransitions: chaos.ObservedTransitions,
	}, nil
}

func ReplayAndShrinkIncident(
	ctx context.Context,
	events []ReplayEvent,
	condition string,
	drv driver.Driver,
	shadowProxy proxy.Backend,
) (*ReplayResult, error) {
	prov, err := resolveProvider(nil, drv.Meta())
	if err != nil {
		return nil, err
	}
	return replayAndShrinkWithProvider(ctx, events, condition, drv, prov, shadowProxy)
}

func replayAndShrinkWithProvider(
	ctx context.Context,
	events []ReplayEvent,
	condition string,
	drv driver.Driver,
	prov provider.Provider,
	shadowProxy proxy.Backend,
) (*ReplayResult, error) {
	rng := NewRNG(RandomSeed(10_000, 99_999))
	credits := drv.Meta().IncludedCreditsPerCycle
	if credits <= 0 {
		credits = 1000
	}

	steps := make([]ChaosStep, len(events))
	for i, e := range events {
		canonEv, ok := prov.ParseEvent(e.EventType)
		if !ok {
			return nil, fmt.Errorf("unsupported %s replay eventType %q (expected one of: %s)", prov.Name(), e.EventType, strings.Join(prov.ReplayEventNames(), ", "))
		}
		wireEvent := prov.EventName(canonEv)
		label := wireEvent
		if e.Stale {
			label += " (delayed)"
		}
		if e.ReplayKey != "" {
			label += fmt.Sprintf(" [%s]", e.ReplayKey)
		}
		canonical := "active"
		if canonEv == provider.EventSubCanceled {
			canonical = "canceled"
		}
		steps[i] = ChaosStep{
			Kind:               StepWebhook,
			ID:                 fmt.Sprintf("inc_%d", i),
			CanonicalEvent:     canonEv,
			EventType:          wireEvent,
			Label:              label,
			ReplayKey:          e.ReplayKey,
			Stale:              e.Stale,
			CanonicalSubStatus: canonical,
		}
	}

	checkBroken := func(ctx context.Context, cand []ChaosStep) (bool, error) {
		if len(cand) == 0 {
			return false, nil
		}
		out, err := executeTraceWithProvider(ctx, cand, drv, prov, shadowProxy, rng)
		if err != nil {
			return false, err
		}
		switch condition {
		case "double_credit":
			return out.Snapshot.IncludedCredits > credits, nil
		case "zombie_resurrect":
			hasCancel := false
			for _, s := range cand {
				if s.Kind == StepWebhook && s.CanonicalEvent == provider.EventSubCanceled {
					hasCancel = true
					break
				}
			}
			return hasCancel && out.Snapshot.Status == "active", nil
		case "zero_credits":
			return out.Snapshot.Status == "active" && out.Snapshot.IncludedCredits == 0, nil
		default:
			return false, fmt.Errorf("unknown replay condition %q (expected double_credit, zombie_resurrect, or zero_credits)", condition)
		}
	}

	reproduced, err := checkBroken(ctx, steps)
	if err != nil {
		return nil, err
	}
	if !reproduced {
		return &ReplayResult{
			OriginalLength: len(steps),
			MinimalLength:  len(steps),
			Evaluations:    1,
			MinimalSteps:   toReplaySteps(steps),
			Reproduced:     false,
		}, nil
	}

	shrunk, err := DDMin(ctx, steps, checkBroken, 28)
	if err != nil {
		return nil, err
	}
	return &ReplayResult{
		OriginalLength: shrunk.OriginalLength,
		MinimalLength:  shrunk.MinimalLength,
		Evaluations:    shrunk.Evaluations,
		MinimalSteps:   toReplaySteps(shrunk.MinimalTrace),
		Reproduced:     true,
	}, nil
}

func BuildCompactPayload(run *VerificationRun) map[string]any {
	var failing []map[string]any
	skippedList := []map[string]any{}
	var worst *InvariantResult
	for i := range run.Invariants {
		inv := &run.Invariants[i]
		if inv.Skipped {
			skippedList = append(skippedList, map[string]any{"id": inv.ID, "pts": inv.Weight, "reason": inv.SkipReason, "hint": inv.FixClassHint})
			continue
		}
		if inv.Passed {
			continue
		}
		if worst == nil {
			worst = inv
		}
		repro := make([]string, len(inv.MinimalRepro))
		for j, s := range inv.MinimalRepro {
			repro[j] = s.Label
		}
		failing = append(failing, map[string]any{
			"id":       inv.ID,
			"pts":      inv.Weight,
			"impact":   inv.FounderHeadline,
			"repro":    repro,
			"shrunk":   fmt.Sprintf("%d->%d", inv.RawTraceLength, inv.ShrunkTraceLength),
			"observed": inv.Observed,
			"hint":     inv.FixClassHint,
		})
	}
	if failing == nil {
		failing = []map[string]any{}
	}

	var budget map[string]any
	if run.StripeReceipt != nil {
		r := run.StripeReceipt
		budget = map[string]any{
			"mode":                r.Mode,
			"metered_transitions": r.TransitionsMetered,
			"new_defects_metered": r.DefectsMetered,
			"run_cost_usd":        fmt.Sprintf("%.2f", float64(r.CostCents)/100.0),
			"remaining_usd":       fmt.Sprintf("%.2f", float64(r.RemainingCreditsCents)/100.0),
			"breaker":             fmt.Sprintf("%d/%d", r.BreakerUsed, r.BreakerLimit),
			"tripped":             r.BreakerTripped,
		}
	}

	nextAction := "100/100 verified (held-out seed passed). Done."
	if worst != nil {
		nextAction = fmt.Sprintf(`Fix %s (%s), then run billingproof_verify({ only: ["%s"] }).`, worst.ID, worst.FounderHeadline, worst.ID)
	} else if len(skippedList) > 0 {
		nextAction = fmt.Sprintf("Everything BillingProof could observe passed, but %d invariant(s) were not verified: %s. Follow each skipped hint, then run billingproof_verify again.", len(skippedList), skippedList[0]["reason"])
	} else if len(run.Only) > 0 {
		nextAction = "Targeted invariants passed. Run a full billingproof_verify without `only` for the 100/100 + held-out seed check."
	}

	return map[string]any{
		"run_id":          run.RunID,
		"version":         run.Version,
		"target":          run.TargetName,
		"profile":         run.Profile,
		"seed":            run.Seed,
		"score":           run.Score,
		"max_score":       run.MaxScore,
		"held_out_passed": run.HeldOutPassed,
		"failing":         failing,
		"skipped":         skippedList,
		"budget":          budget,
		"next_action":     nextAction,
	}
}

func all2xx(statuses []int) bool {
	for _, s := range statuses {
		if s < 200 || s >= 300 {
			return false
		}
	}
	return true
}

func earned(passed bool, weight int) int {
	if passed {
		return weight
	}
	return 0
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func toReproSteps(steps []ChaosStep) []ReproStep {
	out := make([]ReproStep, len(steps))
	for i, s := range steps {
		out[i] = ReproStep{
			Kind:      s.Kind,
			Label:     s.Label,
			EventType: s.EventType,
		}
	}
	return out
}

func toReplaySteps(steps []ChaosStep) []ReplayStepSummary {
	out := make([]ReplayStepSummary, len(steps))
	for i, s := range steps {
		ev := s.EventType
		if ev == "" {
			ev = string(s.Kind)
		}
		out[i] = ReplayStepSummary{
			Label:     s.Label,
			EventType: ev,
		}
	}
	return out
}

func fmtIntPtr(p *int) string {
	if p == nil {
		return "none"
	}
	return fmt.Sprintf("%d", *p)
}
