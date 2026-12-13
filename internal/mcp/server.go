package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nacusiancii/billingproof/internal/client"
	"github.com/nacusiancii/billingproof/internal/config"
	"github.com/nacusiancii/billingproof/internal/driver"
	"github.com/nacusiancii/billingproof/internal/engine"
	"github.com/nacusiancii/billingproof/internal/provider"
	"github.com/nacusiancii/billingproof/internal/proxy"
)

const ProtocolVersion = "2024-11-05"

type Options struct {
	Version   string
	LocalOnly bool
	Proxy     *proxy.ShadowProxy
	Config    *config.Config
}

type Server struct {
	opts   Options
	client *client.Client
	mu     sync.Mutex

	// Local fallback budget state when running offline (--local or no API key configured)
	localSpentComputeCents int
	localSpentOutcomeCents int
	localTransitionsUsed   int
	localBreakerLimit      int
	localDefectsCaught     map[string]bool
	lastRun                *engine.VerificationRun
	lastDriverPath         string
	lastDriverMeta         *driver.Metadata
}

func NewServer(opts Options) *Server {
	if opts.Version == "" {
		opts.Version = "dev"
	}
	var c *client.Client
	if !opts.LocalOnly && opts.Config != nil && opts.Config.APIKey != "" && opts.Config.ServiceURL != "" {
		c = client.New(opts.Config.ServiceURL, opts.Config.APIKey)
	}
	return &Server{
		opts:               opts,
		client:             c,
		localBreakerLimit:  200,
		localDefectsCaught: make(map[string]bool),
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(w)

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}

		// Notifications have no id and must not receive a response.
		if len(req.ID) == 0 || string(req.ID) == "null" {
			if req.Method == "notifications/initialized" || req.Method == "initialized" {
				continue
			}
			continue
		}

		resp := s.handleRequest(ctx, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (s *Server) handleRequest(ctx context.Context, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": ProtocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "billingproof",
					"version": s.opts.Version,
				},
			},
		}

	case "ping":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}

	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": s.listTools(),
			},
		}

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid params: " + err.Error()},
			}
		}
		result := s.callTool(ctx, params.Name, params.Arguments)
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  result,
		}

	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}
	}
}

func (s *Server) listTools() []toolDefinition {
	var invEnum []string
	for _, id := range append(append([]engine.InvariantID{}, engine.AllInvariants...), engine.CheckoutInvariants...) {
		invEnum = append(invEnum, string(id))
	}
	eventEnum := provider.AllReplayEventNames()
	providerEnum := provider.Names()

	return []toolDefinition{
		{
			Name:        "billingproof_verify",
			Description: "Run BillingProof's black-box HTTP billing chaos oracle and ddmin trace shrinker against an already-running target app via its billingproof.driver.json or --driver-cmd adapter. Supports two driver profiles: subscription-metered (default; subscriptions, credits, metered overage) and one-time-checkout (Stripe Checkout payment mode, hosted invoices, PaymentIntents; set \"profile\": \"one-time-checkout\" in the driver). Returns 0-100 score, minimal failing sequences, skipped (not verifiable) invariants, fix hints, and budget status.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"driverPath":    map[string]any{"type": "string", "description": "Path to billingproof.driver.json"},
					"driverCmd":     map[string]any{"type": "string", "description": "Optional subprocess driver command (JSON-line stdin/stdout)"},
					"provider":      map[string]any{"type": "string", "enum": providerEnum, "description": "Optional payment provider override (defaults to driver JSON provider or 'stripe')"},
					"targetUrl":     map[string]any{"type": "string", "description": "Base URL override for the running target app"},
					"webhookSecret": map[string]any{"type": "string", "description": "Optional webhook signing secret override"},
					"only": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string", "enum": invEnum},
						"description": "Optional subset of invariants to fast-loop cheaply on (omit for full 0-100 + held-out seed check). Use IDs from the driver's profile: subscription-metered (default) = INV-SIG..INV-COMMUTE; one-time-checkout = INV-PRICE, INV-PAY-SIG, INV-FULFILL, INV-PAY-IDEM.",
					},
					"seed":        map[string]any{"type": "integer", "description": "Optional deterministic PRNG seed"},
					"summaryHint": map[string]any{"type": "string", "description": "Optional one-line note describing what changed before this run"},
				},
			},
		},
		{
			Name:        "billingproof_replay_incident",
			Description: "Shrink a noisy production Stripe webhook sequence against the running app via Zeller ddmin to the smallest sequence reproducing the billing bug.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"events", "brokenCondition"},
				"properties": map[string]any{
					"events": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type":     "object",
							"required": []string{"eventType"},
							"properties": map[string]any{
								"eventType": map[string]any{"type": "string", "enum": eventEnum},
								"replayKey": map[string]any{"type": "string"},
								"stale":     map[string]any{"type": "boolean"},
							},
						},
					},
					"brokenCondition": map[string]any{"type": "string", "enum": []string{"double_credit", "zombie_resurrect", "zero_credits"}},
					"driverPath":      map[string]any{"type": "string"},
					"driverCmd":       map[string]any{"type": "string"},
					"provider":        map[string]any{"type": "string", "enum": providerEnum},
					"targetUrl":       map[string]any{"type": "string"},
					"webhookSecret":   map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "billingproof_generate_tests",
			Description: "Write standalone HMAC-signed regression test files for the failing invariants from the latest verification run.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"driverPath": map[string]any{"type": "string"},
					"outputDir":  map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "billingproof_budget_status",
			Description: "Check BillingProof's remaining credits, compute vs. outcome spend, unique defects caught, circuit breaker headroom, and local STRIPE_API_BASE shadow proxy URL.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "billingproof_topup_credits",
			Description: "Create a Stripe Checkout $10 top-up session (+$10.00 / +100 transitions) from the Service Layer to unlock BillingProof when the circuit breaker pauses.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
	}
}

func (s *Server) activeClient() *client.Client {
	if s.opts.LocalOnly {
		return nil
	}
	s.mu.Lock()
	c := s.client
	s.mu.Unlock()
	if c != nil {
		return c
	}
	if cfg, err := config.Load(); err == nil && cfg.APIKey != "" && cfg.ServiceURL != "" {
		c = client.New(cfg.ServiceURL, cfg.APIKey)
		s.mu.Lock()
		s.client = c
		s.mu.Unlock()
		return c
	}
	return nil
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) map[string]any {
	toolCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	switch name {
	case "billingproof_verify":
		return s.toolVerify(toolCtx, rawArgs)
	case "billingproof_replay_incident":
		return s.toolReplay(toolCtx, rawArgs)
	case "billingproof_generate_tests":
		return s.toolGenerateTests(toolCtx, rawArgs)
	case "billingproof_budget_status":
		return s.toolBudgetStatus(toolCtx)
	case "billingproof_topup_credits":
		return s.toolTopUp(toolCtx)
	default:
		return toolError(fmt.Sprintf("unknown tool: %s", name))
	}
}

func (s *Server) toolVerify(ctx context.Context, rawArgs json.RawMessage) map[string]any {
	var args struct {
		DriverPath    string   `json:"driverPath"`
		DriverCmd     string   `json:"driverCmd"`
		Provider      string   `json:"provider"`
		TargetURL     string   `json:"targetUrl"`
		WebhookSecret string   `json:"webhookSecret"`
		Only          []string `json:"only"`
		Seed          uint32   `json:"seed"`
		SummaryHint   string   `json:"summaryHint"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return toolError("invalid arguments: " + err.Error())
		}
	}

	// Pre-flight breaker check against Service Layer (or local)
	svcClient := s.activeClient()
	if svcClient != nil {
		b, err := svcClient.GetBudget(ctx)
		if err != nil {
			return toolError("failed to check budget with Service Layer: " + err.Error())
		}
		if b.BreakerTripped || b.BreakerUsed >= b.BreakerLimit {
			topup, _ := svcClient.CreateTopUp(ctx)
			url := ""
			if topup != nil {
				url = topup.CheckoutURL
			}
			return toolErrorJSON(map[string]any{
				"error":                 "CIRCUIT_BREAKER_TRIPPED",
				"message":               fmt.Sprintf("Circuit breaker paused at %d/%d transitions.", b.BreakerUsed, b.BreakerLimit),
				"checkoutUrl":           url,
				"remainingCreditsCents": b.RemainingCreditsCents,
				"breakerUsed":           b.BreakerUsed,
				"breakerLimit":          b.BreakerLimit,
				"next_action":           "Stop looping. Call billingproof_topup_credits or ask the user to approve a Stripe Checkout top-up.",
			})
		}
	} else {
		s.mu.Lock()
		used, limit := s.localTransitionsUsed, s.localBreakerLimit
		s.mu.Unlock()
		if used >= limit {
			return toolErrorJSON(map[string]any{
				"error":        "CIRCUIT_BREAKER_TRIPPED",
				"message":      fmt.Sprintf("Local circuit breaker paused at %d/%d transitions.", used, limit),
				"breakerUsed":  used,
				"breakerLimit": limit,
				"next_action":  "Stop looping. Run `billingproof init` to connect Stripe top-ups or restart the MCP session.",
			})
		}
	}

	drv, err := driver.Load(ctx, driver.LoadOptions{
		DriverPath:    args.DriverPath,
		DriverCmd:     args.DriverCmd,
		Provider:      args.Provider,
		TargetURL:     args.TargetURL,
		WebhookSecret: args.WebhookSecret,
	})
	if err != nil {
		return toolError("load driver: " + err.Error())
	}

	var only []engine.InvariantID
	for _, id := range args.Only {
		inv := engine.InvariantID(strings.TrimSpace(id))
		if !engine.IsValidInvariant(inv) {
			return toolError(fmt.Sprintf("unknown invariant %q", id))
		}
		only = append(only, inv)
	}

	run, err := engine.Verify(ctx, engine.VerifyOptions{
		Version:     s.opts.Version,
		Driver:      drv,
		Proxy:       s.opts.Proxy,
		Seed:        args.Seed,
		Only:        only,
		SummaryHint: args.SummaryHint,
	})
	if err != nil {
		return toolError("verification failed: " + err.Error())
	}

	var failingIDs []string
	for _, inv := range run.Invariants {
		if !inv.Passed && !inv.Skipped {
			failingIDs = append(failingIDs, string(inv.ID))
		}
	}

	if svcClient != nil {
		recResp, err := svcClient.RecordRun(ctx, client.RecordRunRequest{
			RunID:               run.RunID,
			TargetName:          run.TargetName,
			Transitions:         run.MeteredTransitions,
			RawTransitions:      run.TotalTransitions,
			FailingInvariantIDs: failingIDs,
			Score:               run.Score,
			MaxScore:            run.MaxScore,
			Seed:                run.Seed,
			HeldOutPassed:       run.HeldOutPassed,
			SummaryLine:         run.SummaryLine,
			DurationMs:          run.DurationMs,
		})
		if err != nil {
			if bErr, ok := client.IsBreakerTripped(err); ok {
				return toolErrorJSON(map[string]any{
					"error":                 "CIRCUIT_BREAKER_TRIPPED",
					"message":               bErr.Message,
					"checkoutUrl":           bErr.CheckoutURL,
					"remainingCreditsCents": bErr.RemainingCreditsCents,
					"breakerUsed":           bErr.BreakerUsed,
					"breakerLimit":          bErr.BreakerLimit,
					"next_action":           "Stop looping. Call billingproof_topup_credits or ask the user to approve a Stripe Checkout top-up.",
				})
			}
			return toolError("record run with Service Layer failed: " + err.Error())
		}
		receipt := recResp.Receipt
		run.StripeReceipt = &receipt
	} else {
		run.StripeReceipt = s.meterLocal(run.RunID, run.TargetName, run.MeteredTransitions, failingIDs)
	}

	meta := drv.Meta()
	s.mu.Lock()
	s.lastRun = run
	s.lastDriverPath = args.DriverPath
	s.lastDriverMeta = &meta
	s.mu.Unlock()
	s.persistLastRun(run)

	return toolJSON(engine.BuildCompactPayload(run))
}

func (s *Server) toolReplay(ctx context.Context, rawArgs json.RawMessage) map[string]any {
	var args struct {
		Events          []engine.ReplayEvent `json:"events"`
		BrokenCondition string               `json:"brokenCondition"`
		DriverPath      string               `json:"driverPath"`
		DriverCmd       string               `json:"driverCmd"`
		Provider        string               `json:"provider"`
		TargetURL       string               `json:"targetUrl"`
		WebhookSecret   string               `json:"webhookSecret"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolError("invalid arguments: " + err.Error())
	}
	drv, err := driver.Load(ctx, driver.LoadOptions{
		DriverPath:    args.DriverPath,
		DriverCmd:     args.DriverCmd,
		Provider:      args.Provider,
		TargetURL:     args.TargetURL,
		WebhookSecret: args.WebhookSecret,
	})
	if err != nil {
		return toolError("load driver: " + err.Error())
	}
	res, err := engine.ReplayAndShrinkIncident(ctx, args.Events, args.BrokenCondition, drv, s.opts.Proxy)
	if err != nil {
		return toolError("replay failed: " + err.Error())
	}
	return toolJSON(res)
}

func (s *Server) toolGenerateTests(ctx context.Context, rawArgs json.RawMessage) map[string]any {
	var args struct {
		DriverPath string `json:"driverPath"`
		OutputDir  string `json:"outputDir"`
	}
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &args)
	}

	s.mu.Lock()
	run := s.lastRun
	driverPath := args.DriverPath
	if driverPath == "" {
		driverPath = s.lastDriverPath
	}
	meta := s.lastDriverMeta
	s.mu.Unlock()

	if run == nil {
		run = s.loadLastRun()
	}
	if run == nil {
		return toolError("No verification runs found yet. Call billingproof_verify first.")
	}

	var resolvedMeta driver.Metadata
	if meta != nil {
		resolvedMeta = *meta
	} else if driverPath != "" {
		drv, err := driver.Load(ctx, driver.LoadOptions{
			DriverPath: driverPath,
			Provider:   run.Provider,
		})
		if err != nil {
			return toolError("load driver: " + err.Error())
		}
		resolvedMeta = drv.Meta()
	} else {
		resolvedMeta = driver.Metadata{
			Name:                    run.TargetName,
			Provider:                run.Provider,
			IncludedCreditsPerCycle: 1000,
		}
	}

	outDir := args.OutputDir
	if outDir == "" {
		if driverPath != "" {
			outDir = filepath.Join(filepath.Dir(driverPath), "tests", "generated")
		} else {
			outDir = filepath.Join(".", "tests", "generated")
		}
	}

	files, err := engine.WriteRegressionTests(run, resolvedMeta, driverPath, outDir)
	if err != nil {
		return toolError("write regression tests: " + err.Error())
	}
	if files == nil {
		files = []string{}
	}
	return toolJSON(map[string]any{
		"run_id":        run.RunID,
		"written_tests": files,
	})
}

func (s *Server) toolBudgetStatus(ctx context.Context) map[string]any {
	proxyURL := ""
	if s.opts.Proxy != nil {
		proxyURL = s.opts.Proxy.URL()
	}

	if svcClient := s.activeClient(); svcClient != nil {
		b, err := svcClient.GetBudget(ctx)
		if err != nil {
			return toolError("budget check failed: " + err.Error())
		}
		defects := b.UniqueDefectsCaught
		if defects == nil {
			defects = []string{}
		}
		return toolJSON(map[string]any{
			"mode":                  b.Mode,
			"customer_id":           b.CustomerID,
			"remaining_usd":         fmt.Sprintf("%.2f", float64(b.RemainingCreditsCents)/100.0),
			"spent_usd":             fmt.Sprintf("%.2f", float64(b.TotalSpentCents)/100.0),
			"compute_spent_usd":     fmt.Sprintf("%.2f", float64(b.ComputeSpentCents)/100.0),
			"outcome_spent_usd":     fmt.Sprintf("%.2f", float64(b.OutcomeSpentCents)/100.0),
			"unique_defects_caught": defects,
			"breaker":               fmt.Sprintf("%d/%d", b.BreakerUsed, b.BreakerLimit),
			"breaker_tripped":       b.BreakerTripped,
			"stripe_proxy_url":      proxyURL,
			"meter_id":              b.TransitionMeterID,
			"defect_meter_id":       b.DefectMeterID,
			"credit_grant_id":       b.CreditGrantID,
		})
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	totalSpent := s.localSpentComputeCents + s.localSpentOutcomeCents
	remaining := 500 - totalSpent
	if remaining < 0 {
		remaining = 0
	}
	defects := make([]string, 0, len(s.localDefectsCaught))
	for k := range s.localDefectsCaught {
		defects = append(defects, k)
	}
	return toolJSON(map[string]any{
		"mode":                  "LOCAL_SIM",
		"remaining_usd":         fmt.Sprintf("%.2f", float64(remaining)/100.0),
		"spent_usd":             fmt.Sprintf("%.2f", float64(totalSpent)/100.0),
		"compute_spent_usd":     fmt.Sprintf("%.2f", float64(s.localSpentComputeCents)/100.0),
		"outcome_spent_usd":     fmt.Sprintf("%.2f", float64(s.localSpentOutcomeCents)/100.0),
		"unique_defects_caught": defects,
		"breaker":               fmt.Sprintf("%d/%d", s.localTransitionsUsed, s.localBreakerLimit),
		"breaker_tripped":       s.localTransitionsUsed >= s.localBreakerLimit,
		"stripe_proxy_url":      proxyURL,
	})
}

func (s *Server) toolTopUp(ctx context.Context) map[string]any {
	svcClient := s.activeClient()
	if svcClient == nil {
		return toolError("Service Layer not configured (running in LOCAL_SIM mode). Run `billingproof init --service-url <url>` to connect Stripe top-ups.")
	}
	res, err := svcClient.CreateTopUp(ctx)
	if err != nil {
		return toolError("create top-up failed: " + err.Error())
	}
	return toolJSON(res)
}

func (s *Server) meterLocal(runID, targetName string, transitions int, failingIDs []string) *engine.StripeMeterReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	computeCents := transitions
	newDefects := 0
	var defectIDs []string
	slug := strings.ToLower(strings.ReplaceAll(targetName, " ", "_"))
	for _, invID := range failingIDs {
		k := slug + ":" + invID
		if !s.localDefectsCaught[k] {
			s.localDefectsCaught[k] = true
			newDefects++
			defectIDs = append(defectIDs, fmt.Sprintf("defect_%s_%s", slug, invID))
		}
	}
	if defectIDs == nil {
		defectIDs = []string{}
	}
	outcomeCents := newDefects * 50
	s.localSpentComputeCents += computeCents
	s.localSpentOutcomeCents += outcomeCents
	s.localTransitionsUsed += transitions
	totalSpent := s.localSpentComputeCents + s.localSpentOutcomeCents
	remaining := 500 - totalSpent
	if remaining < 0 {
		remaining = 0
	}
	return &engine.StripeMeterReceipt{
		Mode:                  "LOCAL_SIM",
		TransitionsMetered:    transitions,
		ComputeCostCents:      computeCents,
		DefectsMetered:        newDefects,
		OutcomeCostCents:      outcomeCents,
		CostCents:             computeCents + outcomeCents,
		MeterEventID:          fmt.Sprintf("%s_tr_%d", runID, transitions),
		DefectMeterEventIDs:   defectIDs,
		LiveSubmitted:         false,
		RemainingCreditsCents: remaining,
		BreakerUsed:           s.localTransitionsUsed,
		BreakerLimit:          s.localBreakerLimit,
		BreakerTripped:        s.localTransitionsUsed >= s.localBreakerLimit,
	}
}

func (s *Server) persistLastRun(run *engine.VerificationRun) {
	dir, err := config.StateDir()
	if err != nil {
		return
	}
	_ = os.MkdirAll(dir, 0o700)
	b, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "last-run.json"), b, 0o600)
}

func (s *Server) loadLastRun() *engine.VerificationRun {
	dir, err := config.StateDir()
	if err != nil {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(dir, "last-run.json"))
	if err != nil {
		return nil
	}
	var run engine.VerificationRun
	if err := json.Unmarshal(b, &run); err != nil {
		return nil
	}
	return &run
}

func toolJSON(v any) map[string]any {
	b, _ := json.MarshalIndent(v, "", "  ")
	return map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": string(b)},
		},
	}
}

func toolError(msg string) map[string]any {
	return map[string]any{
		"isError": true,
		"content": []map[string]any{
			{"type": "text", "text": msg},
		},
	}
}

func toolErrorJSON(v any) map[string]any {
	b, _ := json.MarshalIndent(v, "", "  ")
	return map[string]any{
		"isError": true,
		"content": []map[string]any{
			{"type": "text", "text": string(b)},
		},
	}
}
