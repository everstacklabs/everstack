package functions

import (
	"context"
	"encoding/json"
	"testing"
)

func TestCreateEventUsesReturnedIDAndKeepsNetworkPolicy(t *testing.T) {
	cmd := NewCreateFunctionCommand("tenant-a", "packages", "", "isolated", nil, nil, nil, &IsolatedConfig{
		Runtime: "python3", Code: "def handler(args): return args", Packages: []string{"requests"},
		NetworkMode: "whitelist", AllowedHosts: []string{"pypi.org"},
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
	if payload.Isolated.NetworkMode != "whitelist" || len(payload.Isolated.AllowedHosts) != 1 || payload.Isolated.AllowedHosts[0] != "pypi.org" {
		t.Fatalf("stored network policy = %+v", payload.Isolated)
	}
}
