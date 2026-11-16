package v1

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

// A caller may choose the session id when creating a sandbox. Until
// 2026-11-11 a session id that already belonged to another tenant's sandbox
// returned that sandbox.
func TestSessionIDAvailableToTenant(t *testing.T) {
	mgr := &sandbox.SandboxManager{}
	mgr.SeedSessionsForTest(map[string]*sandbox.Instance{
		"sess-a": {ID: "sbx-a", Config: sandbox.InstanceConfig{TenantID: "tenant-a", SessionID: "sess-a"}},
	})
	s := &Server{sandboxMgr: mgr}
	ctx := context.Background()

	if err := s.sessionIDAvailableToTenant(ctx, "sess-a", "tenant-b"); !errors.Is(err, errSessionIDUnavailable) {
		t.Fatalf("tenant-b must not create under tenant-a's session id, got %v", err)
	}
	if err := s.sessionIDAvailableToTenant(ctx, "sess-a", "tenant-a"); err != nil {
		t.Fatalf("the owner may reuse its own session id, got %v", err)
	}
	if err := s.sessionIDAvailableToTenant(ctx, "sess-new", "tenant-b"); err != nil {
		t.Fatalf("an unused session id is available, got %v", err)
	}
	if err := s.sessionIDAvailableToTenant(ctx, "sess-new", ""); !errors.Is(err, errSessionIDUnavailable) {
		t.Fatalf("a create with no tenant must be refused, got %v", err)
	}
	// The message must not say whose it is or that it exists elsewhere.
	if got := errSessionIDUnavailable.Error(); got != "session_id is not available" {
		t.Fatalf("unexpected message %q", got)
	}
}
