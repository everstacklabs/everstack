package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/commands"
	"github.com/everstacklabs/everstack/internal/commands/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/retention"
)

func TestZeroRetentionChatEvents(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		ctx := retention.WithPolicy(t.Context(), enabled)
		cmd := gateway.NewChatCompletionCommand("model", "provider", []gateway.ChatMessage{{Role: "user", Content: []gateway.MessageContent{{Type: "text", Text: "private-canary"}}}}, false, "user-id", "test-key", "trace-id")
		cmd.RequestMetadata = map[string]any{"unknown": "private-canary"}
		sink := &retentionEventSink{}
		bus := commands.NewCommandBus(sink, sink)
		bus.RegisterHandler(NewChatCommandHandler())
		if err := bus.Dispatch(ctx, cmd); err != nil {
			t.Fatal(err)
		}
		persisted := sink.persisted
		if len(sink.published) != len(persisted) {
			t.Fatal("event publication missing")
		}
		payloads := make([]json.RawMessage, 0, len(persisted)*2)
		for _, event := range append(append([]database.Event{}, persisted...), sink.published...) {
			payloads = append(payloads, event.Payload)
		}
		data, _ := json.Marshal(payloads)
		if strings.Contains(string(data), "private-canary") == enabled {
			t.Fatalf("enabled=%v unsafe/default events: %s", enabled, data)
		}
		if enabled && (len(persisted) != 2 || !strings.Contains(string(data), `"message_count":1`)) {
			t.Fatalf("lost metadata: %s", data)
		}
	}
	ctx := retention.WithPolicy(t.Context(), true)
	event := EmitFallbackFailedEvent(ctx, "model", "private-canary", 2, "user", "key", "correlation", "private-canary")
	if strings.Contains(string(event.Payload), "private-canary") || !strings.Contains(string(event.Payload), `"fallback_attempts":2`) {
		t.Fatal(string(event.Payload))
	}
	event = EmitSessionErrorEvent(ctx, "session", "model", "provider_error", "private-canary", "user", "key", "correlation")
	if strings.Contains(string(event.Payload), "private-canary") {
		t.Fatal(string(event.Payload))
	}
}

// Capture both persistence and projection publication: neither may see content.
type retentionEventSink struct{ persisted, published []database.Event }

func (s *retentionEventSink) Append(_ context.Context, events ...database.Event) error {
	s.persisted = append(s.persisted, events...)
	return nil
}
func (s *retentionEventSink) Publish(_ context.Context, events ...database.Event) error {
	s.published = append(s.published, events...)
	return nil
}
