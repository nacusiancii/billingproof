package driver

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
)

type BillingStateView struct {
	Status             string `json:"status"`
	Plan               string `json:"plan"`
	IncludedCredits    int    `json:"includedCredits"`
	OnDemandOptIn      bool   `json:"onDemandOptIn"`
	OverageUnitsBilled int    `json:"overageUnitsBilled"`
	OverageCostCents   int    `json:"overageCostCents"`
}

type ConsumeOutcome struct {
	Allowed    bool `json:"allowed"`
	StatusCode int  `json:"statusCode"`
}

type Metadata struct {
	Name                    string `json:"name"`
	WebhookURL              string `json:"webhookUrl"`
	WebhookSecret           string `json:"webhookSecret"`
	IncludedCreditsPerCycle int    `json:"includedCreditsPerCycle"`
	CreditUnitStep          int    `json:"creditUnitStep"`
	OverageUnitCents        int    `json:"overageUnitCents"`
	SupportsOnDemand        bool   `json:"supportsOnDemand"`
	SupportsProvision       bool   `json:"supportsProvision"`
}

type Driver interface {
	Meta() Metadata
	ProvisionTenant(ctx context.Context, customerID, email string) error
	ReadBillingState(ctx context.Context, customerID string) (BillingStateView, error)
	ConsumeUnit(ctx context.Context, customerID string, units int) (ConsumeOutcome, error)
	SetOnDemand(ctx context.Context, customerID string, enabled bool) error
}

type LoadOptions struct {
	DriverPath    string
	DriverCmd     string
	TargetURL     string
	WebhookURL    string
	WebhookSecret string
}

func Load(ctx context.Context, opts LoadOptions) (Driver, error) {
	if opts.DriverCmd != "" {
		var baseMeta *Metadata
		if opts.DriverPath != "" {
			jd, err := LoadJSONDriver(opts.DriverPath, opts.TargetURL, opts.WebhookSecret)
			if err != nil {
				return nil, err
			}
			m := jd.Meta()
			baseMeta = &m
		}
		return NewCmdDriver(ctx, opts.DriverCmd, baseMeta, opts)
	}
	if opts.DriverPath == "" {
		return nil, fmt.Errorf("either --driver <path> or --driver-cmd <cmd> is required")
	}
	return LoadJSONDriver(opts.DriverPath, opts.TargetURL, opts.WebhookSecret)
}

func expandEnvPlaceholder(s string) string {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "${") && strings.HasSuffix(trimmed, "}") {
		inner := trimmed[2 : len(trimmed)-1]
		if idx := strings.Index(inner, ":-"); idx >= 0 {
			name := inner[:idx]
			fallback := inner[idx+2:]
			if val := os.Getenv(name); val != "" {
				return val
			}
			return fallback
		}
		return os.Getenv(inner)
	}
	return s
}

func overrideURLOrigin(rawURL, targetURL string) string {
	if targetURL == "" || rawURL == "" {
		return rawURL
	}
	orig, err1 := url.Parse(rawURL)
	nextBase, err2 := url.Parse(targetURL)
	if err1 != nil || err2 != nil || nextBase.Scheme == "" || nextBase.Host == "" {
		return rawURL
	}
	orig.Scheme = nextBase.Scheme
	orig.Host = nextBase.Host
	return orig.String()
}
