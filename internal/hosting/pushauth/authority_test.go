package pushauth

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestDecisionTable(t *testing.T) {
	a := Approval{Instance: "instance", Organization: "org", User: "user", Membership: "membership"}
	valid := entryaccess.Decision{InstanceID: a.Instance, OrgID: a.Organization, PlatformUserID: a.User, UserID: a.User,
		Role: "owner", MembershipID: a.Membership, Mode: entryaccess.Enforce, Known: true, Perms: access.Set{"sandboxes.write": {}}}
	for _, tc := range []struct {
		name string
		edit func(*entryaccess.Decision)
		want Verdict
	}{
		{"owner", func(*entryaccess.Decision) {}, Permit},
		{"admin", func(d *entryaccess.Decision) { d.Role = "admin" }, Permit},
		{"demoted", func(d *entryaccess.Decision) { d.Role = "member" }, Revoke},
		{"left", func(d *entryaccess.Decision) { d.Role = ""; d.MembershipID = ""; d.Perms = nil }, Revoke},
		{"write removed", func(d *entryaccess.Decision) { d.Perms = nil }, Revoke},
		{"rejoined", func(d *entryaccess.Decision) { d.MembershipID = "another" }, Revoke},
		{"missing evidence", func(d *entryaccess.Decision) { d.MembershipID = "" }, Retry},
		{"unknown", func(d *entryaccess.Decision) { d.Known = false; d.Perms = nil }, Retry},
		{"off", func(d *entryaccess.Decision) { d.Mode = entryaccess.Off; d.Role = "" }, Retry},
		{"unavailable", func(d *entryaccess.Decision) { d.Unavailable = true; d.Role = "" }, Retry},
		{"wrong instance", func(d *entryaccess.Decision) { d.InstanceID = "other" }, Retry},
		{"wrong org", func(d *entryaccess.Decision) { d.OrgID = "other" }, Retry},
		{"wrong user", func(d *entryaccess.Decision) { d.PlatformUserID = "other" }, Retry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []entryaccess.Mode{entryaccess.Enforce, entryaccess.Shadow} {
				for _, admit := range []bool{true, false} {
					d := valid
					d.Mode, d.Allowed = mode, admit
					tc.edit(&d)
					require.Equal(t, tc.want, verdict(a, d))
				}
			}
		})
	}
}

func TestPGApprovalChecksCurrentMembership(t *testing.T) {
	e := sessionlivetest.NewPlatform(t)
	org := uuid.New()
	e.AddOrgMembership(t, org, "owner")
	a := Approval{Instance: uuid.NewString(), Organization: org.String(), User: e.UserID.String()}
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	id, role, v := Check(t.Context(), e.DB, a)
	require.Equal(t, Permit, v)
	require.NotEmpty(t, id)
	require.Equal(t, "owner", role)
	a.Membership = id
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := Release{Rule: "rule", Revision: 4, Run: "run", Placement: "placement", Label: "app", Origin: "origin", Phase: Checkout,
		Machines: map[string]string{"origin": "original", "peer": "approved"}, Services: []string{"pg"}, Version: "version", Port: 3001}
	p, v := ForRelease(ctx, e.DB, a, r)
	require.Equal(t, Permit, v)
	require.True(t, p.Matches(a.Instance, "rule", 4, "run", Checkout))
	require.False(t, p.Matches(a.Instance, "rule", 4, "other", Checkout))
	require.False(t, p.Matches(a.Instance, "rule", 5, "run", Checkout))
	require.False(t, p.Matches(a.Instance, "rule", 4, "run", Promotion))
	require.True(t, p.Publish(a.Instance, "origin", "placement", []string{"peer"}, 3001))
	require.False(t, p.Publish(a.Instance, "origin", "replacement", []string{"peer"}, 3001))
	require.False(t, p.Publish(a.Instance, "origin", "placement", []string{"peer"}, 3000))
	require.False(t, p.Publish(a.Instance, "origin", "placement", nil, 3001))
	r.Machines["peer"] = "foreign"
	r.Services[0] = "invalid"
	require.True(t, p.Machine(a.Instance, "peer", "approved"))
	require.False(t, p.Machine("other", "peer", "approved"))
	require.False(t, p.Machine(a.Instance, "peer", "foreign"))
	require.True(t, p.Database(a.Instance, "app", "version", "pg"))
	require.False(t, p.Database(a.Instance, "app", "version", "invalid"))
	require.False(t, p.Variables(a.Instance, "app", "different"))
	cancel()
	require.False(t, p.Machine(a.Instance, "peer", "approved"))
	require.False(t, p.Database(a.Instance, "app", "version", "pg"))

	t.Setenv("EVS_ACCESS_ENTRY_MODE", "shadow")
	entryaccess.WatchEnforcingOrganizations(t.Context(), e.DB)
	_, _, v = Check(t.Context(), e.DB, a)
	require.Equal(t, Permit, v)
	e.Exec(t, `DELETE FROM everstack.organization_members WHERE organization_id=$1 AND user_id=$2`, org, e.UserID)
	_, _, v = Check(t.Context(), e.DB, a)
	require.Equal(t, Revoke, v, "completed Shadow refusal")
	e.AddOrgMembership(t, org, "admin")
	newID, _, v := Check(t.Context(), e.DB, a)
	require.NotEqual(t, id, newID)
	require.Equal(t, Revoke, v)
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "off")
	_, _, v = Check(t.Context(), e.DB, a)
	require.Equal(t, Retry, v)
}
