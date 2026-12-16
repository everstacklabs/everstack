package v1

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type machineCaller struct {
	name, role         string
	production, remove bool
}

var machineCallers = []machineCaller{
	{"owner", "owner", true, true}, {"admin", "admin", true, true},
	{"member", "member", false, false}, {"viewer", "viewer", false, false},
	{"key", "", false, false}, {"no-decision", "", false, false},
	{"cli-admin", "admin", true, true}, {"cli-member", "member", false, false},
	{"no-delete", "admin", true, false},
}

func (c machineCaller) context(ctx context.Context, tenant string) context.Context {
	ctx = contextkeys.WithTenantID(ctx, tenant)
	if c.name == "key" {
		return contextkeys.WithAuthenticatedAPIKey(ctx, tenant, "key")
	}
	ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(ctx, "user"))
	ctx = contextkeys.WithUserRole(ctx, "owner")
	ctx = entryaccess.WithTarget(ctx, entryaccess.Target{OrganizationID: "org", InstanceID: tenant})
	if c.name == "no-decision" {
		return ctx
	}
	if c.name == "cli-admin" || c.name == "cli-member" {
		ctx = deviceauth.WithVerifiedLogin(ctx, deviceauth.Login{OrganizationID: "org", InstanceID: tenant, UserID: "user", IssuedAt: time.Now().Add(-time.Minute), ExpiresAt: time.Now().Add(time.Hour)})
	}
	perms := access.Set{"sandboxes.read": {}}
	if c.role != "viewer" {
		perms["sandboxes.write"] = struct{}{}
	}
	if c.name != "no-delete" && c.role != "viewer" {
		perms["sandboxes.delete"] = struct{}{}
	}
	return entryaccess.WithDecision(ctx, entryaccess.Decision{UserID: "user", OrgID: "org", InstanceID: tenant, Known: true, Allowed: true, Mode: entryaccess.Enforce, Role: c.role, Perms: perms})
}

type machineTarget struct {
	id, agent, trooper string
	number             int
}

func productionRPCFixture(t *testing.T) (*Server, string, []machineTarget) {
	t.Helper()
	db := migratedpg.New(t, "machine_rpc")
	owner := uuid.NewString()
	store := &projects.Store{Instances: projects.Instances{owner: {}}, DB: db}
	mgr := &sandbox.SandboxManager{}
	mgr.SetProductionPolicy(store)
	// After admission the separate private-machine gate blocks guest access.
	// No controller, CQRS bus or guest backend runs in this transport test.
	mgr.SetReleaseAccess(func(context.Context, string) bool { return false })
	s := CreateServer()
	s.SetSandboxManager(mgr)
	s.SetSandboxApps(&apps.Service{DB: db, Projects: store})
	live := map[string]*sandbox.Instance{}
	targets := []machineTarget{{"main", uuid.NewString(), uuid.NewString(), 1}, {"peer", uuid.NewString(), uuid.NewString(), 2}}
	for _, m := range targets {
		live[m.id] = &sandbox.Instance{ID: m.id, Name: "alias-" + m.id, InstanceID: owner, Config: sandbox.InstanceConfig{TenantID: owner, SessionID: "sid-" + m.id}, LifecycleState: sandbox.LifecycleRunning, Status: sandbox.StatusRunning}
		_, err := db.Exec(`INSERT INTO sandbox_instances(id,tenant_id,instance_id,session_id,backend,image,lifecycle_state,workspace_incarnation)
            VALUES($1::text,$2::text,$2::text,'sid-'||$1::text,'firecracker','test','running','inc-'||$1)`, m.id, owner)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO agent_definitions(tenant_id,id,sandbox_id,name,model) VALUES($1,$2,$3::text,$3::text,'test')`, owner, m.agent, m.id)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO troopers(tenant_id,id,sandbox_id,name,model) VALUES($1,$2,$3::text,$3::text,'test')`, owner, m.trooper, m.id)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO sandbox_crons(id,tenant_id,sandbox_id,session_id,name,schedule,command)
            VALUES($1,$2,$3::text,'sid-'||$3::text,$3::text,'* * * * *','true')`, m.number, owner, m.id)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO sandbox_webhooks(id,tenant_id,sandbox_id,session_id,name,path,secret,command)
            VALUES($1,$2,$3::text,'sid-'||$3::text,$3::text,$3::text,'test','true')`, m.number, owner, m.id)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO user_ssh_keys(tenant_id,user_id,name,public_key,fingerprint,key_type) VALUES($1,'other-user',$2::text,'test',$2::text,'ed25519')`, owner, m.id)
		require.NoError(t, err)
	}
	mgr.SeedLiveInstancesForTest(live)
	p, err := store.Create(t.Context(), owner, "user", "site", "Site")
	require.NoError(t, err)
	confirmFixturePlacement(t, store, owner, p)
	pgscratch.MustExec(t, db, `
INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision,active_release)
 SELECT id,tenant_id,workspace_incarnation,workspace_run_id,'app-'||md5(id),3000,'/',true,true,1,'active' FROM sandbox_instances WHERE id='main';
INSERT INTO sandbox_app_releases(id,app_label,spec,state)
 SELECT 'active',label,'{}','live' FROM sandbox_apps;
INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,run_id,position,wanted)
 SELECT id,'active',workspace_incarnation,workspace_run_id,row_number() OVER(ORDER BY id)-1,true FROM sandbox_instances;
INSERT INTO sandbox_checkpoints(id,tenant_id,instance_id,source_sandbox_id,source_incarnation,source_run_id,manifest,source_config,expires_at)
 SELECT 'cp-'||id,tenant_id,instance_id,id,workspace_incarnation,workspace_run_id,'{}','{}',now()+interval '1 day' FROM sandbox_instances;
INSERT INTO sandbox_coding_projects(id,tenant_id,name,head)
 SELECT 'project-'||id,tenant_id,id,1 FROM sandbox_instances;
INSERT INTO sandbox_coding_versions(tenant_id,project_id,version,digest,runner,test_path,files,request_id,fingerprint)
 SELECT tenant_id,id,1,'digest','python','test.py','[]',id,'fp' FROM sandbox_coding_projects;
INSERT INTO sandbox_coding_tasks(tenant_id,project_id,id,base_version,request_id,fingerprint,status,model,lease_until,transcript)
 SELECT tenant_id,id,'task-'||name,1,'start-'||name,'fp','running','test',now()+interval '1 minute',
 jsonb_build_object('Attempts',jsonb_build_array(jsonb_build_object('SandboxID',name))) FROM sandbox_coding_projects;`)
	return s, owner, targets
}

func confirmFixturePlacement(t *testing.T, store *projects.Store, tenant string, p projects.Project) {
	t.Helper()
	in := projects.Placement{Revision: p.Revision, Slug: "web", Name: "Web", SandboxID: "main"}
	_, err := store.Place(t.Context(), tenant, p.ID, p.ProductionID, in)
	var review *projects.AutomationConflict
	require.ErrorAs(t, err, &review)
	in.AutomationFingerprint = review.Fingerprint
	_, err = store.Place(t.Context(), tenant, p.ID, p.ProductionID, in)
	require.NoError(t, err)
}
