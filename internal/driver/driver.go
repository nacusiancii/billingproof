package driver

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

var envPlaceholderRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}`)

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
	Profile                 string `json:"profile,omitempty"`
	Name                    string `json:"name"`
	Provider                string `json:"provider,omitempty"`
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
	Provider      string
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
	drv, err := LoadDriverFile(opts.DriverPath, opts.TargetURL, opts.WebhookSecret)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.Provider) != "" {
		switch d := drv.(type) {
		case *JSONDriver:
			d.meta.Provider = normalizeProvider(opts.Provider)
		case *CheckoutJSONDriver:
			d.meta.Provider = normalizeProvider(opts.Provider)
		}
	}
	return drv, nil
}

func normalizeProvider(name string) string {
	p := strings.ToLower(strings.TrimSpace(name))
	if p == "" {
		return "stripe"
	}
	return p
}

func expandEnvPlaceholder(s string) string {
	return envPlaceholderRe.ReplaceAllStringFunc(s, func(match string) string {
		parts := envPlaceholderRe.FindStringSubmatch(match)
		if len(parts) < 2 {
			return match
		}
		name := parts[1]
		if val := os.Getenv(name); val != "" {
			return val
		}
		if len(parts) >= 4 && parts[2] != "" {
			return parts[3]
		}
		return ""
	})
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
