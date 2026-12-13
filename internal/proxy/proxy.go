package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Backend is the interface used by the chaos engine to coordinate canonical
// subscription state and observe outgoing Stripe meter events — implemented by
// both an in-process ShadowProxy and a RemoteProxy client pointing at a
// standalone `billingproof proxy` process.
type Backend interface {
	URL() string
	SetCanonicalSubscription(sub ShadowSubscription)
	GetTotalMeteredUnits(customerID string) int
}

type RecordedMeterEvent struct {
	Timestamp  int64  `json:"timestamp"`
	EventName  string `json:"eventName"`
	CustomerID string `json:"customerId"`
	Value      int    `json:"value"`
	Identifier string `json:"identifier,omitempty"`
}

type ShadowSubscription struct {
	ID               string `json:"id"`
	Customer         string `json:"customer"`
	Status           string `json:"status"`
	Plan             string `json:"plan"`
	CurrentPeriodEnd int64  `json:"current_period_end"`
}

// ShadowProxy is a local STRIPE_API_BASE recording & canonical-state shadow proxy.
//
// 1. Records outgoing POST /v1/billing/meter_events (and /v2/billing/meter_events)
//    with Stripe identifier-based idempotency.
// 2. Serves canonical GET /v1/subscriptions/:id and GET /v1/customers/:id so target
//    apps that implement stripe.subscriptions.retrieve() receive canonical state.
type ShadowProxy struct {
	mu            sync.RWMutex
	meterEvents   map[string][]RecordedMeterEvent
	subscriptions map[string]ShadowSubscription
	server        *http.Server
	listener      net.Listener
	port          int
}

func New() *ShadowProxy {
	return &ShadowProxy{
		meterEvents:   make(map[string][]RecordedMeterEvent),
		subscriptions: make(map[string]ShadowSubscription),
	}
}

func (p *ShadowProxy) URL() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.port == 0 {
		return ""
	}
	return fmt.Sprintf("http://127.0.0.1:%d", p.port)
}

func (p *ShadowProxy) Port() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.port
}

func (p *ShadowProxy) SetCanonicalSubscription(sub ShadowSubscription) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.subscriptions[sub.ID] = sub
}

func (p *ShadowProxy) GetCanonicalSubscription(subID string) (ShadowSubscription, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	sub, ok := p.subscriptions[subID]
	return sub, ok
}

func (p *ShadowProxy) GetMeterEvents(customerID string) []RecordedMeterEvent {
	p.mu.RLock()
	defer p.mu.RUnlock()
	src := p.meterEvents[customerID]
	out := make([]RecordedMeterEvent, len(src))
	copy(out, src)
	return out
}

func (p *ShadowProxy) GetTotalMeteredUnits(customerID string) int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	events := p.meterEvents[customerID]
	seen := make(map[string]struct{})
	total := 0
	for _, ev := range events {
		if ev.Identifier != "" {
			if _, dup := seen[ev.Identifier]; dup {
				continue
			}
			seen[ev.Identifier] = struct{}{}
		}
		total += ev.Value
	}
	return total
}

func (p *ShadowProxy) ClearCustomer(customerID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.meterEvents, customerID)
}

func (p *ShadowProxy) Start(preferredPort int) (string, error) {
	p.mu.Lock()
	if p.server != nil {
		u := fmt.Sprintf("http://127.0.0.1:%d", p.port)
		p.mu.Unlock()
		return u, nil
	}
	p.mu.Unlock()

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", preferredPort))
	if err != nil {
		return "", err
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return "", fmt.Errorf("unexpected listener address %v", ln.Addr())
	}

	srv := &http.Server{
		Handler:           http.HandlerFunc(p.serveHTTP),
		ReadHeaderTimeout: 10 * time.Second,
	}

	p.mu.Lock()
	p.listener = ln
	p.server = srv
	p.port = tcpAddr.Port
	u := fmt.Sprintf("http://127.0.0.1:%d", p.port)
	p.mu.Unlock()

	go func() {
		_ = srv.Serve(ln)
	}()

	return u, nil
}

func (p *ShadowProxy) Stop(ctx context.Context) error {
	p.mu.Lock()
	srv := p.server
	p.server = nil
	p.listener = nil
	p.port = 0
	p.mu.Unlock()

	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

func (p *ShadowProxy) serveHTTP(w http.ResponseWriter, r *http.Request) {
	bodyBytes, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	rawBody := string(bodyBytes)
	pathname := r.URL.Path

	if r.Method == http.MethodPost && (pathname == "/v1/billing/meter_events" || pathname == "/v2/billing/meter_events") {
		p.handleMeterEvent(w, rawBody)
		return
	}

	if r.Method == http.MethodGet && strings.HasPrefix(pathname, "/v1/subscriptions/") {
		subID, err := url.PathUnescape(strings.TrimPrefix(pathname, "/v1/subscriptions/"))
		if err == nil && !strings.Contains(subID, "/") {
			p.handleGetSubscription(w, subID)
			return
		}
	}

	if r.Method == http.MethodGet && strings.HasPrefix(pathname, "/v1/customers/") {
		custID, err := url.PathUnescape(strings.TrimPrefix(pathname, "/v1/customers/"))
		if err == nil && !strings.Contains(custID, "/") {
			writeJSON(w, http.StatusOK, map[string]any{
				"id":     custID,
				"object": "customer",
				"email":  fmt.Sprintf("%s@billingproof.test", custID),
			})
			return
		}
	}

	if r.Method == http.MethodGet && pathname == "/__proxy/health" {
		p.mu.RLock()
		subCount := len(p.subscriptions)
		p.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"service":       "billingproof-proxy",
			"subscriptions": subCount,
		})
		return
	}

	if r.Method == http.MethodPut && strings.HasPrefix(pathname, "/__proxy/subscriptions/") {
		var sub ShadowSubscription
		if err := json.Unmarshal(bodyBytes, &sub); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if sub.ID == "" {
			sub.ID, _ = url.PathUnescape(strings.TrimPrefix(pathname, "/__proxy/subscriptions/"))
		}
		p.SetCanonicalSubscription(sub)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": sub.ID})
		return
	}

	if r.Method == http.MethodGet && pathname == "/__proxy/meter_events" {
		cid := r.URL.Query().Get("customerId")
		writeJSON(w, http.StatusOK, map[string]any{
			"customerId": cid,
			"totalUnits": p.GetTotalMeteredUnits(cid),
		})
		return
	}

	writeJSON(w, http.StatusNotFound, map[string]any{
		"error": map[string]any{
			"type":    "invalid_request_error",
			"message": fmt.Sprintf("Unrecognized proxy route: %s %s", r.Method, pathname),
		},
	})
}

func (p *ShadowProxy) handleMeterEvent(w http.ResponseWriter, rawBody string) {
	eventName := "overage_credits"
	customerID := "unknown"
	value := 0
	identifier := ""

	trimmed := strings.TrimSpace(rawBody)
	if strings.HasPrefix(trimmed, "{") {
		var parsed struct {
			EventName  string         `json:"event_name"`
			Identifier string         `json:"identifier"`
			Payload    map[string]any `json:"payload"`
		}
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			if parsed.EventName != "" {
				eventName = parsed.EventName
			}
			identifier = parsed.Identifier
			if parsed.Payload != nil {
				if v, ok := parsed.Payload["stripe_customer_id"]; ok && v != nil {
					customerID = fmt.Sprint(v)
				} else if v, ok := parsed.Payload["customer_id"]; ok && v != nil {
					customerID = fmt.Sprint(v)
				}
				if v, ok := parsed.Payload["value"]; ok && v != nil {
					value = parseIntAny(v)
				}
			}
		}
	} else {
		vals, err := url.ParseQuery(rawBody)
		if err == nil {
			if v := vals.Get("event_name"); v != "" {
				eventName = v
			}
			identifier = vals.Get("identifier")
			if v := vals.Get("payload[stripe_customer_id]"); v != "" {
				customerID = v
			} else if v := vals.Get("payload[customer_id]"); v != "" {
				customerID = v
			}
			if v := vals.Get("payload[value]"); v != "" {
				if n, err := strconv.Atoi(v); err == nil {
					value = n
				}
			}
		}
	}

	rec := RecordedMeterEvent{
		Timestamp:  time.Now().UnixMilli(),
		EventName:  eventName,
		CustomerID: customerID,
		Value:      value,
		Identifier: identifier,
	}

	p.mu.Lock()
	p.meterEvents[customerID] = append(p.meterEvents[customerID], rec)
	p.mu.Unlock()

	respID := identifier
	if respID == "" {
		respID = fmt.Sprintf("mev_%d", time.Now().UnixMilli())
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"object":     "billing.meter_event",
		"identifier": respID,
		"event_name": eventName,
		"payload": map[string]string{
			"stripe_customer_id": customerID,
			"value":              strconv.Itoa(value),
		},
		"timestamp": time.Now().Unix(),
	})
}

func (p *ShadowProxy) handleGetSubscription(w http.ResponseWriter, subID string) {
	sub, ok := p.GetCanonicalSubscription(subID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": map[string]any{
				"type":    "invalid_request_error",
				"message": fmt.Sprintf("No such subscription: '%s'", subID),
			},
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":                 sub.ID,
		"object":             "subscription",
		"customer":           sub.Customer,
		"status":             sub.Status,
		"current_period_end": sub.CurrentPeriodEnd,
		"metadata":           map[string]string{"plan": sub.Plan},
	})
}

func parseIntAny(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		n, _ := strconv.Atoi(fmt.Sprint(v))
		return n
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// RemoteProxy connects to an already-running standalone `billingproof proxy`.
type RemoteProxy struct {
	baseURL string
	client  *http.Client
}

func ConnectRemote(baseURL string) (*RemoteProxy, error) {
	clean := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(clean + "/__proxy/health")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("proxy health returned HTTP %d", resp.StatusCode)
	}
	var health struct {
		OK      bool   `json:"ok"`
		Service string `json:"service"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil || !health.OK || health.Service != "billingproof-proxy" {
		return nil, fmt.Errorf("endpoint at %s is not a BillingProof shadow proxy", clean)
	}
	return &RemoteProxy{baseURL: clean, client: c}, nil
}

func (r *RemoteProxy) URL() string {
	return r.baseURL
}

func (r *RemoteProxy) SetCanonicalSubscription(sub ShadowSubscription) {
	b, err := json.Marshal(sub)
	if err != nil {
		return
	}
	req, err := http.NewRequest(http.MethodPut, r.baseURL+"/__proxy/subscriptions/"+url.PathEscape(sub.ID), bytes.NewReader(b))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}

func (r *RemoteProxy) GetTotalMeteredUnits(customerID string) int {
	resp, err := r.client.Get(r.baseURL + "/__proxy/meter_events?customerId=" + url.QueryEscape(customerID))
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var out struct {
		TotalUnits int `json:"totalUnits"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0
	}
	return out.TotalUnits
}
