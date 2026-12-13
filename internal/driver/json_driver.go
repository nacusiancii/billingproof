package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type RequestSpec struct {
	Method  string            `json:"method,omitempty"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body,omitempty"`
}

type ReadStateSpec struct {
	RequestSpec
	Fields map[string]string `json:"fields,omitempty"`
}

type ConsumeTierSpec struct {
	Units   int               `json:"units"`
	Method  string            `json:"method,omitempty"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body,omitempty"`
}

type ConsumeSpec struct {
	RequestSpec
	Tiers []ConsumeTierSpec `json:"tiers,omitempty"`
}

type JSONDriverConfig struct {
	Name                    string         `json:"name"`
	Provider                string         `json:"provider,omitempty"`
	BaseURL                 string         `json:"baseUrl,omitempty"`
	WebhookURL              string         `json:"webhookUrl"`
	WebhookSecret           string         `json:"webhookSecret"`
	IncludedCreditsPerCycle int            `json:"includedCreditsPerCycle,omitempty"`
	CreditUnitStep          int            `json:"creditUnitStep,omitempty"`
	OverageUnitCents        int            `json:"overageUnitCents,omitempty"`
	ProvisionTenant         *RequestSpec   `json:"provisionTenant,omitempty"`
	ReadBillingState        *ReadStateSpec `json:"readBillingState"`
	ConsumeUnit             *ConsumeSpec   `json:"consumeUnit"`
	SetOnDemand             *RequestSpec   `json:"setOnDemand,omitempty"`
}

type JSONDriver struct {
	cfg     JSONDriverConfig
	baseURL string
	meta    Metadata
	client  *http.Client
}

func LoadJSONDriver(filePath, targetURLOverride, webhookSecretOverride string) (*JSONDriver, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read driver %s: %w", filePath, err)
	}
	var cfg JSONDriverConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse driver %s: %w", filePath, err)
	}
	return NewJSONDriver(cfg, targetURLOverride, webhookSecretOverride)
}

func NewJSONDriver(cfg JSONDriverConfig, targetURLOverride, webhookSecretOverride string) (*JSONDriver, error) {
	if cfg.ReadBillingState == nil || cfg.ConsumeUnit == nil {
		return nil, fmt.Errorf("driver JSON requires readBillingState and consumeUnit")
	}
	if cfg.WebhookURL == "" {
		return nil, fmt.Errorf("driver JSON requires webhookUrl")
	}

	baseURL := strings.TrimRight(expandEnvPlaceholder(cfg.BaseURL), "/")
	if baseURL == "" {
		if u, err := url.Parse(cfg.WebhookURL); err == nil && u.Scheme != "" && u.Host != "" {
			baseURL = fmt.Sprintf("%s://%s", u.Scheme, u.Host)
		}
	}
	if targetURLOverride != "" {
		baseURL = strings.TrimRight(targetURLOverride, "/")
	}

	webhookURL := strings.ReplaceAll(cfg.WebhookURL, "{{baseUrl}}", baseURL)
	if targetURLOverride != "" {
		webhookURL = overrideURLOrigin(webhookURL, baseURL)
	}

	secret := expandEnvPlaceholder(cfg.WebhookSecret)
	if webhookSecretOverride != "" {
		secret = webhookSecretOverride
	}

	credits := cfg.IncludedCreditsPerCycle
	if credits <= 0 {
		credits = 1000
	}
	step := cfg.CreditUnitStep
	if step <= 0 {
		step = 1
	}
	unitCents := cfg.OverageUnitCents
	if unitCents <= 0 {
		unitCents = 2
	}
	name := cfg.Name
	if name == "" {
		name = "TargetApp"
	}

	// Sort tiers descending by units for greedy decomposition
	if len(cfg.ConsumeUnit.Tiers) > 0 {
		tiersCopy := make([]ConsumeTierSpec, len(cfg.ConsumeUnit.Tiers))
		copy(tiersCopy, cfg.ConsumeUnit.Tiers)
		sort.Slice(tiersCopy, func(i, j int) bool {
			return tiersCopy[i].Units > tiersCopy[j].Units
		})
		cfg.ConsumeUnit.Tiers = tiersCopy
	}

	return &JSONDriver{
		cfg:     cfg,
		baseURL: baseURL,
		meta: Metadata{
			Name:                    name,
			Provider:                normalizeProvider(cfg.Provider),
			WebhookURL:              webhookURL,
			WebhookSecret:           secret,
			IncludedCreditsPerCycle: credits,
			CreditUnitStep:          step,
			OverageUnitCents:        unitCents,
			SupportsOnDemand:        cfg.SetOnDemand != nil,
			SupportsProvision:       cfg.ProvisionTenant != nil,
		},
		client: &http.Client{
			Timeout: 15 * time.Second,
		},
	}, nil
}

func (d *JSONDriver) Meta() Metadata {
	return d.meta
}

func (d *JSONDriver) ProvisionTenant(ctx context.Context, customerID, email string) error {
	if d.cfg.ProvisionTenant == nil {
		return nil
	}
	vars := templateVars{
		baseURL:    d.baseURL,
		customerID: customerID,
		email:      email,
	}
	resp, _, err := d.doRequest(ctx, *d.cfg.ProvisionTenant, vars)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("provisionTenant returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (d *JSONDriver) ReadBillingState(ctx context.Context, customerID string) (BillingStateView, error) {
	vars := templateVars{
		baseURL:    d.baseURL,
		customerID: customerID,
	}
	resp, body, err := d.doRequest(ctx, d.cfg.ReadBillingState.RequestSpec, vars)
	if err != nil {
		return BillingStateView{Status: "none", Plan: "free"}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return BillingStateView{Status: "none", Plan: "free"}, nil
	}

	var parsed any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return BillingStateView{Status: "none", Plan: "free"}, nil
	}

	fieldPath := func(key, def string) string {
		if d.cfg.ReadBillingState.Fields != nil {
			if p, ok := d.cfg.ReadBillingState.Fields[key]; ok && p != "" {
				return p
			}
		}
		return def
	}

	status := getStringAtPath(parsed, fieldPath("status", "status"), "none")
	plan := getStringAtPath(parsed, fieldPath("plan", "plan"), "free")
	includedCredits := getIntAtPath(parsed, fieldPath("includedCredits", "includedCredits"), 0)
	onDemand := getBoolAtPath(parsed, fieldPath("onDemandOptIn", "onDemandOptIn"), false)
	overageUnits := getIntAtPath(parsed, fieldPath("overageUnitsBilled", "overageUnitsBilled"), 0)
	overageCents := getIntAtPath(parsed, fieldPath("overageCostCents", "overageCostCents"), 0)

	return BillingStateView{
		Status:             status,
		Plan:               plan,
		IncludedCredits:    includedCredits,
		OnDemandOptIn:      onDemand,
		OverageUnitsBilled: overageUnits,
		OverageCostCents:   overageCents,
	}, nil
}

func (d *JSONDriver) ConsumeUnit(ctx context.Context, customerID string, units int) (ConsumeOutcome, error) {
	if len(d.cfg.ConsumeUnit.Tiers) > 0 {
		return d.consumeTiered(ctx, customerID, units)
	}
	vars := templateVars{
		baseURL:    d.baseURL,
		customerID: customerID,
		units:      units,
		hasUnits:   true,
	}
	resp, _, err := d.doRequest(ctx, d.cfg.ConsumeUnit.RequestSpec, vars)
	if err != nil {
		return ConsumeOutcome{Allowed: false, StatusCode: 0}, err
	}
	return ConsumeOutcome{
		Allowed:    resp.StatusCode >= 200 && resp.StatusCode < 300,
		StatusCode: resp.StatusCode,
	}, nil
}

func (d *JSONDriver) consumeTiered(ctx context.Context, customerID string, units int) (ConsumeOutcome, error) {
	tiers := d.cfg.ConsumeUnit.Tiers
	smallest := tiers[len(tiers)-1].Units
	if smallest <= 0 {
		smallest = 1
	}
	rem := units
	if rem < smallest {
		rem = smallest
	}
	if rem%smallest != 0 {
		rem = ((rem + smallest - 1) / smallest) * smallest
	}

	lastStatus := 200
	for rem > 0 {
		var chosen *ConsumeTierSpec
		for i := range tiers {
			if tiers[i].Units > 0 && tiers[i].Units <= rem {
				chosen = &tiers[i]
				break
			}
		}
		if chosen == nil {
			chosen = &tiers[len(tiers)-1]
		}
		spec := RequestSpec{
			Method:  chosen.Method,
			URL:     chosen.URL,
			Headers: chosen.Headers,
			Body:    chosen.Body,
		}
		vars := templateVars{
			baseURL:    d.baseURL,
			customerID: customerID,
			units:      chosen.Units,
			hasUnits:   true,
		}
		resp, _, err := d.doRequest(ctx, spec, vars)
		if err != nil {
			return ConsumeOutcome{Allowed: false, StatusCode: 0}, err
		}
		lastStatus = resp.StatusCode
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return ConsumeOutcome{Allowed: false, StatusCode: resp.StatusCode}, nil
		}
		rem -= chosen.Units
	}
	return ConsumeOutcome{Allowed: true, StatusCode: lastStatus}, nil
}

func (d *JSONDriver) SetOnDemand(ctx context.Context, customerID string, enabled bool) error {
	if d.cfg.SetOnDemand == nil {
		return nil
	}
	vars := templateVars{
		baseURL:    d.baseURL,
		customerID: customerID,
		enabled:    enabled,
		hasEnabled: true,
	}
	_, _, err := d.doRequest(ctx, *d.cfg.SetOnDemand, vars)
	return err
}

type templateVars struct {
	baseURL    string
	customerID string
	email      string
	units      int
	hasUnits   bool
	enabled    bool
	hasEnabled bool
}

func (d *JSONDriver) doRequest(ctx context.Context, spec RequestSpec, vars templateVars) (*http.Response, []byte, error) {
	method := strings.ToUpper(strings.TrimSpace(spec.Method))
	if method == "" {
		if spec.Body != nil {
			method = http.MethodPost
		} else {
			method = http.MethodGet
		}
	}

	rawURL := interpolateURL(spec.URL, vars)
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		rawURL = d.baseURL + "/" + strings.TrimLeft(rawURL, "/")
	}

	var bodyReader io.Reader
	hasBody := false
	if spec.Body != nil {
		rendered := interpolateValue(spec.Body, vars)
		b, err := json.Marshal(rendered)
		if err != nil {
			return nil, nil, err
		}
		bodyReader = bytes.NewReader(b)
		hasBody = true
	}

	req, err := http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
	if err != nil {
		return nil, nil, err
	}
	if hasBody {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range spec.Headers {
		req.Header.Set(k, interpolateString(expandEnvPlaceholder(v), vars))
	}

	resp, err := d.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	return resp, data, nil
}

func interpolateURL(tmpl string, vars templateVars) string {
	s := strings.ReplaceAll(tmpl, "{{baseUrl}}", vars.baseURL)
	if vars.hasUnits {
		s = strings.ReplaceAll(s, "{{units}}", strconv.Itoa(vars.units))
	}
	if vars.hasEnabled {
		s = strings.ReplaceAll(s, "{{enabled}}", strconv.FormatBool(vars.enabled))
	}
	if qIdx := strings.Index(s, "?"); qIdx >= 0 {
		pathPart := s[:qIdx]
		queryPart := s[qIdx:]
		pathPart = strings.ReplaceAll(pathPart, "{{customerId}}", url.PathEscape(vars.customerID))
		pathPart = strings.ReplaceAll(pathPart, "{{email}}", url.PathEscape(vars.email))
		queryPart = strings.ReplaceAll(queryPart, "{{customerId}}", url.QueryEscape(vars.customerID))
		queryPart = strings.ReplaceAll(queryPart, "{{email}}", url.QueryEscape(vars.email))
		return pathPart + queryPart
	}
	s = strings.ReplaceAll(s, "{{customerId}}", url.PathEscape(vars.customerID))
	s = strings.ReplaceAll(s, "{{email}}", url.PathEscape(vars.email))
	return s
}

func interpolateString(s string, vars templateVars) string {
	s = strings.ReplaceAll(s, "{{baseUrl}}", vars.baseURL)
	s = strings.ReplaceAll(s, "{{customerId}}", vars.customerID)
	s = strings.ReplaceAll(s, "{{email}}", vars.email)
	if vars.hasUnits {
		s = strings.ReplaceAll(s, "{{units}}", strconv.Itoa(vars.units))
	}
	if vars.hasEnabled {
		s = strings.ReplaceAll(s, "{{enabled}}", strconv.FormatBool(vars.enabled))
	}
	return s
}

func interpolateValue(v any, vars templateVars) any {
	switch x := v.(type) {
	case string:
		if x == "{{units}}" && vars.hasUnits {
			return vars.units
		}
		if x == "{{enabled}}" && vars.hasEnabled {
			return vars.enabled
		}
		return interpolateString(x, vars)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = interpolateValue(val, vars)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = interpolateValue(val, vars)
		}
		return out
	default:
		return v
	}
}

func extractPath(root any, dotPath string) (any, bool) {
	if root == nil || dotPath == "" {
		return nil, false
	}
	cur := root
	for _, part := range strings.Split(dotPath, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		val, exists := m[part]
		if !exists || val == nil {
			return nil, false
		}
		cur = val
	}
	return cur, true
}

func getStringAtPath(root any, dotPath, def string) string {
	v, ok := extractPath(root, dotPath)
	if !ok {
		return def
	}
	if s, ok := v.(string); ok {
		if s == "" {
			return def
		}
		return s
	}
	return fmt.Sprint(v)
}

func getIntAtPath(root any, dotPath string, def int) int {
	v, ok := extractPath(root, dotPath)
	if !ok {
		return def
	}
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return n
		}
	}
	return def
}

func getBoolAtPath(root any, dotPath string, def bool) bool {
	v, ok := extractPath(root, dotPath)
	if !ok {
		return def
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(x))
		if err == nil {
			return b
		}
	case float64:
		return x != 0
	}
	return def
}
