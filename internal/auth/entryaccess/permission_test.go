package entryaccess

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

func TestRequestPermissionsBoundToActorAndInstance(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(context.Background(), "instance"), "user"))
	ctx = WithTarget(ctx, Target{OrganizationID: "org", InstanceID: "instance"})
	decision := Decision{Mode: Enforce, UserID: "user", OrgID: "org", InstanceID: "instance", Known: true, Allowed: true, Perms: access.Set{"agents.read": {}}}
	bound := WithDecision(ctx, decision)
	shadow := decision
	shadow.Mode = Shadow
	unknown := decision
	unknown.Known, unknown.Unavailable, unknown.Allowed = false, true, false
	for _, tc := range []struct {
		name       string
		ctx        context.Context
		permission string
		want       error
	}{
		{"read", bound, "agents.read", nil},
		{"entry", bound, "", nil},
		{"write", bound, "agents.write", ErrPermissionDenied},
		{"unclassified", bound, "unclassified", ErrPermissionDenied},
		{"wrong user", contextkeys.WithUserID(bound, "someone-else"), "agents.read", ErrPolicyUnavailable},
		{"mixed users", contextkeys.WithCloudUserID(bound, "someone-else"), "agents.read", ErrPolicyUnavailable},
		{"wrong instance", contextkeys.WithTenantID(bound, "other"), "agents.read", ErrPolicyUnavailable},
		{"wrong host", WithTarget(bound, Target{InstanceID: "other"}), "agents.read", ErrPolicyUnavailable},
		{"wrong org", WithTarget(bound, Target{OrganizationID: "other", InstanceID: "instance"}), "agents.read", ErrPolicyUnavailable},
		{"unknown", WithDecision(ctx, unknown), "agents.read", ErrPolicyUnavailable},
		{"missing", ctx, "agents.read", ErrPolicyUnavailable},
		{"shadow", WithDecision(ctx, shadow), "agents.write", nil},
		{"machine", contextkeys.WithAuthenticatedAPIKey(context.Background(), "instance", "hash"), "agents.write", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckPermission(tc.ctx, nil, "test", tc.permission); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
