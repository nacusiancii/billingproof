package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nacusiancii/billingproof/internal/driver"
)

// WriteRegressionTests generates standalone HMAC-signed node:test regression files
// for every failing invariant in run, driving the app via the billingproof CLI or direct HTTP.
func WriteRegressionTests(run *VerificationRun, meta driver.Metadata, driverPath, outputDir string) ([]string, error) {
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return nil, err
	}

	var written []string
	for _, inv := range run.Invariants {
		if inv.Passed {
			continue
		}
		fileName := fmt.Sprintf("billingproof.%s.test.mjs", strings.ToLower(string(inv.ID)))
		fullPath := filepath.Join(outputDir, fileName)
		code := generateRegressionTestCode(inv, meta, driverPath)
		if err := os.WriteFile(fullPath, []byte(code), 0o644); err != nil {
			return written, err
		}
		written = append(written, fullPath)
	}
	return written, nil
}

func generateRegressionTestCode(inv InvariantResult, meta driver.Metadata, driverPath string) string {
	credits := meta.IncludedCreditsPerCycle
	if credits <= 0 {
		credits = 1000
	}
	stepsJSON, _ := json.MarshalIndent(inv.MinimalRepro, "  // ", "  ")
	testTitle := fmt.Sprintf("BillingProof regression (%s): %s — %s", meta.Name, inv.ID, inv.FounderHeadline)
	driverPathJSON, _ := json.Marshal(driverPath)
	testTitleJSON, _ := json.Marshal(testTitle)
	webhookURLJSON, _ := json.Marshal(meta.WebhookURL)

	return fmt.Sprintf(`import test from "node:test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import { execFileSync } from "node:child_process";

// Smallest sequence found (%d steps -> %d steps):
// %s
// Fix hint: %s

function signStripeWebhook(payload, secret, ts = Math.floor(Date.now() / 1000)) {
  const sig = crypto.createHmac("sha256", secret).update(ts + "." + payload).digest("hex");
  return "t=" + ts + ",v1=" + sig;
}

test(%s, async () => {
  const driverPath = process.env.BILLINGPROOF_DRIVER || %s;
  const targetUrl = process.env.TARGET_URL || "";
  const webhookUrl = %s;
  const webhookSecret = process.env.STRIPE_WEBHOOK_SECRET || "";

  // Option A: Verify via BillingProof CLI if driverPath is configured
  if (driverPath) {
    const args = ["verify", "--local", "--json", "--driver", driverPath, "--only", %q];
    if (targetUrl) args.push("--target-url", targetUrl);
    if (webhookSecret) args.push("--webhook-secret", webhookSecret);
    const out = execFileSync("billingproof", args, { encoding: "utf8" });
    const report = JSON.parse(out);
    const failing = (report.invariants || []).filter((i) => !i.passed);
    assert.equal(report.score, report.maxScore, "Expected %s to pass: " + JSON.stringify(failing));
    return;
  }

  // Option B: Direct signed webhook smoke check (requires STRIPE_WEBHOOK_SECRET)
  assert.ok(webhookSecret, "Set STRIPE_WEBHOOK_SECRET to run direct webhook check");
  const payload = JSON.stringify({
    id: "evt_reg_" + crypto.randomBytes(4).toString("hex"),
    object: "event",
    created: Math.floor(Date.now() / 1000),
    type: "invoice.paid",
    data: { object: { customer: "cus_reg_" + crypto.randomBytes(4).toString("hex"), lines: { data: [{ metadata: { included_credits: "%d" } }] } } },
  });
  const res = await fetch(webhookUrl, {
    method: "POST",
    headers: { "Content-Type": "application/json", "stripe-signature": signStripeWebhook(payload, webhookSecret) },
    body: payload,
  });
  assert.ok(res.status >= 200 && res.status < 300, "Expected 2xx webhook response, got " + res.status);
});
`,
		inv.RawTraceLength,
		inv.ShrunkTraceLength,
		string(stepsJSON),
		inv.FixClassHint,
		string(testTitleJSON),
		string(driverPathJSON),
		string(webhookURLJSON),
		string(inv.ID),
		string(inv.ID),
		credits,
	)
}
