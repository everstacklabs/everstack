package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/commands/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/retention"
)

func TestZeroRetentionEmbeddingEvents(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		ctx := retention.WithPolicy(t.Context(), enabled)
		cmd := gateway.NewProcessEmbeddingCommand("model", []string{"private-canary"}, "user", "key", "trace")
		cmd.RequestMetadata = map[string]any{"unknown": "private-canary"}
		events, err := NewEmbeddingCommandHandler().Handle(ctx, cmd)
		if err != nil {
			t.Fatal(err)
		}
		payloads := make([]json.RawMessage, 0, len(events))
		for _, event := range events {
			payloads = append(payloads, event.Payload)
		}
		data, _ := json.Marshal(payloads)
		if strings.Contains(string(data), "private-canary") == enabled {
			t.Fatalf("enabled=%v unsafe/default events: %s", enabled, data)
		}
		if enabled && len(events) != 2 {
			t.Fatalf("lost accounting events: %s", data)
		}
	}
}
