package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nacusiancii/billingproof/internal/provider"
	"github.com/nacusiancii/billingproof/internal/proxy"
)

func TestMCPInitializeToolsListAndBudgetCall(t *testing.T) {
	p := proxy.New(provider.AllProxyHandlers()...)
	proxyURL, err := p.Start(0)
	if err != nil {
		t.Fatalf("start proxy: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = p.Stop(ctx)
	}()

	srv := NewServer(Options{
		Version:   "0.1.0-test",
		LocalOnly: true,
		Proxy:     p,
	})

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"billingproof_budget_status","arguments":{}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses (notification produces none), got %d:\n%s", len(lines), out.String())
	}

	// 1. Check initialize
	var initResp struct {
		ID     int `json:"id"`
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			ServerInfo      struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatalf("unmarshal init: %v", err)
	}
	if initResp.Result.ServerInfo.Name != "billingproof" {
		t.Fatalf("unexpected serverInfo: %+v", initResp.Result.ServerInfo)
	}

	// 2. Check tools/list: exact 5 tools, NO billingproof_analyze, and provider + replay enums present
	var listResp struct {
		ID     int `json:"id"`
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	gotNames := map[string]bool{}
	toolsByName := map[string]map[string]any{}
	for _, tl := range listResp.Result.Tools {
		gotNames[tl.Name] = true
		toolsByName[tl.Name] = tl.InputSchema
	}
	if len(gotNames) != 5 {
		t.Fatalf("expected exactly 5 tools, got %d: %v", len(gotNames), gotNames)
	}
	if gotNames["billingproof_analyze"] {
		t.Fatalf("billingproof_analyze MUST NOT be exposed")
	}
	for _, expected := range []string{
		"billingproof_verify",
		"billingproof_replay_incident",
		"billingproof_generate_tests",
		"billingproof_budget_status",
		"billingproof_topup_credits",
	} {
		if !gotNames[expected] {
			t.Fatalf("missing expected MCP tool %q", expected)
		}
	}

	verifyProps, _ := toolsByName["billingproof_verify"]["properties"].(map[string]any)
	provProp, _ := verifyProps["provider"].(map[string]any)
	provEnum, _ := provProp["enum"].([]any)
	if len(provEnum) == 0 || provEnum[0] != "stripe" {
		t.Fatalf("expected billingproof_verify provider enum containing stripe, got %v", provEnum)
	}

	replayProps, _ := toolsByName["billingproof_replay_incident"]["properties"].(map[string]any)
	eventsProp, _ := replayProps["events"].(map[string]any)
	itemsProp, _ := eventsProp["items"].(map[string]any)
	itemProps, _ := itemsProp["properties"].(map[string]any)
	evTypeProp, _ := itemProps["eventType"].(map[string]any)
	evEnum, _ := evTypeProp["enum"].([]any)
	if len(evEnum) != 5 {
		t.Fatalf("expected 5 Stripe replay events in schema, got %v", evEnum)
	}

	// 3. Check tools/call -> billingproof_budget_status includes stripe_proxy_url
	var callResp struct {
		ID     int `json:"id"`
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &callResp); err != nil {
		t.Fatalf("unmarshal call: %v", err)
	}
	if len(callResp.Result.Content) == 0 || !strings.Contains(callResp.Result.Content[0].Text, proxyURL) {
		t.Fatalf("expected budget_status to include proxy URL %q, got: %s", proxyURL, lines[2])
	}
}
