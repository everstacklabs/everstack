package agents

import (
	"context"
	"encoding/json"
	"testing"
)

func TestHandleCreateAgentUsesCommandIDInCreatedEvent(t *testing.T) {
	handler := NewAgentsCommandHandler()
	cmd := NewCreateAgentCommand(
		"tenant-1",
		"Research Agent",
		"runs research tasks",
		"gpt-4o-mini",
		"be helpful",
		[]string{"web_search"},
		nil,
		25,
		10,
		"primary",
		nil,
		"ask",
		false,
		nil,
		nil,
		nil,
		"",
		nil,
		"",
		"",
		"",
		"",
		"",
		"",
		0,
		0,
		0,
		0,
		nil,
		nil,
		false,
		"",
		"",
		"",
		"",
		"",
		0,
		nil,
		false,
		"user-1",
		"",
	)

	events, err := handler.handleCreateAgent(context.Background(), cmd)
	if err != nil {
		t.Fatalf("handleCreateAgent() error = %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("handleCreateAgent() emitted %d events, want 1", len(events))
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}

	if got := payload["id"]; got != cmd.ID {
		t.Fatalf("payload id = %v, want command id %s", got, cmd.ID)
	}
	if got := payload["lifecycle_mode"]; got != "ephemeral" {
		t.Fatalf("payload lifecycle_mode = %v, want ephemeral", got)
	}
}
