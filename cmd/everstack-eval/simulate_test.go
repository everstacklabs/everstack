package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSimulateUsesGatewaySessionAndRetainsInitialTurn(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("x-evs-api-key") != "local-test" || r.Header.Get("x-session-id") != "airport-lookup" {
			t.Error("simulation request missing credentials, session or route")
		}
		var req struct {
			Model    string            `json:"model"`
			Messages []chatMsg         `json:"messages"`
			Metadata map[string]string `json:"metadata"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Metadata["everstack.scenario_id"] != "airport-lookup" {
			t.Error("scenario metadata missing")
		}
		switch calls.Add(1) {
		case 1:
			if req.Model != "target" || len(req.Messages) != 1 || req.Messages[0].Content != "Which airport?" {
				t.Errorf("invalid first turn: %#v", req.Messages)
			}
			fmt.Fprintln(w, `{"result":{"choices":[{"message":{"content":[{"text":"Heath"},{"text":"row"}]}}]}}`)
		case 2:
			if req.Model != "persona" || len(req.Messages) != 3 || req.Messages[1] != (chatMsg{Role: "assistant", Content: "Which airport?"}) || req.Messages[2] != (chatMsg{Role: "user", Content: "Heathrow"}) {
				t.Errorf("persona missed context: %#v", req.Messages)
			}
			fmt.Fprintln(w, `{"choices":[{"message":{"content":"What is the code?"}}]}`)
		case 3:
			if req.Model != "target" || len(req.Messages) != 3 || req.Messages[2].Content != "What is the code?" {
				t.Errorf("target missed context: %#v", req.Messages)
			}
			fmt.Fprintln(w, `{"choices":[{"message":{"content":"LHR [END]"}}]}`)
		default:
			t.Error("simulation continued after the stop marker")
		}
	}))
	defer server.Close()
	t.Setenv("EVERSTACK_API_KEY", "local-test")
	args := []string{"--base-url", server.URL + "/", "--id", "airport-lookup", "--persona", "Ask about airports", "--target", "target", "--persona-model", "persona", "--initial", "Which airport?", "--quiet"}
	if got := simulateCmd(args); got != exitOK || calls.Load() != 3 {
		t.Errorf("code %d after %d requests", got, calls.Load())
	}
	for _, extra := range [][]string{{"--max-turns", "0"}, {"--timeout", "0s"}, {"extra"}} {
		if got := simulateCmd(append(args, extra...)); got != exitUsageOrServer {
			t.Errorf("expected invalid parameters for %v", extra)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("invalid arguments sent requests")
	}
}

func TestSimulateRejectsFailedOrEmptyResponse(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{
		{http.StatusBadGateway, "private-detail"},
		{http.StatusOK, `{"error":{"message":"private-detail"}}`},
		{http.StatusOK, `{"result":{"error":{"message":"private-detail"}}}`},
		{http.StatusOK, `{"result":{"choices":[]}}`},
		{http.StatusOK, `{"choices":[{"message":{"content":"   "}}]}`},
		{http.StatusOK, `{"choices":[{"message":{"content":null,"tool_calls":[{}]}}]}`},
		{http.StatusOK, "private-detail"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}))
		_, err := cliChatCompletion(context.Background(), server.URL, "local-test", "demo", nil, "case")
		server.Close()
		if err == nil || strings.Contains(err.Error(), "private-detail") {
			t.Errorf("expected sanitized error for status %d, got %v", tc.status, err)
		}
	}
}
