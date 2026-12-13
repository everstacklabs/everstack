package v1

import (
	"context"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

// completed_by / skipped_by come from the authenticated request only.
func TestAnnotationActorComesFromAuthenticatedContext(t *testing.T) {
	if got := annotationActor(contextkeys.WithUserID(context.Background(), "user-a")); got != "user-a" {
		t.Fatalf("session user actor = %q, want user-a", got)
	}
	if got := annotationActor(contextkeys.WithAPIKeyID(context.Background(), "key-1")); got != "api_key:key-1" {
		t.Fatalf("api key actor = %q, want api_key:key-1", got)
	}
	if got := annotationActor(context.Background()); got != "" {
		t.Fatalf("unauthenticated actor = %q, want empty", got)
	}
}
