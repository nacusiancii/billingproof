package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nacusiancii/billingproof/internal/client"
	"github.com/nacusiancii/billingproof/internal/config"
	"github.com/nacusiancii/billingproof/internal/driver"
	"github.com/nacusiancii/billingproof/internal/engine"
	"github.com/nacusiancii/billingproof/internal/mcp"
	"github.com/nacusiancii/billingproof/internal/provider"
	"github.com/nacusiancii/billingproof/internal/proxy"
)

// Version is set at build time via -ldflags "-X main.Version=v0.1.0".
var Version = "dev"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "init":
		err = cmdInit(args)
	case "verify":
		err = cmdVerify(args)
	case "replay":
		err = cmdReplay(args)
	case "proxy":
		err = cmdProxy(args)
	case "budget":
		err = cmdBudget(args)
	case "topup":
		err = cmdTopUp(args)
	case "mcp":
		err = cmdMCP(args)
	case "version", "--version", "-v":
		fmt.Printf("billingproof %s\n", Version)
		return
	case "help", "--help", "-h":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", sub)
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		if bErr, ok := client.IsBreakerTripped(err); ok {
			fmt.Fprintf(os.Stderr, "CIRCUIT BREAKER TRIPPED: %s\nTop-up URL: %s\n", bErr.Message, bErr.CheckoutURL)
			os.Exit(2)
		}
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `BillingProof (%s) — Deterministic Stripe Billing Chaos Verifier

Usage:
  billingproof <command> [flags]

Commands:
  init      Provision an isolated API key + $5.00 starter credit grant on the Service Layer
  verify    Run the billing chaos verifier (subscription-metered or one-time-checkout profile) against a running app
  replay    Shrink a noisy production Stripe webhook trace via Zeller ddmin
  proxy     Run a standalone STRIPE_API_BASE recording & canonical-state shadow proxy
  budget    Show remaining credits, compute/outcome spend, and circuit breaker headroom
  topup     Generate a Stripe Checkout $10 top-up URL (+$10.00 / +100 transitions)
  mcp       Start the stdio JSON-RPC 2.0 MCP server (5 tools)
  version   Print binary version

Run "billingproof <command> --help" for command flags.
`, Version)
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	serviceURL := fs.String("service-url", "", "BillingProof Service Layer URL (default from env or http://127.0.0.1:4300)")
	name := fs.String("name", "", "Optional team or app name")
	email := fs.String("email", "", "Optional contact email")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	targetService := cfg.ServiceURL
	if *serviceURL != "" {
		targetService = strings.TrimRight(*serviceURL, "/")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	c := client.New(targetService, "")
	acct, err := c.CreateAccount(ctx, *name, *email)
	if err != nil {
		return err
	}

	newCfg := &config.Config{
		ServiceURL: targetService,
		APIKey:     acct.APIKey,
		CustomerID: acct.CustomerID,
	}
	savedPath, err := config.Save(newCfg)
	if err != nil {
		return fmt.Errorf("save config: %w", err)
	}

	if *asJSON {
		return printJSON(map[string]any{
			"configPath":          savedPath,
			"serviceUrl":          targetService,
			"apiKey":              acct.APIKey,
			"tenantId":            acct.TenantID,
			"customerId":          acct.CustomerID,
			"starterCreditsCents": acct.StarterCreditsCents,
			"breakerLimit":        acct.BreakerLimit,
			"mode":                acct.Mode,
			"creditGrantId":       acct.CreditGrantID,
			"transitionMeterId":   acct.TransitionMeterID,
			"defectMeterId":       acct.DefectMeterID,
		})
	}

	fmt.Printf("BillingProof initialized (%s)\n", acct.Mode)
	fmt.Printf("  Service URL : %s\n", targetService)
	fmt.Printf("  API Key     : %s\n", acct.APIKey)
	fmt.Printf("  Customer ID : %s\n", acct.CustomerID)
	fmt.Printf("  Starter     : $%.2f (%d transitions breaker cap)\n", float64(acct.StarterCreditsCents)/100.0, acct.BreakerLimit)
	if acct.CreditGrantID != "" {
		fmt.Printf("  Credit Grant: %s\n", acct.CreditGrantID)
	}
	fmt.Printf("  Saved to    : %s\n", savedPath)
	return nil
}

func cmdVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	driverPath := fs.String("driver", "", "Path to billingproof.driver.json")
	driverCmd := fs.String("driver-cmd", "", "Escape hatch subprocess driver command (JSON-lines stdin/stdout)")
	providerFlag := fs.String("provider", "", "Override payment provider (default from driver JSON or stripe)")
	targetURL := fs.String("target-url", "", "Override base URL of the running target app")
	webhookURL := fs.String("webhook-url", "", "Override webhook URL (useful with --driver-cmd)")
	webhookSecret := fs.String("webhook-secret", "", "Override webhook signing secret")
	onlyFlag := fs.String("only", "", "Comma-separated invariant IDs to run (e.g. INV-IDEM,INV-MONO)")
	seedFlag := fs.Uint("seed", 0, "Optional deterministic PRNG seed")
	proxyPortFlag := fs.Int("proxy-port", defaultProxyPort(0), "Embedded STRIPE_API_BASE shadow proxy port (0 = ephemeral; auto-attaches if standalone proxy runs on this port)")
	proxyURLFlag := fs.String("proxy-url", os.Getenv("BILLINGPROOF_PROXY_URL"), "Connect to an already-running standalone `billingproof proxy` URL (e.g. http://127.0.0.1:4299)")
	summaryHint := fs.String("summary-hint", "", "Optional summary note for this run")
	serviceURL := fs.String("service-url", "", "Override BillingProof Service Layer URL")
	minScore := fs.Int("min-score", 0, "Exit non-zero if score is below this threshold")
	asJSON := fs.Bool("json", false, "Output JSON scorecard")
	localOnly := fs.Bool("local", false, "Run completely offline without Service Layer")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var only []engine.InvariantID
	if strings.TrimSpace(*onlyFlag) != "" {
		for _, part := range strings.Split(*onlyFlag, ",") {
			id := engine.InvariantID(strings.TrimSpace(part))
			if id == "" {
				continue
			}
			if !engine.IsValidInvariant(id) {
				return fmt.Errorf("unknown invariant %q (subscription-metered: %s; one-time-checkout: %s)", id, engine.InvariantIDsFor("subscription-metered"), engine.InvariantIDsFor("one-time-checkout"))
			}
			only = append(only, id)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var svcClient *client.Client
	if !*localOnly {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if *serviceURL != "" {
			cfg.ServiceURL = strings.TrimRight(*serviceURL, "/")
		}
		if cfg.APIKey == "" {
			return fmt.Errorf("no API key configured; run `billingproof init` first or pass --local for offline verification")
		}
		svcClient = client.New(cfg.ServiceURL, cfg.APIKey)

		b, err := svcClient.GetBudget(ctx)
		if err != nil {
			return err
		}
		if b.BreakerTripped || b.BreakerUsed >= b.BreakerLimit {
			topup, _ := svcClient.CreateTopUp(ctx)
			url := ""
			if topup != nil {
				url = topup.CheckoutURL
			}
			return &client.BreakerTrippedError{
				Message:               fmt.Sprintf("Circuit breaker paused at %d/%d transitions.", b.BreakerUsed, b.BreakerLimit),
				CheckoutURL:           url,
				RemainingCreditsCents: b.RemainingCreditsCents,
				BreakerUsed:           b.BreakerUsed,
				BreakerLimit:          b.BreakerLimit,
			}
		}
	}

	drv, err := driver.Load(ctx, driver.LoadOptions{
		DriverPath:    *driverPath,
		DriverCmd:     *driverCmd,
		Provider:      *providerFlag,
		TargetURL:     *targetURL,
		WebhookURL:    *webhookURL,
		WebhookSecret: *webhookSecret,
	})
	if err != nil {
		return err
	}

	prov, err := provider.Get(drv.Meta().Provider)
	if err != nil {
		return err
	}

	// Connect to standalone shadow proxy if requested, or start embedded proxy (auto-attaching if standalone proxy holds --proxy-port)
	var shadowProxy proxy.Backend
	if strings.TrimSpace(*proxyURLFlag) != "" {
		rp, err := proxy.ConnectRemote(*proxyURLFlag)
		if err != nil {
			return fmt.Errorf("connect to --proxy-url %s: %w", *proxyURLFlag, err)
		}
		shadowProxy = rp
	} else {
		lp := proxy.New(prov.ProxyHandler())
		if _, err := lp.Start(*proxyPortFlag); err != nil {
			if *proxyPortFlag > 0 {
				candidateURL := fmt.Sprintf("http://127.0.0.1:%d", *proxyPortFlag)
				if rp, rErr := proxy.ConnectRemote(candidateURL); rErr == nil {
					shadowProxy = rp
				} else {
					return fmt.Errorf("failed to bind shadow proxy on port %d (and no BillingProof proxy responded there): %w", *proxyPortFlag, err)
				}
			} else {
				return fmt.Errorf("start embedded shadow proxy: %w", err)
			}
		} else {
			shadowProxy = lp
			defer func() {
				stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer stopCancel()
				_ = lp.Stop(stopCtx)
			}()
		}
	}

	run, err := engine.Verify(ctx, engine.VerifyOptions{
		Version:     Version,
		Driver:      drv,
		Provider:    prov,
		Proxy:       shadowProxy,
		Seed:        uint32(*seedFlag),
		Only:        only,
		SummaryHint: *summaryHint,
	})
	if err != nil {
		return err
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
			return err
		}
		receipt := recResp.Receipt
		run.StripeReceipt = &receipt
	} else {
		run.StripeReceipt = &engine.StripeMeterReceipt{
			Mode:               "LOCAL_OFFLINE",
			TransitionsMetered: run.MeteredTransitions,
			DefectsMetered:     len(failingIDs),
		}
	}

	if *asJSON {
		if err := printJSON(run); err != nil {
			return err
		}
	} else {
		printScorecard(run)
	}

	if *minScore > 0 && run.Score < *minScore {
		return fmt.Errorf("score %d/%d is below --min-score %d", run.Score, run.MaxScore, *minScore)
	}
	return nil
}

func cmdReplay(args []string) error {
	fs := flag.NewFlagSet("replay", flag.ExitOnError)
	driverPath := fs.String("driver", "", "Path to billingproof.driver.json")
	driverCmd := fs.String("driver-cmd", "", "Optional subprocess driver command")
	providerFlag := fs.String("provider", "", "Override payment provider (default from driver JSON or stripe)")
	targetURL := fs.String("target-url", "", "Override target app base URL")
	webhookSecret := fs.String("webhook-secret", "", "Override webhook secret")
	eventsPath := fs.String("events", "", "Path to JSON file containing webhook events array")
	condition := fs.String("condition", "", "Broken condition: double_credit | zombie_resurrect | zero_credits")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *eventsPath == "" {
		return fmt.Errorf("--events <json-file> is required")
	}
	if *condition == "" {
		return fmt.Errorf("--condition <double_credit|zombie_resurrect|zero_credits> is required")
	}

	raw, err := os.ReadFile(*eventsPath)
	if err != nil {
		return fmt.Errorf("read events file: %w", err)
	}
	var events []engine.ReplayEvent
	if err := json.Unmarshal(raw, &events); err != nil {
		// Also accept { "events": [...] } wrapper
		var wrapped struct {
			Events []engine.ReplayEvent `json:"events"`
		}
		if err2 := json.Unmarshal(raw, &wrapped); err2 != nil || len(wrapped.Events) == 0 {
			return fmt.Errorf("parse events JSON: %w", err)
		}
		events = wrapped.Events
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	drv, err := driver.Load(ctx, driver.LoadOptions{
		DriverPath:    *driverPath,
		DriverCmd:     *driverCmd,
		Provider:      *providerFlag,
		TargetURL:     *targetURL,
		WebhookSecret: *webhookSecret,
	})
	if err != nil {
		return err
	}

	prov, err := provider.Get(drv.Meta().Provider)
	if err != nil {
		return err
	}

	var shadowProxy proxy.Backend
	lp := proxy.New(prov.ProxyHandler())
	if _, err := lp.Start(0); err == nil {
		shadowProxy = lp
		defer func() {
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer stopCancel()
			_ = lp.Stop(stopCtx)
		}()
	}

	res, err := engine.ReplayAndShrinkIncident(ctx, events, *condition, drv, shadowProxy)
	if err != nil {
		return err
	}

	if *asJSON {
		return printJSON(res)
	}

	fmt.Printf("Incident Replay (%s) on %s\n", *condition, drv.Meta().Name)
	fmt.Printf("  Reproduced : %v\n", res.Reproduced)
	fmt.Printf("  Trace size : %d -> %d steps (%d ddmin evaluations)\n", res.OriginalLength, res.MinimalLength, res.Evaluations)
	for i, s := range res.MinimalSteps {
		fmt.Printf("  %d. %s\n", i+1, s.Label)
	}
	return nil
}

func cmdProxy(args []string) error {
	fs := flag.NewFlagSet("proxy", flag.ExitOnError)
	port := fs.Int("port", 4299, "Port to bind the local shadow proxy")
	providerFlag := fs.String("provider", provider.DefaultName, "Provider routes to mount (default: stripe; or 'all')")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var handlers []proxy.RouteHandler
	var providers []provider.Provider
	var headerEnv string
	if strings.EqualFold(strings.TrimSpace(*providerFlag), "all") {
		for _, name := range provider.Names() {
			prov, err := provider.Get(name)
			if err != nil {
				return err
			}
			providers = append(providers, prov)
			if h := prov.ProxyHandler(); h != nil {
				handlers = append(handlers, h)
			}
		}
		headerEnv = "multi-provider"
	} else {
		prov, err := provider.Get(*providerFlag)
		if err != nil {
			return err
		}
		providers = []provider.Provider{prov}
		handlers = []proxy.RouteHandler{prov.ProxyHandler()}
		headerEnv = prov.ProxyEnvVar()
	}

	p := proxy.New(handlers...)
	u, err := p.Start(*port)
	if err != nil {
		return err
	}
	fmt.Printf("BillingProof %s shadow proxy listening at %s\n", headerEnv, u)
	for _, prov := range providers {
		fmt.Printf("Start your app with: %s\n", prov.ProxyExampleEnv(u))
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return p.Stop(ctx)
}

func cmdBudget(args []string) error {
	fs := flag.NewFlagSet("budget", flag.ExitOnError)
	serviceURL := fs.String("service-url", "", "Override Service Layer URL")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *serviceURL != "" {
		cfg.ServiceURL = strings.TrimRight(*serviceURL, "/")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	b, err := client.New(cfg.ServiceURL, cfg.APIKey).GetBudget(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(b)
	}

	fmt.Printf("BillingProof Budget (%s)\n", b.Mode)
	fmt.Printf("  Customer ID  : %s\n", b.CustomerID)
	fmt.Printf("  Remaining    : $%.2f\n", float64(b.RemainingCreditsCents)/100.0)
	fmt.Printf("  Spent        : $%.2f (compute $%.2f + outcome $%.2f)\n",
		float64(b.TotalSpentCents)/100.0,
		float64(b.ComputeSpentCents)/100.0,
		float64(b.OutcomeSpentCents)/100.0,
	)
	fmt.Printf("  Defects      : %d unique (%s)\n", len(b.UniqueDefectsCaught), strings.Join(b.UniqueDefectsCaught, ", "))
	fmt.Printf("  Breaker      : %d/%d transitions (tripped=%v)\n", b.BreakerUsed, b.BreakerLimit, b.BreakerTripped)
	return nil
}

func cmdTopUp(args []string) error {
	fs := flag.NewFlagSet("topup", flag.ExitOnError)
	serviceURL := fs.String("service-url", "", "Override Service Layer URL")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *serviceURL != "" {
		cfg.ServiceURL = strings.TrimRight(*serviceURL, "/")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	res, err := client.New(cfg.ServiceURL, cfg.APIKey).CreateTopUp(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(res)
	}

	fmt.Printf("BillingProof $10.00 Top-Up (+100 transitions)\n")
	fmt.Printf("  Session ID   : %s\n", res.SessionID)
	fmt.Printf("  Live Stripe  : %v\n", res.LiveStripe)
	fmt.Printf("  Checkout URL : %s\n", res.CheckoutURL)
	return nil
}

func cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	proxyPort := fs.Int("proxy-port", defaultProxyPort(0), "Embedded STRIPE_API_BASE shadow proxy port (0 = ephemeral)")
	localOnly := fs.Bool("local", os.Getenv("BILLINGPROOF_LOCAL") == "1", "Run MCP server in offline LOCAL_SIM mode")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	shadowProxy := proxy.New(provider.AllProxyHandlers()...)
	if _, err := shadowProxy.Start(*proxyPort); err != nil {
		return fmt.Errorf("start embedded shadow proxy: %w", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = shadowProxy.Stop(ctx)
	}()

	srv := mcp.NewServer(mcp.Options{
		Version:   Version,
		LocalOnly: *localOnly,
		Proxy:     shadowProxy,
		Config:    cfg,
	})

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	return srv.ServeStdio(ctx, os.Stdin, os.Stdout)
}

func printScorecard(run *engine.VerificationRun) {
	profile := ""
	if run.Profile != "" {
		profile = " [" + run.Profile + "]"
	}
	fmt.Printf("\nBillingProof %s Verification — %s%s\n", run.Version, run.TargetName, profile)
	fmt.Printf("Score: %d/%d  |  Run: %s  |  Seed: %d  |  Duration: %dms\n",
		run.Score, run.MaxScore, run.RunID, run.Seed, run.DurationMs)
	if run.HeldOutPassed != nil {
		status := "FAIL"
		if *run.HeldOutPassed {
			status = "PASS"
		}
		fmt.Printf("Held-out random seed (%d): %s\n", *run.HeldOutSeed, status)
	}
	fmt.Println(strings.Repeat("-", 72))
	for _, inv := range run.Invariants {
		mark := "FAIL"
		if inv.Passed {
			mark = "PASS"
		} else if inv.Skipped {
			mark = "SKIP"
		}
		fmt.Printf("[%s] %-12s (%2d/%2d)  %s\n", mark, inv.ID, inv.EarnedPoints, inv.Weight, inv.FounderHeadline)
		if inv.Skipped {
			fmt.Printf("       To verify: %s\n", inv.FixClassHint)
		} else if !inv.Passed {
			fmt.Printf("       Observed : %s\n", inv.Observed)
			if inv.RawTraceLength > 0 {
				labels := make([]string, len(inv.MinimalRepro))
				for i, s := range inv.MinimalRepro {
					labels[i] = s.Label
				}
				fmt.Printf("       Repro    : (%d->%d) %s\n", inv.RawTraceLength, inv.ShrunkTraceLength, strings.Join(labels, " -> "))
			}
			fmt.Printf("       Fix hint : %s\n", inv.FixClassHint)
		}
	}
	fmt.Println(strings.Repeat("-", 72))
	if r := run.StripeReceipt; r != nil {
		if r.Mode == "LOCAL_OFFLINE" {
			fmt.Printf("Billing: LOCAL_OFFLINE (transitions=%d raw=%d)\n", run.MeteredTransitions, run.TotalTransitions)
		} else {
			fmt.Printf("Billing (%s): +%d transitions ($%.2f) + %d new defects ($%.2f) = $%.2f | Remaining: $%.2f | Breaker: %d/%d | Live Stripe: %v\n",
				r.Mode,
				r.TransitionsMetered, float64(r.ComputeCostCents)/100.0,
				r.DefectsMetered, float64(r.OutcomeCostCents)/100.0,
				float64(r.CostCents)/100.0,
				float64(r.RemainingCreditsCents)/100.0,
				r.BreakerUsed, r.BreakerLimit,
				r.LiveSubmitted,
			)
		}
	}
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func defaultProxyPort(fallback int) int {
	if s := strings.TrimSpace(os.Getenv("STRIPE_PROXY_PORT")); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 {
			return n
		}
	}
	return fallback
}
