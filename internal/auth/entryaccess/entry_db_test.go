package entryaccess

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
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

// The per-organization mode against the real schema: the migration's column
// and CHECK, the instance-to-organization lookup, and a database that does
// not have the column yet. EVS_SESSION_TEST_DSN absent means a clean skip.
func TestPlatformOrganizationEnforcementColumn(t *testing.T) {
	e := sessionlivetest.NewPlatform(t)
	org, ws, instance := uuid.New(), uuid.New(), uuid.New()
	e.AddOrgMembership(t, org, "member")
	e.Exec(t, `INSERT INTO everstack.workspaces(id,organization_id,slug,name,gateway_url) VALUES($1,$2,'workspace','Workspace','https://instance.test')`, ws, org)
	e.Exec(t, `INSERT INTO everstack.tenant_config(instance_id,organization_id,workspace_id,slug,org_slug,schema_name,gateway_url) VALUES($1,$2,$3,'instance','org',$4,'https://instance.test')`, instance, org, ws, "tenant_"+instance.String()[:8])
	byOrg := Target{OrganizationID: org.String(), InstanceID: instance.String()}
	byInstance := Target{InstanceID: instance.String()}
	read := func(target Target) Mode {
		t.Helper()
		got, mode, err := loadOrgMode(context.Background(), e.DB, target)
		if err != nil || got != org.String() {
			t.Fatalf("org=%q err=%v", got, err)
		}
		return mode
	}
	// Existing rows are null: inherit.
	if read(byOrg) != "" || read(byInstance) != "" {
		t.Fatal("a fresh organization does not inherit")
	}
	for _, value := range []string{"shadow", "enforce"} {
		e.Exec(t, `UPDATE everstack.organizations SET access_enforcement=$2 WHERE id=$1`, org, value)
		if read(byOrg) != Mode(value) || read(byInstance) != Mode(value) {
			t.Fatalf("stored %q not read back", value)
		}
	}
	// Only the two settings (or null) can be stored; "off" is not one.
	for _, value := range []string{"off", "Enforce", ""} {
		if _, err := e.DB.Exec(`UPDATE everstack.organizations SET access_enforcement=$2 WHERE id=$1`, org, value); err == nil {
			t.Fatalf("CHECK accepted %q", value)
		}
	}
	// An instance of another organization never reads this one's setting.
	other, otherInstance := uuid.New(), uuid.New()
	e.Exec(t, `INSERT INTO everstack.organizations(id,slug,name) VALUES($1,$2,'Other')`, other, "other-"+other.String())
	if got, mode, err := loadOrgMode(context.Background(), e.DB, Target{InstanceID: otherInstance.String()}); err != nil || got != "" || mode != "" {
		t.Fatalf("unknown instance read org=%q mode=%q err=%v", got, mode, err)
	}
	if _, mode, err := loadOrgMode(context.Background(), e.DB, Target{OrganizationID: other.String()}); err != nil || mode != "" {
		t.Fatalf("other organization mode=%q err=%v", mode, err)
	}
	// End to end: the enforcing organization's excluded member is refused
	// under the default shadow floor, by a blocking read.
	e.Exec(t, `INSERT INTO everstack.org_access_exclusions(organization_id,user_id) VALUES($1,$2)`, org, e.UserID)
	c := newChecker()
	c.warn = func(string, ...any) {}
	d := c.evaluate(context.Background(), e.DB, e.UserID.String(), byInstance, "test", Shadow, false, nil, false).decision(e.UserID.String())
	if d.Allowed || !d.Enforcing() || !d.Known || d.Unavailable || d.OrgID != org.String() || d.WorkspaceID != ws.String() {
		t.Fatalf("enforcing organization: %+v", d)
	}
	// A gateway rolled before the migration: no column, so inherit, with no
	// error and no refusal.
	e.Exec(t, `ALTER TABLE everstack.organizations DROP CONSTRAINT organizations_access_enforcement_check`)
	e.Exec(t, `ALTER TABLE everstack.organizations DROP COLUMN access_enforcement`)
	if read(byOrg) != "" || read(byInstance) != "" {
		t.Fatal("a missing column does not inherit")
	}
	c = newChecker()
	c.warn = func(string, ...any) {}
	c.note = func(message string, fields ...any) {
		t.Errorf("missing column reported as a failure: %s %v", message, fields)
	}
	d = c.evaluate(context.Background(), e.DB, e.UserID.String(), byInstance, "test", Shadow, false, nil, false).decision(e.UserID.String())
	joinLoads(c)
	if !d.Allowed || d.Enforcing() || d.Unavailable {
		t.Fatalf("missing column changed the response: %+v", d)
	}
}

// The enforcing list against the real schema: nobody listed by default, an
// enforcing organization listed with its instances, another organization's
// instance not listed, and a database without the column. It then closes the
// cold window end to end: with the per-organization read broken, the listed
// organization's excluded member is still refused under the shadow floor.
// EVS_SESSION_TEST_DSN absent means a clean skip.
func TestPlatformEnforcingOrganizationsList(t *testing.T) {
	e := sessionlivetest.NewPlatform(t)
	org, ws, instance, second := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	e.AddOrgMembership(t, org, "member")
	e.Exec(t, `INSERT INTO everstack.workspaces(id,organization_id,slug,name,gateway_url) VALUES($1,$2,'workspace','Workspace','https://instance.test')`, ws, org)
	for _, id := range []uuid.UUID{instance, second} {
		e.Exec(t, `INSERT INTO everstack.tenant_config(instance_id,organization_id,workspace_id,slug,org_slug,schema_name,gateway_url) VALUES($1,$2,$3,$4,'org',$5,'https://instance.test')`, id, org, ws, "instance-"+id.String()[:8], "tenant_"+id.String()[:8])
	}
	quiet, quietWS, quietInstance := uuid.New(), uuid.New(), uuid.New()
	e.Exec(t, `INSERT INTO everstack.organizations(id,slug,name,access_enforcement) VALUES($1,$2,'Quiet','shadow')`, quiet, "quiet-"+quiet.String())
	e.Exec(t, `INSERT INTO everstack.workspaces(id,organization_id,slug,name,gateway_url) VALUES($1,$2,'workspace','Workspace','https://quiet.test')`, quietWS, quiet)
	e.Exec(t, `INSERT INTO everstack.tenant_config(instance_id,organization_id,workspace_id,slug,org_slug,schema_name,gateway_url) VALUES($1,$2,$3,'quiet','quiet',$4,'https://quiet.test')`, quietInstance, quiet, quietWS, "tenant_"+quietInstance.String()[:8])

	read := func() enforcingSet {
		t.Helper()
		set, err := loadEnforcingOrganizations(context.Background(), e.DB)
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	// Other tests share this database, so only this test's rows are checked.
	if set := read(); len(set.instances) != 0 && (set.instances[instance.String()] != "" || set.instances[quietInstance.String()] != "") {
		t.Fatalf("nothing enforces yet: %+v", set)
	}
	if _, listed := read().organizations[org.String()]; listed {
		t.Fatal("a null setting is listed")
	}
	e.Exec(t, `UPDATE everstack.organizations SET access_enforcement='enforce' WHERE id=$1`, org)
	set := read()
	if _, listed := set.organizations[org.String()]; !listed || set.instances[instance.String()] != org.String() || set.instances[second.String()] != org.String() {
		t.Fatalf("enforcing organization not listed with its instances: %+v", set)
	}
	if _, listed := set.organizations[quiet.String()]; listed || set.instances[quietInstance.String()] != "" {
		t.Fatalf("a shadow organization is listed: %+v", set)
	}

	// The per-organization read is broken and nothing is cached: the cold
	// window. The list alone enforces, by instance id.
	e.Exec(t, `INSERT INTO everstack.org_access_exclusions(organization_id,user_id) VALUES($1,$2)`, org, e.UserID)
	c := newChecker()
	c.warn = func(string, ...any) {}
	c.note = func(string, ...any) {}
	c.loadMode = func(context.Context, *sqlx.DB, Target) (string, Mode, error) {
		t.Error("a listed organization cost a per-organization read")
		return "", "", errors.New("connection refused")
	}
	if err := c.refreshEnforcing(context.Background(), e.DB); err != nil {
		t.Fatal(err)
	}
	d := c.evaluate(context.Background(), e.DB, e.UserID.String(), Target{InstanceID: instance.String()}, "test", Shadow, false, nil, false).decision(e.UserID.String())
	if d.Allowed || !d.Enforcing() || !d.Known || d.Unavailable || d.OrgID != org.String() || d.WorkspaceID != ws.String() {
		t.Fatalf("listed organization: %+v", d)
	}

	// A gateway rolled before the migration: no column. That is an empty
	// list, loaded, with nothing reported.
	e.Exec(t, `ALTER TABLE everstack.organizations DROP CONSTRAINT organizations_access_enforcement_check`)
	e.Exec(t, `ALTER TABLE everstack.organizations DROP COLUMN access_enforcement`)
	if set := read(); len(set.organizations) != 0 || len(set.instances) != 0 {
		t.Fatalf("missing column: %+v", set)
	}
	c = newChecker()
	c.note = func(message string, fields ...any) { t.Errorf("missing column reported: %s %v", message, fields) }
	c.alarm = func(message string, fields ...any) { t.Errorf("missing column reported: %s %v", message, fields) }
	if err := c.refreshEnforcing(context.Background(), e.DB); err != nil {
		t.Fatal(err)
	}
	if state := c.enforcingFor(e.DB); state == nil || !state.loaded || c.anyEnforcing() {
		t.Fatalf("state after a missing column = %+v", state)
	}
}
