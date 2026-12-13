package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nacusiancii/billingproof/internal/engine"
)

type BreakerTrippedError struct {
	Message               string `json:"message"`
	CheckoutURL           string `json:"checkoutUrl"`
	SessionID             string `json:"sessionId,omitempty"`
	RemainingCreditsCents int    `json:"remainingCreditsCents"`
	BreakerUsed           int    `json:"breakerUsed"`
	BreakerLimit          int    `json:"breakerLimit"`
}

func (e *BreakerTrippedError) Error() string {
	return fmt.Sprintf("CIRCUIT_BREAKER_TRIPPED: %s (topup: %s)", e.Message, e.CheckoutURL)
}

func IsBreakerTripped(err error) (*BreakerTrippedError, bool) {
	var target *BreakerTrippedError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

type AccountResponse struct {
	APIKey              string `json:"apiKey"`
	TenantID            string `json:"tenantId"`
	CustomerID          string `json:"customerId"`
	StarterCreditsCents int    `json:"starterCreditsCents"`
	BreakerLimit        int    `json:"breakerLimit"`
	Mode                string `json:"mode"`
	CreditGrantID       string `json:"creditGrantId,omitempty"`
	TransitionMeterID   string `json:"transitionMeterId,omitempty"`
	DefectMeterID       string `json:"defectMeterId,omitempty"`
}

type BudgetStatus struct {
	Mode                  string   `json:"mode"`
	TenantID              string   `json:"tenantId"`
	CustomerID            string   `json:"customerId"`
	StarterCreditsCents   int      `json:"starterCreditsCents"`
	TopUpCreditsCents     int      `json:"topUpCreditsCents"`
	ComputeSpentCents     int      `json:"computeSpentCents"`
	OutcomeSpentCents     int      `json:"outcomeSpentCents"`
	TotalSpentCents       int      `json:"totalSpentCents"`
	RemainingCreditsCents int      `json:"remainingCreditsCents"`
	UniqueDefectsCaught   []string `json:"uniqueDefectsCaught"`
	BreakerUsed           int      `json:"breakerUsed"`
	BreakerLimit          int      `json:"breakerLimit"`
	BreakerTripped        bool     `json:"breakerTripped"`
	TransitionMeterID     string   `json:"transitionMeterId,omitempty"`
	DefectMeterID         string   `json:"defectMeterId,omitempty"`
	CreditGrantID         string   `json:"creditGrantId,omitempty"`
	LastCheckoutURL       string   `json:"lastCheckoutUrl,omitempty"`
}

type RecordRunRequest struct {
	RunID               string   `json:"runId"`
	TargetName          string   `json:"targetName"`
	Transitions         int      `json:"transitions"`
	RawTransitions      int      `json:"rawTransitions,omitempty"`
	FailingInvariantIDs []string `json:"failingInvariantIds"`
	Score               int      `json:"score"`
	MaxScore            int      `json:"maxScore"`
	Seed                uint32   `json:"seed"`
	HeldOutPassed       *bool    `json:"heldOutPassed,omitempty"`
	SummaryLine         string   `json:"summaryLine,omitempty"`
	DurationMs          int64    `json:"durationMs,omitempty"`
}

type RecordRunResponse struct {
	RunID   string                    `json:"runId"`
	Receipt engine.StripeMeterReceipt `json:"receipt"`
}

type TopUpResponse struct {
	CheckoutURL string `json:"checkoutUrl"`
	SessionID   string `json:"sessionId"`
	LiveStripe  bool   `json:"liveStripe"`
}

type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

func New(baseURL, apiKey string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  strings.TrimSpace(apiKey),
		http:    &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *Client) CreateAccount(ctx context.Context, name, email string) (*AccountResponse, error) {
	body := map[string]string{}
	if name != "" {
		body["name"] = name
	}
	if email != "" {
		body["email"] = email
	}
	var out AccountResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/accounts", body, false, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetBudget(ctx context.Context) (*BudgetStatus, error) {
	var out BudgetStatus
	if err := c.doJSON(ctx, http.MethodGet, "/v1/budget", nil, true, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RecordRun(ctx context.Context, req RecordRunRequest) (*RecordRunResponse, error) {
	var out RecordRunResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/runs", req, true, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateTopUp(ctx context.Context) (*TopUpResponse, error) {
	var out TopUpResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/topup", map[string]any{}, true, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, withKey bool, out any) error {
	var reader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if withKey {
		if c.apiKey == "" {
			return fmt.Errorf("no BILLINGPROOF_API_KEY configured; run `billingproof init` or pass --local")
		}
		req.Header.Set("X-API-Key", c.apiKey)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("service request %s %s failed: %w", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))

	if resp.StatusCode == http.StatusPaymentRequired {
		var bErr BreakerTrippedError
		if err := json.Unmarshal(data, &bErr); err == nil && bErr.Message != "" {
			return &bErr
		}
		return &BreakerTrippedError{Message: strings.TrimSpace(string(data))}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("service %s %s returned HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(data)))
	}

	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode %s %s response: %w", method, path, err)
		}
	}
	return nil
}
