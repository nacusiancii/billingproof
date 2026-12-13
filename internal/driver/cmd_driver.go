package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// CmdDriver executes an external command via JSON-lines on stdin/stdout.
// Each call spawns a short-lived process so concurrent requests under
// INV-OVERAGE run genuinely in parallel without driver-side serialization.
type CmdDriver struct {
	command string
	meta    Metadata
}

type cmdRequest struct {
	Action        string `json:"action"`
	CustomerID    string `json:"customerId,omitempty"`
	Email         string `json:"email,omitempty"`
	Units         int    `json:"units,omitempty"`
	Enabled       *bool  `json:"enabled,omitempty"`
	TargetURL     string `json:"targetUrl,omitempty"`
	WebhookSecret string `json:"webhookSecret,omitempty"`
}

func NewCmdDriver(ctx context.Context, command string, baseMeta *Metadata, opts LoadOptions) (*CmdDriver, error) {
	meta := Metadata{
		Name:                    "CustomCmdDriver",
		Provider:                "stripe",
		IncludedCreditsPerCycle: 1000,
		CreditUnitStep:          1,
		OverageUnitCents:        2,
		SupportsOnDemand:        true,
		SupportsProvision:       true,
	}
	if baseMeta != nil {
		meta = *baseMeta
		meta.Provider = normalizeProvider(meta.Provider)
	}

	d := &CmdDriver{command: command, meta: meta}

	// If no base metadata file was provided, query the command's optional "describe" action.
	if baseMeta == nil {
		var desc struct {
			Name                    string `json:"name"`
			Provider                string `json:"provider"`
			WebhookURL              string `json:"webhookUrl"`
			WebhookSecret           string `json:"webhookSecret"`
			IncludedCreditsPerCycle int    `json:"includedCreditsPerCycle"`
			CreditUnitStep          int    `json:"creditUnitStep"`
			OverageUnitCents        int    `json:"overageUnitCents"`
			SupportsOnDemand        *bool  `json:"supportsOnDemand"`
			SupportsProvision       *bool  `json:"supportsProvision"`
		}
		if err := d.invoke(ctx, cmdRequest{
			Action:        "describe",
			TargetURL:     opts.TargetURL,
			WebhookSecret: opts.WebhookSecret,
		}, &desc); err == nil {
			if desc.Name != "" {
				d.meta.Name = desc.Name
			}
			if desc.Provider != "" {
				d.meta.Provider = normalizeProvider(desc.Provider)
			}
			if desc.WebhookURL != "" {
				d.meta.WebhookURL = desc.WebhookURL
			}
			if desc.WebhookSecret != "" {
				d.meta.WebhookSecret = desc.WebhookSecret
			}
			if desc.IncludedCreditsPerCycle > 0 {
				d.meta.IncludedCreditsPerCycle = desc.IncludedCreditsPerCycle
			}
			if desc.CreditUnitStep > 0 {
				d.meta.CreditUnitStep = desc.CreditUnitStep
			}
			if desc.OverageUnitCents > 0 {
				d.meta.OverageUnitCents = desc.OverageUnitCents
			}
			if desc.SupportsOnDemand != nil {
				d.meta.SupportsOnDemand = *desc.SupportsOnDemand
			}
			if desc.SupportsProvision != nil {
				d.meta.SupportsProvision = *desc.SupportsProvision
			}
		}
	}

	if strings.TrimSpace(opts.Provider) != "" {
		d.meta.Provider = normalizeProvider(opts.Provider)
	}
	if opts.WebhookURL != "" {
		d.meta.WebhookURL = opts.WebhookURL
	}
	if opts.TargetURL != "" {
		if d.meta.WebhookURL == "" {
			d.meta.WebhookURL = strings.TrimRight(opts.TargetURL, "/") + "/webhooks/" + d.meta.Provider
		} else {
			d.meta.WebhookURL = overrideURLOrigin(d.meta.WebhookURL, opts.TargetURL)
		}
	}
	if opts.WebhookSecret != "" {
		d.meta.WebhookSecret = opts.WebhookSecret
	}
	if d.meta.WebhookURL == "" {
		return nil, fmt.Errorf("--driver-cmd requires webhookUrl via describe action, --driver JSON, --webhook-url, or --target-url")
	}

	return d, nil
}

func (d *CmdDriver) Meta() Metadata {
	return d.meta
}

func (d *CmdDriver) ProvisionTenant(ctx context.Context, customerID, email string) error {
	if !d.meta.SupportsProvision {
		return nil
	}
	var out map[string]any
	return d.invoke(ctx, cmdRequest{
		Action:     "provisionTenant",
		CustomerID: customerID,
		Email:      email,
	}, &out)
}

func (d *CmdDriver) ReadBillingState(ctx context.Context, customerID string) (BillingStateView, error) {
	var out BillingStateView
	if err := d.invoke(ctx, cmdRequest{
		Action:     "readBillingState",
		CustomerID: customerID,
	}, &out); err != nil {
		return BillingStateView{Status: "none", Plan: "free"}, err
	}
	if out.Status == "" {
		out.Status = "none"
	}
	if out.Plan == "" {
		out.Plan = "free"
	}
	return out, nil
}

func (d *CmdDriver) ConsumeUnit(ctx context.Context, customerID string, units int) (ConsumeOutcome, error) {
	var out ConsumeOutcome
	if err := d.invoke(ctx, cmdRequest{
		Action:     "consumeUnit",
		CustomerID: customerID,
		Units:      units,
	}, &out); err != nil {
		return ConsumeOutcome{Allowed: false, StatusCode: 0}, err
	}
	return out, nil
}

func (d *CmdDriver) SetOnDemand(ctx context.Context, customerID string, enabled bool) error {
	if !d.meta.SupportsOnDemand {
		return nil
	}
	var out map[string]any
	return d.invoke(ctx, cmdRequest{
		Action:     "setOnDemand",
		CustomerID: customerID,
		Enabled:    &enabled,
	}, &out)
}

func (d *CmdDriver) invoke(ctx context.Context, req cmdRequest, respOut any) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", d.command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", d.command)
	}
	cmd.Stdin = bytes.NewReader(payload)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("driver-cmd %q action=%s failed: %w (stderr: %s)", d.command, req.Action, err, strings.TrimSpace(stderr.String()))
	}

	line := strings.TrimSpace(stdout.String())
	if idx := strings.LastIndex(line, "\n"); idx >= 0 {
		line = strings.TrimSpace(line[idx+1:])
	}
	if line == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(line), respOut); err != nil {
		return fmt.Errorf("driver-cmd invalid JSON output for action=%s: %w (got: %q)", req.Action, err, line)
	}
	return nil
}
