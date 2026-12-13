package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nacusiancii/billingproof/internal/driver"
	"github.com/nacusiancii/billingproof/internal/provider"
)

// WriteRegressionTests generates standalone HMAC-signed node:test regression files
// for every failing invariant in run, driving the app via the billingproof CLI or direct HTTP.
func WriteRegressionTests(run *VerificationRun, meta driver.Metadata, driverPath, outputDir string) ([]string, error) {
	if meta.Provider == "" && run != nil && run.Provider != "" {
		meta.Provider = run.Provider
	}
	prov, err := resolveProvider(nil, meta)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return nil, err
	}

	subscription := map[InvariantID]bool{}
	for _, id := range AllInvariants {
		subscription[id] = true
	}
	var written []string
	for _, inv := range run.Invariants {
		// Generated tests replay subscription webhook traces; one-time-checkout
		// invariants have no generator yet.
		if inv.Passed || inv.Skipped || !subscription[inv.ID] {
			continue
		}
		fileName := fmt.Sprintf("billingproof.%s.test.mjs", strings.ToLower(string(inv.ID)))
		fullPath := filepath.Join(outputDir, fileName)
		code := generateRegressionTestCode(inv, meta, prov, driverPath)
		if err := os.WriteFile(fullPath, []byte(code), 0o644); err != nil {
			return written, err
		}
		written = append(written, fullPath)
	}
	return written, nil
}

func generateRegressionTestCode(inv InvariantResult, meta driver.Metadata, prov provider.Provider, driverPath string) string {
	credits := meta.IncludedCreditsPerCycle
	if credits <= 0 {
		credits = 1000
	}
	stepsJSON, _ := json.MarshalIndent(inv.MinimalRepro, "  // ", "  ")
	testTitle := fmt.Sprintf("BillingProof regression (%s): %s — %s", meta.Name, inv.ID, inv.FounderHeadline)
	driverPathJSON, _ := json.Marshal(driverPath)
	testTitleJSON, _ := json.Marshal(testTitle)
	webhookURLJSON, _ := json.Marshal(meta.WebhookURL)
	secretEnvVar := strings.ReplaceAll(strings.ToUpper(prov.Name()), "-", "_") + "_WEBHOOK_SECRET"

	providerArgLine := ""
	if prov.Name() != provider.DefaultName {
		providerArgLine = fmt.Sprintf("\n    args.push(\"--provider\", %q);", prov.Name())
	}

	directSmoke := strings.TrimSpace(prov.DirectSmokeJS(credits, secretEnvVar))
	if directSmoke == "" {
		directSmoke = fmt.Sprintf(`  assert.fail("Set BILLINGPROOF_DRIVER to run %s regression tests via the BillingProof CLI.");`, prov.DisplayName())
	} else {
		directSmoke = "  " + directSmoke
	}

	return fmt.Sprintf(`import test from "node:test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import { execFileSync } from "node:child_process";

// Smallest sequence found (%d steps -> %d steps):
// %s
// Fix hint: %s

test(%s, async () => {
  const driverPath = process.env.BILLINGPROOF_DRIVER || %s;
  const targetUrl = process.env.TARGET_URL || "";
  const webhookUrl = %s;
  const webhookSecret = process.env.%s || "";

  // Option A: Verify via BillingProof CLI if driverPath is configured
  if (driverPath) {
    const args = ["verify", "--local", "--json", "--driver", driverPath, "--only", %q];%s
    if (targetUrl) args.push("--target-url", targetUrl);
    if (webhookSecret) args.push("--webhook-secret", webhookSecret);
    const out = execFileSync("billingproof", args, { encoding: "utf8" });
    const report = JSON.parse(out);
    const failing = (report.invariants || []).filter((i) => !i.passed);
    assert.equal(report.score, report.maxScore, "Expected %s to pass: " + JSON.stringify(failing));
    return;
  }

%s
});
`,
		inv.RawTraceLength,
		inv.ShrunkTraceLength,
		string(stepsJSON),
		inv.FixClassHint,
		string(testTitleJSON),
		string(driverPathJSON),
		string(webhookURLJSON),
		secretEnvVar,
		string(inv.ID),
		providerArgLine,
		string(inv.ID),
		directSmoke,
	)
}
