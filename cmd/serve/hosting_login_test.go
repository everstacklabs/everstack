package serve

import (
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func hostingPolicy(t *testing.T) (*sqlx.DB, string, *deviceauth.TokenManager) {
	t.Helper()
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	policy := pgscratch.New(t, "hosting_policy")
	pgscratch.MustExec(t, policy, `CREATE SCHEMA everstack;
 CREATE TABLE everstack.organizations(id uuid PRIMARY KEY,slug text);
 CREATE TABLE everstack.tenant_config(instance_id text,organization_id uuid,status text);
 CREATE TABLE everstack.organization_members(user_id uuid,organization_id uuid,role text);
 CREATE TABLE everstack.user_credential_revocations(user_id uuid,revoked_at timestamptz);
 CREATE TABLE everstack.users(id uuid,email text);
 CREATE TABLE everstack.user_bans(user_id uuid,email_lower text,lifted_at timestamptz);
 INSERT INTO everstack.organizations VALUES(gen_random_uuid(),'shop');
 INSERT INTO everstack.tenant_config SELECT 'one',id,'active' FROM everstack.organizations`)
	var org string
	require.NoError(t, policy.Get(&org, `SELECT id FROM everstack.organizations`))
	tokens, err := deviceauth.NewTokenManager([]byte(uuid.NewString()), time.Hour)
	require.NoError(t, err)
	return policy, org, tokens
}

func TestHostingSignedLogin(t *testing.T) {
	policy, org, tokens := hostingPolicy(t)
	h := hostingFixtureWithTokens(t, tokens, policy)
	h.place(t, "one", h.create(t, "one"))
	h.call(t, t.Context(), "GET", projectRoot, "", 401, "Authorization", "Bearer invalid")
	for _, role := range []string{"owner", "admin", "member", "viewer"} {
		t.Run(role, func(t *testing.T) {
			user := uuid.NewString()
			_, err := policy.Exec(`INSERT INTO everstack.organization_members VALUES($1,$2,$3)`, user, org, role)
			require.NoError(t, err)
			token, err := tokens.Issue(deviceauth.Identity{UserID: user, OrganizationID: org, InstanceID: "one", ClientID: "evs-cli"})
			require.NoError(t, err)
			headers := []string{"Authorization", "Bearer " + token}
			delete(h.store.Instances, "one")
			h.call(t, t.Context(), "GET", projectRoot, "", 404, headers...)
			h.call(t, t.Context(), "GET", "/v1/sandbox/app-services?connections=1", "", 404, headers...)
			require.JSONEq(t, disabledHosting, h.call(t, t.Context(), "GET", hostingRoot+"/capabilities", "", 200, headers...))
			h.store.Instances["one"] = struct{}{}
			h.call(t, t.Context(), "GET", projectRoot, "", 200, headers...)
			change := role == "owner" || role == "admin"
			for _, op := range appWrites {
				body := h.prepare(t, op)
				h.call(t, t.Context(), op.method, hostingApp+op.suffix, body, wantAccess(change, op.status), headers...)
			}
			_, err = policy.Exec(`INSERT INTO everstack.user_credential_revocations VALUES($1,now())`, user)
			require.NoError(t, err)
			h.call(t, t.Context(), "GET", projectRoot, "", 401, headers...)
		})
	}
}
