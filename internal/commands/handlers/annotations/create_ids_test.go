package annotations

import (
	"context"
	"encoding/json"
	"testing"
)

// CreateQueue returns cmd.ID to the caller, so the projected row must be
// stored under that same id.
func TestCreateQueuePersistsTheReturnedID(t *testing.T) {
	h := NewAnnotationsCommandHandler()
	cmd := NewCreateQueueCommand("tenant-a", "review", "", "active", "manual", nil, nil, "", "user-a", "")
	evs, err := h.Handle(context.Background(), cmd)
	if err != nil {
		t.Fatalf("create queue: %v", err)
	}
	var p map[string]interface{}
	if err := json.Unmarshal(evs[0].Payload, &p); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if p["id"] != cmd.ID {
		t.Fatalf("queue payload id = %v, want cmd.ID %q", p["id"], cmd.ID)
	}
}
