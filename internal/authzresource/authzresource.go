// Package authzresource records authorization-graph tuples for resource
// lifecycle events (create/delete) so the ReBAC engine can resolve inherited
// per-resource access. The tuple store is wired once at startup (from the same
// place the enforcement engine is built); until then, or when authz is disabled,
// every recorder is a no-op, so callers can invoke them unconditionally.
package authzresource

import (
	"context"
	"sync"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/pkg/authz"
)

var (
	mu    sync.RWMutex
	store authz.TupleStore
)

// SetStore wires the tuple store used to record resource lifecycle tuples. A nil
// store (the default) makes every recorder a no-op.
func SetStore(s authz.TupleStore) {
	mu.Lock()
	store = s
	mu.Unlock()
}

func current() authz.TupleStore {
	mu.RLock()
	defer mu.RUnlock()
	return store
}

// OnResourceCreated records the parent link tying a newly-created resource to
// its instance (the tenant), so the engine resolves inherited access from the
// caller's session role (see the BridgeStore). Best-effort: failures are logged,
// never returned, so authorization bookkeeping cannot block resource creation.
func OnResourceCreated(ctx context.Context, resourceType, resourceID string) {
	s := current()
	if s == nil || resourceType == "" || resourceID == "" {
		return
	}
	tenant := contextkeys.GetTenantID(ctx)
	if tenant == "" {
		return
	}
	wctx := authz.ContextWithTenant(ctx, tenant)
	if err := s.Write(wctx, authz.ResourceParent(resourceType, resourceID, tenant)); err != nil {
		logger.Warnf("authz: failed to record resource parent for %s:%s: %v", resourceType, resourceID, err)
	}
}

// OnResourceDeleted removes a resource's parent link when it is deleted, so a
// reused id (UUIDs are not reused, but be tidy) cannot inherit stale access.
// Best-effort, same as OnResourceCreated.
func OnResourceDeleted(ctx context.Context, resourceType, resourceID string) {
	s := current()
	if s == nil || resourceType == "" || resourceID == "" {
		return
	}
	tenant := contextkeys.GetTenantID(ctx)
	if tenant == "" {
		return
	}
	wctx := authz.ContextWithTenant(ctx, tenant)
	if err := s.Delete(wctx, authz.ResourceParent(resourceType, resourceID, tenant)); err != nil {
		logger.Warnf("authz: failed to remove resource parent for %s:%s: %v", resourceType, resourceID, err)
	}
}
