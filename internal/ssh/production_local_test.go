package ssh

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
)

func TestLocalProductionSSH(t *testing.T) {
	t.Setenv("EVS_PLATFORM_DSN", "")
	p, store, credential, _ := productionSSHFixture(t, 40*time.Millisecond)
	user, signer := credential("owner")
	db := store.DB
	pgscratch.MustExec(t, db, `CREATE TABLE IF NOT EXISTS everstack.organizations(id uuid PRIMARY KEY,slug text);
 CREATE TABLE IF NOT EXISTS everstack.tenant_config(instance_id text,organization_id uuid,status text);
 CREATE TABLE IF NOT EXISTS everstack.organization_members(user_id uuid,organization_id uuid,role text);
 INSERT INTO everstack.organizations(id,slug) VALUES(gen_random_uuid(),'local');
 INSERT INTO everstack.tenant_config(instance_id,organization_id,status) SELECT 'instance',id,'active' FROM everstack.organizations WHERE slug='local'`)
	_, err := db.Exec(`INSERT INTO everstack.organization_members(user_id,organization_id,role) SELECT $1,id,'owner' FROM everstack.organizations WHERE slug='local'`, user)
	require.NoError(t, err)
	project, err := store.Create(t.Context(), "instance", user, "local", "Local")
	require.NoError(t, err)
	_, err = store.Place(t.Context(), "instance", project.ID, project.ProductionID, projects.Placement{Revision: 1, Slug: "site", Name: "Site", SandboxID: "main"})
	require.NoError(t, err)
	cfg := p.config
	cfg.AuthorizationDB = nil
	local := NewProxy(cfg)
	require.NoError(t, local.Start())
	t.Cleanup(local.Stop)
	dial := func(target string) (*ssh.Client, error) {
		return ssh.Dial("tcp", local.listener.Addr().String(), &ssh.ClientConfig{User: target, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: ssh.FixedHostKey(cfg.HostKeySigner.PublicKey()), Timeout: 5 * time.Second})
	}
	client, err := dial("peer")
	require.NoError(t, err)
	defer client.Close()
	session, err := client.NewSession()
	require.NoError(t, err)
	defer session.Close()
	_, err = db.Exec(`UPDATE everstack.organization_members SET role='member' WHERE user_id=$1`, user)
	require.NoError(t, err)
	done := make(chan struct{})
	go func() { _ = client.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("local SSH client stayed authorized after demotion")
	}
	denied, err := dial("main")
	if denied != nil {
		denied.Close()
	}
	require.Error(t, err)
	dev, err := dial("dev")
	require.NoError(t, err)
	dev.Close()
}
