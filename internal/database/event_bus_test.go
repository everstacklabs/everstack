package database

import (
	"context"
	"testing"
	"time"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

func TestInMemoryEventBusPropagatesTenantIdentityToSubscribers(t *testing.T) {
	bus := NewInMemoryEventBus()
	seen := make(chan struct {
		tenantID string
		schema   string
	}, 1)
	if err := bus.Subscribe("tenant-probe", "provider.configured", "providers", func(ctx context.Context, _ Event) error {
		seen <- struct {
			tenantID string
			schema   string
		}{
			tenantID: contextkeys.GetTenantID(ctx),
			schema:   TenantSchemaFromContext(ctx),
		}
		return nil
	}); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	ctx := contextkeys.WithTenantID(context.Background(), "tenant-a")
	ctx = WithTenantSchema(ctx, "tenant-a")
	if err := bus.Publish(ctx, Event{
		ID:     "event-1",
		Type:   "provider.configured",
		Stream: "providers",
	}); err != nil {
		t.Fatalf("publish: %v", err)
	}

	select {
	case got := <-seen:
		if got.tenantID != "tenant-a" {
			t.Fatalf("subscriber tenant ID = %q, want %q", got.tenantID, "tenant-a")
		}
		if got.schema != "tenant-a" {
			t.Fatalf("subscriber tenant schema = %q, want %q", got.schema, "tenant-a")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for event subscriber")
	}
}
