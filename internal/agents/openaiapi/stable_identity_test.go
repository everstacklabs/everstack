package openaiapi

import (
	"context"
	"errors"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/keyidentity"
)

func TestAPIKeyOwnershipSurvivesHashChangeWithoutRoleEscalation(t *testing.T) {
	t.Setenv(keyidentity.WriteStableEnv, "true")
	for _, hash := range []string{"before", "after"} {
		ctx := contextkeys.WithAuthenticatedAPIKeyID(context.Background(), "tenant", hash, "stable-id")
		o, err := OwnershipFromContext(ctx)
		if err != nil || o.PrincipalID != "apikey:stable-id" {
			t.Fatalf("ownership changed: %+v %v", o, err)
		}
		if err := authorize(o, "connection:write"); !errors.Is(err, ErrForbidden) {
			t.Fatalf("key acquired credential write: %v", err)
		}
	}
	ctx := contextkeys.WithAuthenticatedAPIKey(context.Background(), "tenant", "without-id")
	if _, err := OwnershipFromContext(ctx); !errors.Is(err, ErrForbidden) {
		t.Fatalf("missing record ID accepted: %v", err)
	}
}
