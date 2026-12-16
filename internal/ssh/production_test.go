package ssh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

func productionSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(key)
	require.NoError(t, err)
	return signer
}

type productionShellBackend struct {
	sandbox.Backend
	shells chan *fakeShell
}

func (*productionShellBackend) Name() string                                      { return "local" }
func (*productionShellBackend) List(context.Context) ([]*sandbox.Instance, error) { return nil, nil }
func (b *productionShellBackend) Shell(context.Context, string, []string) (*sandbox.ShellSession, error) {
	sh := newFakeShell()
	b.shells <- sh
	return &sandbox.ShellSession{Conn: sh}, nil
}

func productionSSHFixture(t *testing.T, interval time.Duration) (*Proxy, *projects.Store, func(string) (string, ssh.Signer), <-chan *fakeShell) {
	t.Helper()
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	db := migratedpg.New(t, "ssh_production")
	policy := pgscratch.New(t, "ssh_platform")
	pgscratch.MustExec(t, policy, `CREATE SCHEMA everstack;
CREATE TABLE everstack.organizations(id uuid PRIMARY KEY,slug text);
CREATE TABLE everstack.tenant_config(instance_id text,organization_id uuid,status text);
CREATE TABLE everstack.organization_members(user_id uuid,organization_id uuid,role text);
INSERT INTO everstack.organizations VALUES(gen_random_uuid(),'shop');
INSERT INTO everstack.tenant_config SELECT 'instance',id,'active' FROM everstack.organizations;`)
	// Entry checks resolve local identity in everstack.users even when
	// the migration runner created gateway tables in public.
	pgscratch.MustExec(t, db, `CREATE TABLE IF NOT EXISTS everstack.users (LIKE users)`, `
INSERT INTO sandbox_instances(id,tenant_id,session_id,backend,image,lifecycle_state,workspace_incarnation)
 SELECT id,'instance','sid-'||id,'firecracker','test','running','inc-'||id FROM unnest(ARRAY['main','peer','dev']) id;
UPDATE sandbox_instances SET short_code='code-'||id, instance_id='instance',
 config=jsonb_build_object('tenant_id','instance','session_id',session_id);
INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision,active_release)
 SELECT id,tenant_id,workspace_incarnation,workspace_run_id,'app-'||md5(id),3000,'/',true,true,1,'active' FROM sandbox_instances WHERE id='main';
INSERT INTO sandbox_app_releases(id,app_label,spec,state) SELECT 'active',label,'{}','live' FROM sandbox_apps;
INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,run_id,position,wanted)
 SELECT id,'active',workspace_incarnation,workspace_run_id,row_number() OVER(ORDER BY id)-1,true FROM sandbox_instances WHERE id<>'dev';`)
	keys := NewKeyStore(db)
	backend := &productionShellBackend{shells: make(chan *fakeShell, 8)}
	mgr := sandbox.NewManager(backend, sandbox.DefaultGlobalSandboxConfig())
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	mgr.SetDBForTest(db)
	store := &projects.Store{Instances: projects.Instances{"instance": {}}, DB: db}
	mgr.SetProductionPolicy(store)
	instances := map[string]*sandbox.Instance{}
	for _, id := range []string{"main", "peer", "dev"} {
		instances[id] = runningSSHInstance(id, "instance", "name-"+id, "code-"+id)
		instances[id].InstanceID = "instance"
	}
	mgr.SeedLiveInstancesForTest(instances)
	p := NewProxy(ProxyConfig{ProductionRecheckInterval: interval, ListenAddr: "127.0.0.1:0", HostKeySigner: productionSigner(t), SandboxManager: mgr, KeyStore: keys, AuthorizationDB: policy})
	require.NoError(t, p.Start())
	t.Cleanup(p.Stop)
	credential := func(role string) (string, ssh.Signer) {
		t.Helper()
		user := uuid.NewString()
		if role == "key" {
			user = "apikey:cli"
		} else {
			_, err := policy.Exec(`INSERT INTO everstack.organization_members SELECT $1,id,$2 FROM everstack.organizations`, user, role)
			require.NoError(t, err)
		}
		signer := productionSigner(t)
		_, err := keys.AddKey(t.Context(), user, "instance", role, string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
		require.NoError(t, err)
		for id := range instances {
			require.NoError(t, keys.GrantAccess(t.Context(), id, user, "instance", user))
		}
		return user, signer
	}
	return p, store, credential, backend.shells
}

func TestProductionSSH(t *testing.T) {
	p, store, credential, _ := productionSSHFixture(t, 0)
	db, mgr, keys := store.DB, p.config.SandboxManager, p.config.KeyStore
	_, member := credential("member")
	client, err := ssh.Dial("tcp", p.listener.Addr().String(), &ssh.ClientConfig{User: "name-peer", Auth: []ssh.AuthMethod{ssh.PublicKeys(member)}, HostKeyCallback: ssh.FixedHostKey(p.config.HostKeySigner.PublicKey()), Timeout: 5 * time.Second})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	session, err := client.NewSession()
	require.NoError(t, err)
	defer session.Close()
	project, err := store.Create(t.Context(), "instance", "user", "hosting", "Hosting")
	require.NoError(t, err)
	_, err = store.Place(t.Context(), "instance", project.ID, project.ProductionID, projects.Placement{Revision: project.Revision, Slug: "app", Name: "App", SandboxID: "main"})
	require.NoError(t, err)
	require.Error(t, session.Shell())
	_, err = client.NewSession()
	var denied *ssh.OpenChannelError
	require.ErrorAs(t, err, &denied)
	require.Equal(t, ssh.Prohibited, denied.Reason)
	for _, role := range []string{"owner", "admin", "member", "viewer", "key"} {
		t.Run(role, func(t *testing.T) {
			user, signer := credential(role)
			for _, id := range []string{"main", "peer", "dev"} {
				allowed := role == "owner" || role == "admin" || (id == "dev" && role != "viewer")
				scope := SandboxSSHTokenScope{TenantID: "instance", InstanceID: "instance", SandboxID: id}
				_, token, err := keys.CreateSandboxSSHToken(t.Context(), scope, user, 5)
				require.NoError(t, err)
				for _, address := range []string{id, "name-" + id, "code-" + id} {
					meta := fakeConnMeta{user: address}
					perms, err := p.publicKeyCallback(meta, signer.PublicKey())
					require.Equalf(t, allowed, err == nil && perms != nil && perms.Extensions["sandbox_id"] == id, "key %s: %v", address, err)
					perms, err = p.tokenPermissions(t.Context(), meta, token, address)
					require.Equalf(t, allowed, err == nil && perms != nil && perms.Extensions["sandbox_id"] == id, "token %s: %v", address, err)
				}
			}
		})
	}
	pgscratch.MustExec(t, db, `ALTER TABLE hosting_placements RENAME TO unavailable_placements`)
	_, err = p.publicKeyCallback(fakeConnMeta{user: "main"}, member.PublicKey())
	require.EqualError(t, err, "auth failed")
	mgr.SetProductionPolicy(nil)
	_, err = p.publicKeyCallback(fakeConnMeta{user: "main"}, member.PublicKey())
	require.NoError(t, err)
}

func TestOpenProductionSSH(t *testing.T) {
	p, store, credential, shells := productionSSHFixture(t, 40*time.Millisecond)
	dial := func(auth ssh.AuthMethod) *ssh.Client {
		t.Helper()
		client, err := ssh.Dial("tcp", p.listener.Addr().String(), &ssh.ClientConfig{User: "name-peer", Auth: []ssh.AuthMethod{auth}, HostKeyCallback: ssh.FixedHostKey(p.config.HostKeySigner.PublicKey()), Timeout: 5 * time.Second})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })
		return client
	}
	shell := func(client *ssh.Client) *fakeShell {
		t.Helper()
		session, err := client.NewSession()
		require.NoError(t, err)
		input, err := session.StdinPipe()
		require.NoError(t, err)
		t.Cleanup(func() { _ = input.Close() })
		require.NoError(t, session.Shell())
		return <-shells
	}
	uid, member := credential("member")
	_, owner := credential("owner")
	client := dial(ssh.PublicKeys(member))
	_, _, err := client.OpenChannel("direct-tcpip", nil)
	require.Error(t, err)
	first, second := shell(client), shell(client)
	allowed := shell(dial(ssh.PublicKeys(owner)))
	scope := SandboxSSHTokenScope{TenantID: "instance", InstanceID: "instance", SandboxID: "peer"}
	_, token, err := p.config.KeyStore.CreateSandboxSSHToken(t.Context(), scope, uid, 5)
	require.NoError(t, err)
	idle := dial(ssh.KeyboardInteractive(func(string, string, []string, []bool) ([]string, error) { return []string{token}, nil }))
	done := make(chan struct{})
	go func() { _ = idle.Wait(); close(done) }()
	require.False(t, first.closed.Load())
	require.False(t, second.closed.Load())
	require.False(t, allowed.closed.Load())
	project, err := store.Create(t.Context(), "instance", "user", "protected", "Protected")
	require.NoError(t, err)
	_, err = store.Place(t.Context(), "instance", project.ID, project.ProductionID, projects.Placement{Revision: 1, Name: "Web", Slug: "web", SandboxID: "main"})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return first.closed.Load() && second.closed.Load() }, 2*time.Second, 10*time.Millisecond, "both open SSH channels must end")
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("idle token connection remained open")
	}
	require.False(t, allowed.closed.Load())
	pgscratch.MustExec(t, store.DB, `ALTER TABLE hosting_placements RENAME TO unavailable_placements`)
	require.Eventually(t, allowed.closed.Load, 2*time.Second, 10*time.Millisecond)
}

func TestProductionSSHShadowPolicyOutage(t *testing.T) {
	p, store, credential, _ := productionSSHFixture(t, 40*time.Millisecond)
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "shadow")
	user, _ := credential("owner")
	project, err := store.Create(t.Context(), "instance", "user", "protected", "Protected")
	require.NoError(t, err)
	_, err = store.Place(t.Context(), "instance", project.ID, project.ProductionID, projects.Placement{Revision: 1, Name: "Web", Slug: "web", SandboxID: "main"})
	require.NoError(t, err)
	pgscratch.MustExec(t, p.config.AuthorizationDB, `ALTER TABLE everstack.organization_members RENAME COLUMN role TO unavailable`)
	ext := map[string]string{"user_id": user, "instance_id": "instance", "sandbox_id": "peer"}
	require.ErrorIs(t, p.checkChannel(t.Context(), ext), sandbox.ErrProductionUnavailable)
}
