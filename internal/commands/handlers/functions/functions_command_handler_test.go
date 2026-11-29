package functions

import (
	"context"
	"encoding/json"
	"testing"
)

func TestCreateEventUsesReturnedIDAndKeepsNetworkPolicy(t *testing.T) {
	networkMode := "whitelist"
	allowedHosts := []string{"pypi.org"}
	cmd := NewCreateFunctionCommand("tenant-a", "packages", "", "isolated", nil, nil, nil, &IsolatedConfig{
		Runtime: "python3", Code: "def handler(args): return args", Packages: []string{"requests"},
		NetworkMode: &networkMode, AllowedHosts: &allowedHosts,
	}, 30000, 512, 0, "user-a", "")
	events, err := NewFunctionsCommandHandler().Handle(context.Background(), cmd)
	if err != nil || len(events) != 1 {
		t.Fatalf("Handle() events = %d, err = %v", len(events), err)
	}
	var payload struct {
		ID       string         `json:"id"`
		Isolated IsolatedConfig `json:"isolated"`
	}
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ID != cmd.ID {
		t.Fatalf("stored id = %q, returned id = %q", payload.ID, cmd.ID)
	}
	if payload.Isolated.NetworkMode == nil || *payload.Isolated.NetworkMode != "whitelist" || payload.Isolated.AllowedHosts == nil || len(*payload.Isolated.AllowedHosts) != 1 || (*payload.Isolated.AllowedHosts)[0] != "pypi.org" {
		t.Fatalf("stored network policy = %+v", payload.Isolated)
	}
}

func TestUpdateEventOmitsUnprovidedNetworkFields(t *testing.T) {
	cmd := NewUpdateFunctionCommand("function-a", "tenant-a", "user-a", "")
	cmd.Isolated = &IsolatedConfig{Runtime: "python3", Code: "def handler(args): return args", Packages: []string{"requests"}}
	events, err := NewFunctionsCommandHandler().Handle(context.Background(), cmd)
	if err != nil || len(events) != 1 {
		t.Fatalf("Handle() events = %d, err = %v", len(events), err)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	isolated, ok := payload["isolated"].(map[string]interface{})
	if !ok {
		t.Fatalf("isolated payload = %#v", payload["isolated"])
	}
	if _, ok := isolated["network_mode"]; ok {
		t.Fatalf("network_mode was written for partial update: %#v", isolated)
	}
	if _, ok := isolated["allowed_hosts"]; ok {
		t.Fatalf("allowed_hosts was written for partial update: %#v", isolated)
	}
}

func TestUpdateEventIncludesExplicitNetworkReset(t *testing.T) {
	mode := "deny"
	hosts := []string{}
	cmd := NewUpdateFunctionCommand("function-a", "tenant-a", "user-a", "")
	cmd.Isolated = &IsolatedConfig{Runtime: "python3", Code: "pass", NetworkMode: &mode, AllowedHosts: &hosts}
	events, err := NewFunctionsCommandHandler().Handle(context.Background(), cmd)
	if err != nil || len(events) != 1 {
		t.Fatalf("Handle() events = %d, err = %v", len(events), err)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	isolated := payload["isolated"].(map[string]interface{})
	if isolated["network_mode"] != "deny" {
		t.Fatalf("network_mode = %#v, want deny", isolated["network_mode"])
	}
	if values, ok := isolated["allowed_hosts"].([]interface{}); !ok || len(values) != 0 {
		t.Fatalf("allowed_hosts = %#v, want explicit empty list", isolated["allowed_hosts"])
	}
}
