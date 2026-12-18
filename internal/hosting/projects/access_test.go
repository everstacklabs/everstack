package projects

import (
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestAccessRequiresVerifiedDecision(t *testing.T) {
	ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(t.Context(), "one"), "u"))
	d := entryaccess.Decision{InstanceID: "one", OrgID: "org", UserID: "u", Role: "owner", Mode: entryaccess.Enforce, Known: true, Allowed: true,
		Perms: access.Set{"sandboxes.read": {}, "sandboxes.write": {}, "sandboxes.delete": {}}}
	full := Permissions{Read: true, Write: true, Production: true, Delete: true}
	admin := entryaccess.WithDecision(ctx, d)
	require.Equal(t, full, Access(admin, "one"))
	ordinary := Permissions{Read: true, Write: true}
	require.Equal(t, ordinary, Access(sandbox.WithAgentSandbox(admin), "one"))
	require.Equal(t, ordinary, Access(contextkeys.WithAgentHop(admin, 1), "one"))
	require.Empty(t, Access(admin, "other"))
	require.Empty(t, Access(contextkeys.WithUserRole(ctx, "owner"), "one"))
	require.Empty(t, Access(contextkeys.WithAuthenticatedAPIKey(admin, "one", "hash"), "one"))
	require.Empty(t, Access(contextkeys.WithAPIKeyID(admin, "key"), "one"))
	require.Empty(t, Access(contextkeys.WithCloudUserID(admin, "other"), "one"))
	require.Empty(t, Access(entryaccess.WithTarget(admin, entryaccess.Target{InstanceID: "other"}), "one"))
	require.Empty(t, Access(entryaccess.WithTarget(admin, entryaccess.Target{InstanceID: "one", OrganizationID: "other"}), "one"))
	now := time.Now()
	login := deviceauth.WithVerifiedLogin(admin, deviceauth.Login{UserID: "u", InstanceID: "one", OrganizationID: "org", IssuedAt: now, ExpiresAt: now.Add(time.Hour)})
	require.Equal(t, full, Access(login, "one"))
	d.Mode = entryaccess.Shadow
	require.Equal(t, full, Access(entryaccess.WithDecision(ctx, d), "one"))
	d.Known = false
	require.Empty(t, Access(entryaccess.WithDecision(ctx, d), "one"))
	d.Known = true
	d.Mode = entryaccess.Off
	require.Empty(t, Access(entryaccess.WithDecision(ctx, d), "one"))
	d.Mode = entryaccess.Enforce
	d.Allowed = false
	require.Empty(t, Access(entryaccess.WithDecision(ctx, d), "one"))
	d.Allowed = true
	d.Unavailable = true
	require.Empty(t, Access(entryaccess.WithDecision(ctx, d), "one"))
	d.Unavailable = false
	d.Perms = access.Set{"sandboxes.delete": {}}
	require.Equal(t, Permissions{Delete: true}, Access(entryaccess.WithDecision(ctx, d), "one"))
}
