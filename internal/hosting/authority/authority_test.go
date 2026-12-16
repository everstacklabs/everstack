package authority

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestVerdictRequiresCompleteEvidence(t *testing.T) {
	a := Approval{"instance", "org", "user", "membership"}
	d := entryaccess.Decision{InstanceID: a.Instance, OrgID: a.Organization, UserID: a.User, PlatformUserID: a.User,
		Known: true, Mode: entryaccess.Enforce, MembershipID: a.Membership, Role: "member", Perms: access.Set{"sandboxes.read": {}}}
	n := Need{Roles: []string{"member"}, Permission: "sandboxes.read"}
	for _, tc := range []struct {
		name   string
		change func(*entryaccess.Decision)
		want   Verdict
	}{
		{"current", func(*entryaccess.Decision) {}, Permit},
		{"unknown", func(d *entryaccess.Decision) { d.Known = false }, Retry},
		{"unavailable", func(d *entryaccess.Decision) { d.Unavailable = true }, Retry},
		{"off", func(d *entryaccess.Decision) { d.Mode = entryaccess.Off }, Retry},
		{"other instance", func(d *entryaccess.Decision) { d.InstanceID = "other" }, Retry},
		{"other organization", func(d *entryaccess.Decision) { d.OrgID = "other" }, Retry},
		{"other user", func(d *entryaccess.Decision) { d.UserID = "other" }, Retry},
		{"other principal", func(d *entryaccess.Decision) { d.PlatformUserID = "other" }, Retry},
		{"no membership evidence", func(d *entryaccess.Decision) { d.MembershipID = "" }, Retry},
		{"rejoined", func(d *entryaccess.Decision) { d.MembershipID = "replacement" }, Revoke},
		{"role changed", func(d *entryaccess.Decision) { d.Role = "viewer" }, Revoke},
		{"permission withdrawn", func(d *entryaccess.Decision) { d.Perms = nil }, Revoke},
		{"left", func(d *entryaccess.Decision) { d.Role = ""; d.MembershipID = ""; d.Perms = nil }, Revoke},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []entryaccess.Mode{entryaccess.Enforce, entryaccess.Shadow} {
				current := d
				current.Mode = mode
				tc.change(&current)
				require.Equal(t, tc.want, n.Verdict(a, current))
			}
		})
	}
}

func TestPGDecideFreshMembership(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	e := sessionlivetest.NewPlatform(t)
	org := uuid.New()
	e.AddOrgMembership(t, org, "owner")
	a := Approval{Instance: uuid.NewString(), Organization: org.String(), User: e.UserID.String()}
	ws := uuid.New()
	e.Exec(t, `INSERT INTO everstack.workspaces(id,organization_id,slug,name,gateway_url)
 VALUES($1,$2,'workspace','Workspace','https://instance.test')`, ws, org)
	e.Exec(t, `INSERT INTO everstack.tenant_config(instance_id,organization_id,workspace_id,slug,org_slug,schema_name,gateway_url)
 VALUES($1,$2,$3,'instance','org','tenant_example','https://instance.test')`, a.Instance, org, ws)
	ctx := t.Context()
	rule := Need{Roles: []string{"owner", "admin"}, Permission: "sandboxes.write"}
	id, role, v := Decide(ctx, e.DB, a, rule)
	require.Equal(t, Permit, v)
	require.NotEmpty(t, id)
	require.Equal(t, "owner", role)
	a.Membership = id
	_, _, v = Decide(ctx, nil, a, rule)
	require.Equal(t, Retry, v)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, _, v = Decide(canceled, e.DB, a, rule)
	require.Equal(t, Retry, v)
	for _, tc := range []struct {
		need Need
		want Verdict
	}{
		{rule, Permit}, {Need{}, Retry}, {Need{Roles: rule.Roles}, Retry}, {Need{Permission: rule.Permission}, Retry},
		{Need{[]string{"owner", ""}, rule.Permission}, Retry},
		{Need{[]string{"admin"}, rule.Permission}, Revoke},
		{Need{rule.Roles, "missing.permission"}, Revoke},
	} {
		_, _, v = Decide(ctx, e.DB, a, tc.need)
		require.Equal(t, tc.want, v)
	}
	for _, user := range []string{"", "apikey:key", "user_alias"} {
		bad := a
		bad.User = user
		_, _, v = Decide(ctx, e.DB, bad, rule)
		require.Equal(t, Retry, v)
	}
	ctx = entryaccess.WithDecision(ctx, entryaccess.Decision{UserID: a.User, InstanceID: a.Instance, Known: true, Allowed: true})
	e.Exec(t, "UPDATE everstack.organization_members SET role='member' WHERE organization_id=$1 AND user_id=$2", org, e.UserID)
	_, _, v = Decide(ctx, e.DB, a, rule)
	require.Equal(t, Revoke, v)
	read := Need{[]string{"member"}, "sandboxes.read"}
	_, _, v = Decide(ctx, e.DB, a, read)
	require.Equal(t, Permit, v)
	foreign := a
	foreign.Instance = uuid.NewString()
	_, _, v = Decide(ctx, e.DB, foreign, read)
	require.NotEqual(t, Permit, v)
	e.Exec(t, "DELETE FROM everstack.organization_members WHERE organization_id=$1 AND user_id=$2", org, e.UserID)
	_, _, v = Decide(ctx, e.DB, a, read)
	require.Equal(t, Revoke, v)
	e.AddOrgMembership(t, org, "owner")
	replacement, _, v := Decide(ctx, e.DB, a, rule)
	require.NotEqual(t, id, replacement)
	require.Equal(t, Revoke, v)
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "off")
	_, _, v = Decide(ctx, e.DB, a, rule)
	require.Equal(t, Retry, v)
}
