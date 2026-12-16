package apps

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

func TestPGPushProtectedPoolAndDatabase(t *testing.T) {
	f := newPushFixture(t)
	ctx := t.Context()
	var err error
	f.Cipher, err = encryption.NewCredentialCipher("test", map[string]string{"test": strings.Repeat("x", 32)}, "", false)
	require.NoError(t, err)
	_, err = f.DB.Exec("UPDATE sandbox_instances SET instance_id=$1 WHERE id='replica'", f.tenant)
	require.NoError(t, err)
	driver := &serviceDriver{}
	f.Databases = &appservices.Manager{DB: f.DB, Cipher: f.Cipher, Driver: driver, Tenant: f.tenant, Limit: 4, StorageGiB: 1,
		Authorize: func(c context.Context, tenant string, _ appservices.Action) bool {
			return projects.Access(c, tenant).Production
		},
		CheckAccess: func(context.Context, string) (bool, error) { return true, nil }}
	f.AllowVariables = func(c context.Context, tenant string) bool { return projects.Access(c, tenant).Production }
	pg, err := f.Databases.Create(f.ctx, f.tenant, "orders", appservices.Postgres)
	require.NoError(t, err)
	driver.owners = map[string]string{pg.ID: f.tenant}
	_, err = f.DB.Exec(`UPDATE sandbox_app_services SET status='ready',volume_uid='uid-'||id WHERE tenant_id=$1 AND id=$2`, f.tenant, pg.ID)
	require.NoError(t, err)
	vm := &linkVM{guest: f.guest, links: map[string]ssh.Conn{}}
	f.Transport = vm
	stopLinks := startSupervisor(t, f.Service)
	base, err := f.GetPushSettings(f.ctx, f.tenant, f.id)
	require.NoError(t, err)
	var revision int64
	require.NoError(t, f.DB.Get(&revision, `SELECT revision FROM hosting_projects WHERE tenant_id=$1 AND id=$2`, f.tenant, base.Project))
	_, err = f.Projects.Place(f.ctx, f.tenant, base.Project, base.Environment, projects.Placement{Revision: revision, Name: "Orders", Slug: "orders", ServiceID: pg.ID})
	require.NoError(t, err)
	req := deployment()
	req.Port = 3001
	req.Source.Pool = []string{"replica"}
	req.Source.Minimum = 2
	const privateValue = "reviewed-value-kept-out-of-the-feed"
	req.Variables = &VariablePatch{Set: []VariableInput{serviceVariable(appservices.Postgres, pg.ID), variable("SIGNING", privateValue, true)}}
	_, err = f.Deploy(f.ctx, f.tenant, f.id, req)
	require.NoError(t, err)
	manual, err := f.claim(ctx)
	require.NoError(t, err)
	f.process(ctx, manual)
	require.Equal(t, manual.Key, f.status(t).Active)
	defer func() {
		for _, command := range f.guest.commands {
			require.NotContains(t, command, privateValue)
		}
	}()
	require.False(t, f.CanManageVariables(ctx, f.tenant))
	require.False(t, f.CanAccessMachine(ctx, f.tenant, "replica"))
	require.False(t, sandbox.UnrestrictedMachine(ctx, f.DB, f.id))
	require.False(t, f.Databases.Can(ctx, f.tenant, appservices.Use))
	require.ErrorIs(t, f.Projects.CheckDatabase(ctx, f.tenant, pg.ID), projects.ErrForbidden)
	review, err := f.GetPushSettings(f.ctx, f.tenant, f.id)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"DATABASE_URL", "SIGNING"}, review.Variables)
	require.Equal(t, []string{pg.ID}, review.Services)
	change := pushChange(review)
	change.OtherPort = 3000
	_, err = f.PutPushSettings(f.ctx, f.tenant, f.id, change)
	require.NoError(t, err)
	f.runtime()
	key := f.admit(t, strings.Repeat("b", 40))
	j := f.claimPush(t)
	m := *j.Config.Push
	// A real administrator context cannot substitute for missing job proof.
	tx, err := f.DB.BeginTxx(f.ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	publish := &projects.Publish{Port: 3000, Pool: []string{"replica"}}
	require.ErrorIs(t, f.Projects.CheckPushWrite(f.ctx, tx, f.tenant, f.id, m.Placement, publish, nil), projects.ErrForbidden)
	ref := appservices.Reference{Tenant: f.tenant, Label: j.Label, Version: j.Config.VariableVersion, Kind: appservices.Postgres, ID: pg.ID}
	require.ErrorIs(t, f.Databases.BindPush(f.ctx, tx, ref, f.Projects, nil), appservices.ErrForbidden)
	require.False(t, f.CanManagePushVariables(nil, f.tenant, j.Label, ref.Version))
	require.False(t, sandbox.CanAccessPushMachine(nil, f.tenant, f.id, m.Incarnation))
	require.False(t, sandbox.PushAutomationAllowed(nil, f.tenant, m.Rule, m.Revision, m.Run, pushauth.Checkout, f.id, m.Incarnation))
	require.NoError(t, tx.Rollback())
	f.process(ctx, j)
	require.Equal(t, "served", f.lastEvent(t, key).Transition)
	require.Equal(t, key, f.status(t).Active)
	pingDatabase(t, openDatabase(t, vm.link(f.id, key), appservices.Postgres))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM sandbox_app_environment_services WHERE tenant_id=$1`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM sandbox_app_environments WHERE tenant_id=$1`))
	out, err := f.GetPushSettings(f.ctx, f.tenant, f.id)
	require.NoError(t, err)
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	require.NotContains(t, string(raw), privateValue)
	require.Equal(t, review.Digest, out.Digest)
	// A disabled database cannot supply a previous service grant on another attempt.
	stopLinks()
	f.Databases.Limit = 0
	f.observe(t, strings.Repeat("e", 40))
	require.NoError(t, f.admitNextPush(ctx, f.DB, f.tenant))
	require.Empty(t, f.status(t).Pending)
	require.Equal(t, key, f.status(t).Active)
}
