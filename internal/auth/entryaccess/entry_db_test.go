package entryaccess

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/google/uuid"
)

// Uses the existing isolated platform fixture, never a developer or production
// database. EVS_SESSION_TEST_DSN absent means a clean skip.
func TestPlatformEntryBindingsAndCompositeWorkspaceJoin(t *testing.T) {
	e := sessionlivetest.NewPlatform(t)
	org, other, ws, foreignWS, instance := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	e.AddOrgMembership(t, org, "member")
	e.Exec(t, `INSERT INTO everstack.organizations(id,slug,name) VALUES($1,$2,'Other')`, other, "other-"+other.String())
	for _, row := range []struct{ org, ws uuid.UUID }{{org, ws}, {other, foreignWS}} {
		e.Exec(t, `INSERT INTO everstack.workspaces(id,organization_id,slug,name,gateway_url) VALUES($1,$2,'workspace','Workspace','https://instance.test')`, row.ws, row.org)
	}
	e.Exec(t, `INSERT INTO everstack.tenant_config(instance_id,organization_id,workspace_id,slug,org_slug,schema_name,gateway_url) VALUES($1,$2,$3,'instance','org',$4,'https://instance.test')`, instance, org, ws, "tenant_"+instance.String()[:8])
	target := Target{OrganizationID: org.String(), InstanceID: instance.String()}
	read := func() result {
		t.Helper()
		s, err := loadSnapshot(context.Background(), e.DB, target, e.UserID.String())
		if err != nil {
			t.Fatal(err)
		}
		return decide(e.UserID.String(), s)
	}
	if got := read(); !got.allowed {
		t.Fatalf("default binding denied %+v", got)
	}
	e.Exec(t, `INSERT INTO everstack.org_access_exclusions(organization_id,user_id) VALUES($1,$2)`, org, e.UserID)
	if got := read(); got.allowed {
		t.Fatal("excluded default member admitted")
	}
	role := uuid.New()
	e.Exec(t, `INSERT INTO everstack.org_roles(id,organization_id,name,permissions) VALUES($1,$2,'Analyst',ARRAY['agents.read','unknown.read'])`, role, org)
	e.Exec(t, `INSERT INTO everstack.org_access_bindings(organization_id,user_id,role_id,workspace_id) VALUES($1,$2,$3,$4)`, org, e.UserID, role, ws)
	if got := read(); !got.allowed {
		t.Fatal("explicit custom grant denied")
	}
	// tenant_config has no composite workspace FK. A mismatched persisted row
	// must not let a default grant use another organization's workspace.
	e.Exec(t, `UPDATE everstack.tenant_config SET workspace_id=$2 WHERE instance_id=$1`, instance, foreignWS)
	if got := read(); got.allowed || got.reason != "workspace_missing" {
		t.Fatalf("foreign workspace admitted %+v", got)
	}
	for _, role := range []string{"owner", "admin"} {
		e.Exec(t, `UPDATE everstack.organization_members SET role=$3 WHERE organization_id=$1 AND user_id=$2`, org, e.UserID, role)
		if got := read(); !got.allowed {
			t.Fatalf("%s restricted", role)
		}
	}
	// Membership in org X (even as owner) is never membership in org Y.
	target.OrganizationID = other.String()
	if got := read(); got.allowed || got.reason != "not_org_member" {
		t.Fatalf("cross-tenant owner admitted %+v", got)
	}
}
