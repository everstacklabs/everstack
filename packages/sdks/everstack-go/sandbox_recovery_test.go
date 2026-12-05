package everstack

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckpointProtectionAndRequest(t *testing.T) {
	state := "failed"
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "POST" || r.URL.Path != "/v1/sandbox/source/checkpoints" {
			t.Errorf("wrong request: %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["idempotency_key"] != "stable-key" {
			t.Errorf("missing retry identity: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"operationId": "op", "checkpointId": "point", "state": state})
	}))
	defer srv.Close()
	c := NewClient("pk_test", WithBaseURL(srv.URL))
	actions := 0
	action := func(context.Context) error { actions++; return nil }
	if err := c.Agents.Sandboxes.WithCheckpoint(context.Background(), "source", "stable-key", action); err == nil {
		t.Fatal("failed protection authorized action")
	}
	if actions != 0 {
		t.Fatal("action ran without protection")
	}
	state = "completed"
	if err := c.Agents.Sandboxes.WithCheckpoint(context.Background(), "source", "stable-key", action); err != nil {
		t.Fatal(err)
	}
	if actions != 1 || calls != 2 {
		t.Fatalf("actions=%d captures=%d", actions, calls)
	}
}
