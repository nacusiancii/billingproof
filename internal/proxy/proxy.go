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
// subscription state and observe outgoing metered usage events — implemented by
// both an in-process ShadowProxy and a RemoteProxy client pointing at a
// standalone `billingproof proxy` process.
type Backend interface {
	URL() string
	SetCanonicalSubscription(sub ShadowSubscription)
	GetTotalMeteredUnits(customerID string) int
	Payments() []RecordedPayment
	SetPaymentPaid(id string, paid bool)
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

// RouteHandler handles provider-specific HTTP routes against the shared canonical Store.
// It returns true when it handled the request and wrote a response.
type RouteHandler func(w http.ResponseWriter, r *http.Request, body []byte, store *Store) bool

// Store holds thread-safe canonical subscription state and recorded meter events
// shared across any mounted provider route handlers.
type Store struct {
	mu            sync.RWMutex
	meterEvents   map[string][]RecordedMeterEvent
	subscriptions map[string]ShadowSubscription
	payments      []RecordedPayment
	prices        map[string]int64
}

func NewStore() *Store {
	return &Store{
		meterEvents:   make(map[string][]RecordedMeterEvent),
		subscriptions: make(map[string]ShadowSubscription),
		prices:        make(map[string]int64),
	}
}

func (s *Store) SetCanonicalSubscription(sub ShadowSubscription) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.subscriptions[sub.ID] = sub
}

func (s *Store) GetCanonicalSubscription(subID string) (ShadowSubscription, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sub, ok := s.subscriptions[subID]
	return sub, ok
}

func (s *Store) SubscriptionCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.subscriptions)
}

func (s *Store) RecordMeterEvent(rec RecordedMeterEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.meterEvents[rec.CustomerID] = append(s.meterEvents[rec.CustomerID], rec)
}

func (s *Store) GetMeterEvents(customerID string) []RecordedMeterEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.meterEvents[customerID]
	out := make([]RecordedMeterEvent, len(src))
	copy(out, src)
	return out
}

func (s *Store) GetTotalMeteredUnits(customerID string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	events := s.meterEvents[customerID]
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

func (s *Store) ClearCustomer(customerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.meterEvents, customerID)
}

// ShadowProxy is a local recording & canonical-state shadow proxy server.
// Provider adapters mount their wire routes via RouteHandler; management routes
// (/__proxy/*) are served directly so RemoteProxy works identically for all providers.
type ShadowProxy struct {
	mu       sync.RWMutex
	store    *Store
	handlers []RouteHandler
	server   *http.Server
	listener net.Listener
	port     int
}

func New(handlers ...RouteHandler) *ShadowProxy {
	copied := make([]RouteHandler, 0, len(handlers))
	for _, h := range handlers {
		if h != nil {
			copied = append(copied, h)
		}
	}
	return &ShadowProxy{
		store:    NewStore(),
		handlers: copied,
	}
}

func (p *ShadowProxy) Store() *Store {
	return p.store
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
	p.store.SetCanonicalSubscription(sub)
}

func (p *ShadowProxy) GetCanonicalSubscription(subID string) (ShadowSubscription, bool) {
	return p.store.GetCanonicalSubscription(subID)
}

func (p *ShadowProxy) GetMeterEvents(customerID string) []RecordedMeterEvent {
	return p.store.GetMeterEvents(customerID)
}

func (p *ShadowProxy) GetTotalMeteredUnits(customerID string) int {
	return p.store.GetTotalMeteredUnits(customerID)
}

func (p *ShadowProxy) Payments() []RecordedPayment { return p.store.Payments() }

func (p *ShadowProxy) SetPaymentPaid(id string, paid bool) { p.store.SetPaymentPaid(id, paid) }

func (p *ShadowProxy) ClearCustomer(customerID string) {
	p.store.ClearCustomer(customerID)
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
	pathname := r.URL.Path

	if r.Method == http.MethodGet && pathname == "/__proxy/health" {
		WriteJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"service":       "billingproof-proxy",
			"subscriptions": p.store.SubscriptionCount(),
		})
		return
	}

	if r.Method == http.MethodPut && strings.HasPrefix(pathname, "/__proxy/subscriptions/") {
		var sub ShadowSubscription
		if err := json.Unmarshal(bodyBytes, &sub); err != nil {
			WriteJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if sub.ID == "" {
			sub.ID = strings.TrimPrefix(pathname, "/__proxy/subscriptions/")
		}
		p.store.SetCanonicalSubscription(sub)
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "id": sub.ID})
		return
	}

	if r.Method == http.MethodGet && pathname == "/__proxy/meter_events" {
		cid := r.URL.Query().Get("customerId")
		WriteJSON(w, http.StatusOK, map[string]any{
			"customerId": cid,
			"totalUnits": p.store.GetTotalMeteredUnits(cid),
		})
		return
	}

	if r.Method == http.MethodGet && pathname == "/__proxy/payments" {
		WriteJSON(w, http.StatusOK, map[string]any{"payments": p.store.Payments()})
		return
	}

	if r.Method == http.MethodPut && strings.HasPrefix(pathname, "/__proxy/payments/") {
		id, _ := url.PathUnescape(strings.TrimPrefix(pathname, "/__proxy/payments/"))
		p.store.SetPaymentPaid(id, r.URL.Query().Get("paid") == "true")
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
		return
	}

	for _, handler := range p.handlers {
		if handler(w, r, bodyBytes, p.store) {
			return
		}
	}

	WriteJSON(w, http.StatusNotFound, map[string]any{
		"error": map[string]any{
			"type":    "invalid_request_error",
			"message": fmt.Sprintf("Unrecognized proxy route: %s %s", r.Method, pathname),
		},
	})
}

func ParseIntAny(v any) int {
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

func WriteJSON(w http.ResponseWriter, status int, body any) {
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

func (r *RemoteProxy) Payments() []RecordedPayment {
	resp, err := r.client.Get(r.baseURL + "/__proxy/payments")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var out struct {
		Payments []RecordedPayment `json:"payments"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Payments == nil {
		if err == nil {
			return []RecordedPayment{}
		}
		return nil
	}
	return out.Payments
}

func (r *RemoteProxy) SetPaymentPaid(id string, paid bool) {
	req, err := http.NewRequest(http.MethodPut, r.baseURL+"/__proxy/payments/"+url.PathEscape(id)+"?paid="+strconv.FormatBool(paid), nil)
	if err != nil {
		return
	}
	resp, err := r.client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}
