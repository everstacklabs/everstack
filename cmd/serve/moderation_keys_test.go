package serve

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/lib/tenantlive"
)

// Real Postgres on both sides: the platform database with the cloud
// migrations (EVS_SESSION_TEST_DSN) and a scratch gateway database
// (EVS_TEST_PG_DSN) with api_keys and user_ssh_keys in three schemas: the
// current one, an old per-instance schema, and one frozen before org_id and
// instance_id existed.
func TestPGModerationSweepAndSnapshot(t *testing.T) {
	platform := sessionlivetest.NewPlatform(t)
	gateway := pgscratch.New(t, "moderation_keys")
	ctx := context.Background()

	banned, other := uuid.NewString(), uuid.NewString()
	bannedExternal := "identity:better-auth:Ba-Banned"
	org, liveOrg := uuid.NewString(), uuid.NewString()
	inst1, inst2, liveInst := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec := func(q string, args ...any) { t.Helper(); platform.Exec(t, q, args...) }

	exec(`INSERT INTO everstack.users (id, external_id, email) VALUES ($1, $2, 'Banned@Corp.example'), ($3, 'ext-other', 'other@corp.example')`,
		banned, bannedExternal, other)
	// Identity users of the banned person: the one the account was created
	// for (mixed case id), one linked, one holding the address.
	exec(`INSERT INTO identity."user" (id, name, email, "emailVerified") VALUES
	        ('Ba-Banned', 'P', 'old-address@corp.example', true),
	        ('ba-linked', 'P', 'linked@corp.example', true),
	        ('ba-by-email', 'P', 'banned@corp.example', true),
	        ('ba-address-only', 'P', 'address-only@corp.example', true),
	        ('ba-other', 'P', 'other@corp.example', true)`)
	exec(`INSERT INTO everstack.identity_links (user_id, provider, provider_subject, email_at_link) VALUES ($1, 'better-auth', 'ba-linked', 'linked@corp.example')`, banned)
	exec(`INSERT INTO everstack.user_bans (user_id, email_lower, reason, created_by) VALUES
	        ($1, 'banned@corp.example', 'abuse', 'staff@example.org'),
	        (NULL, 'address-only@corp.example', 'abuse', 'staff@example.org')`, banned)
	// A lifted ban covers nobody.
	exec(`INSERT INTO everstack.user_bans (user_id, email_lower, reason, created_by, lifted_at, lifted_by)
	      VALUES ($1, 'other@corp.example', 'old', 'staff@example.org', now(), 'staff@example.org')`, other)
	for _, o := range []string{org, liveOrg} {
		exec(`INSERT INTO everstack.organizations (id, slug, name) VALUES ($1, $2, 'o')`, o, "o-"+o[:8])
	}
	for _, i := range []struct{ id, org string }{{inst1, org}, {inst2, org}, {liveInst, liveOrg}} {
		ws := uuid.NewString()
		exec(`INSERT INTO everstack.workspaces (id, organization_id, slug, name, gateway_url) VALUES ($1, $2, $3, 'ws', 'https://x')`, ws, i.org, "ws-"+ws[:8])
		exec(`INSERT INTO everstack.managed_instances (id, workspace_id, organization_id, slug, gateway_url, version) VALUES ($1, $2, $3, $4, 'https://x', 't')`,
			i.id, ws, i.org, "i-"+i.id[:8])
	}
	exec(`INSERT INTO everstack.organization_suspensions (organization_id, reason, created_by) VALUES ($1, 'abuse', 'staff@example.org')`, org)

	keyTable := func(schema string, withTenantColumns bool) string {
		cols := `id TEXT PRIMARY KEY, hash TEXT NOT NULL DEFAULT '', user_id TEXT,
		         revoked BOOLEAN NOT NULL DEFAULT FALSE, revoked_at TIMESTAMPTZ, updated_at TIMESTAMPTZ`
		if withTenantColumns {
			cols += `, org_id TEXT, instance_id TEXT`
		}
		return `CREATE TABLE ` + schema + `.api_keys (` + cols + `)`
	}
	pgscratch.MustExec(t, gateway,
		`CREATE SCHEMA t_old`, `CREATE SCHEMA t_frozen`,
		keyTable("public", true), keyTable("t_old", true), keyTable("t_frozen", false),
		`CREATE TABLE public.user_ssh_keys (id BIGSERIAL PRIMARY KEY, user_id VARCHAR(255) NOT NULL, tenant_id VARCHAR(255) NOT NULL)`,
		`INSERT INTO public.api_keys (id, user_id, org_id, instance_id) VALUES
		   ('k-user', '`+banned+`', '`+liveInst+`', NULL),
		   ('k-external', '`+bannedExternal+`', '`+liveInst+`', NULL),
		   ('k-identity', 'Ba-Banned', NULL, NULL),
		   ('k-linked', 'ba-linked', NULL, NULL),
		   ('k-address-only', 'ba-address-only', NULL, NULL),
		   ('k-other', '`+other+`', '`+liveInst+`', NULL),
		   ('k-blank', '', '`+liveInst+`', NULL),
		   ('k-null', NULL, '`+liveInst+`', ''),
		   ('k-org-inst', NULL, NULL, '`+inst1+`'),
		   ('k-org-slot', NULL, '`+inst2+`', NULL),
		   ('k-org', NULL, '`+org+`', NULL),
		   ('k-live', '`+other+`', NULL, '`+liveInst+`')`,
		`INSERT INTO t_old.api_keys (id, user_id, org_id) VALUES ('k-old-user', '`+banned+`', NULL), ('k-old-org', NULL, '`+org+`')`,
		`INSERT INTO t_frozen.api_keys (id, user_id) VALUES ('k-frozen-user', '`+banned+`'), ('k-frozen-other', '`+other+`')`,
		`INSERT INTO public.user_ssh_keys (user_id, tenant_id) VALUES
		   ('`+banned+`', '`+liveInst+`'), ('ba-linked', '`+liveInst+`'),
		   ('`+other+`', '`+inst1+`'), ('`+other+`', '`+liveInst+`'), ('', '`+liveInst+`')`,
	)

	res, err := revokeModeratedKeys(ctx, platform.DB, gateway)
	if err != nil {
		t.Fatal(err)
	}
	revoked := func() []string {
		var ids []string
		if err := gateway.Select(&ids, `
			SELECT id FROM public.api_keys WHERE revoked AND revoked_at IS NOT NULL
			UNION ALL SELECT id FROM t_old.api_keys WHERE revoked AND revoked_at IS NOT NULL
			UNION ALL SELECT id FROM t_frozen.api_keys WHERE revoked AND revoked_at IS NOT NULL`); err != nil {
			t.Fatal(err)
		}
		sort.Strings(ids)
		return ids
	}
	want := []string{"k-address-only", "k-external", "k-frozen-user", "k-identity", "k-linked", "k-old-org", "k-old-user",
		"k-org", "k-org-inst", "k-org-slot", "k-user"}
	if got := revoked(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("revoked = %v\nwant      %v", got, want)
	}
	if res.RevokedKeys != int64(len(want)) || res.DeletedSSHKeys != 3 {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Skipped) != 1 || res.Skipped[0] != "t_frozen.api_keys" {
		t.Fatalf("skipped = %v, want the frozen schema for the suspension statement", res.Skipped)
	}
	var ssh []string
	if err := gateway.Select(&ssh, `SELECT user_id || '@' || tenant_id FROM public.user_ssh_keys ORDER BY 1`); err != nil {
		t.Fatal(err)
	}
	sort.Strings(ssh)
	wantSSH := []string{"@" + liveInst, other + "@" + liveInst}
	sort.Strings(wantSSH)
	if strings.Join(ssh, ",") != strings.Join(wantSSH, ",") {
		t.Fatalf("ssh keys left = %v", ssh)
	}
	if again, err := revokeModeratedKeys(ctx, platform.DB, gateway); err != nil || again.RevokedKeys != 0 || again.DeletedSSHKeys != 0 {
		t.Fatalf("second sweep = %+v, %v; want idempotent zeros", again, err)
	}

	snapshot := tenantlive.NewModerationSnapshot(platform.DB, gateway)
	if err := snapshot.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, tenant, key, user string
		want                    bool
	}{
		{"suspended org", org, "", "", true},
		{"suspended instance", strings.ToUpper(inst1), "", "", true},
		{"banned user's key by id", liveInst, "k-user", "", true},
		{"banned user by id", "", "", banned, true},
		{"banned identity id", "", "", "Ba-Banned", true},
		{"other user's key", liveInst, "k-live", other, false},
		{"blank", "", "", "", false},
		{"key with no user", liveInst, "k-null", "", false},
	} {
		if got := snapshot.Refused(tc.tenant, tc.key, tc.user); got != tc.want {
			t.Errorf("%s: Refused = %v, want %v", tc.name, got, tc.want)
		}
	}

	// Lifting both: the next refresh refuses nothing; revoked keys stay revoked.
	exec(`UPDATE everstack.user_bans SET lifted_at = now(), lifted_by = 'staff@example.org' WHERE lifted_at IS NULL`)
	exec(`UPDATE everstack.organization_suspensions SET lifted_at = now(), lifted_by = 'staff@example.org'`)
	if err := snapshot.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if snapshot.Refused(org, "k-user", banned) {
		t.Fatal("refused after the ban and suspension were lifted")
	}
	if got := revoked(); len(got) != len(want) {
		t.Fatalf("revoked keys changed after lifting: %v", got)
	}

	// A refresh that fails keeps the last snapshot.
	exec(`INSERT INTO everstack.organization_suspensions (organization_id, reason, created_by) VALUES ($1, 'again', 'staff@example.org')`, org)
	if err := snapshot.Refresh(ctx); err != nil || !snapshot.Refused(org, "", "") {
		t.Fatalf("re-suspension not picked up: %v", err)
	}
	broken := pgscratch.New(t, "moderation_closed")
	broken.Close()
	failing := tenantlive.NewModerationSnapshot(broken, gateway)
	if err := failing.Refresh(ctx); err == nil || failing.Loaded() {
		t.Fatal("a refresh on a closed database must fail and leave the snapshot unloaded")
	}
}

// A platform database without the moderation tables (a gateway ahead of the
// migration) has banned and suspended nobody, and the sweep does nothing.
func TestPGModerationWithoutTables(t *testing.T) {
	platform := pgscratch.New(t, "moderation_no_tables")
	gateway := pgscratch.New(t, "moderation_no_tables_gw")
	targets, err := tenantlive.LoadModerationTargets(context.Background(), platform)
	if err != nil || !targets.Empty() {
		t.Fatalf("targets = %+v, %v", targets, err)
	}
	res, err := revokeModeratedKeys(context.Background(), platform, gateway)
	if err != nil || res.RevokedKeys != 0 {
		t.Fatalf("sweep = %+v, %v", res, err)
	}
}
