package serve

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	sshproxy "github.com/everstacklabs/everstack/internal/ssh"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

func TestSignedMachineHTTP(t *testing.T) {
	policy, org, tokens := hostingPolicy(t)
	h := hostingFixtureWithTokens(t, tokens, policy)
	h.productionPool(t)
	// SSH entry resolves local identity by the qualified gateway table.
	pgscratch.MustExec(t, h.store.DB, `CREATE TABLE IF NOT EXISTS everstack.users (LIKE users)`)
	keys := sshproxy.NewKeyStore(h.store.DB)
	h.server.SetSSHKeyStore(keys)
	h.server.SetEntryAuthorizationDB(policy)
	router := mux.NewRouter()
	bind, routes := machineRoutes(t, router)
	bind(h.server, func(_ http.HandlerFunc) http.Handler {
		return withRawDeviceTokenAuth(h.server.RequireSandboxOwnership(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })), tokens, policy, policy)
	})
	for _, role := range []string{"owner", "admin", "member", "viewer"} {
		t.Run(role, func(t *testing.T) {
			user := uuid.NewString()
			_, err := policy.Exec(`INSERT INTO everstack.organization_members VALUES($1,$2,$3)`, user, org, role)
			require.NoError(t, err)
			token, err := tokens.Issue(deviceauth.Identity{UserID: user, OrganizationID: org, InstanceID: "one", ClientID: "evs-cli"})
			require.NoError(t, err)
			_, priv, err := ed25519.GenerateKey(rand.Reader)
			require.NoError(t, err)
			signer, err := ssh.NewSignerFromKey(priv)
			require.NoError(t, err)
			_, err = keys.AddKey(t.Context(), user, "one", role, string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
			require.NoError(t, err)
			for _, id := range []string{"one-main", "one-peer"} {
				timestamp := strconv.FormatInt(time.Now().Unix(), 10)
				sig, err := signer.Sign(rand.Reader, []byte(timestamp+":"+id))
				require.NoError(t, err)
				params := url.Values{"ts": {timestamp}, "fp": {ssh.FingerprintSHA256(signer.PublicKey())}, "sig": {base64.StdEncoding.EncodeToString(ssh.Marshal(sig))}}
				for _, op := range routes {
					if op.permission != "sandboxes.write" && op.permission != "sandboxes.delete" {
						continue
					}
					path := strings.NewReplacer("{sandbox_id}", "alias-"+id, "{session_id}", "session-"+id).Replace(op.path)
					req := httptest.NewRequest(op.method, machineParam.ReplaceAllString(path, "cmd"), nil)
					want := wantAccess(role == "owner" || role == "admin", op.accepted())
					if strings.Contains(path, "/shell") || strings.Contains(path, "/browser/stream") {
						req.URL.RawQuery = params.Encode()
						if role == "viewer" {
							want = 401
						} // Existing SSH entry policy rejects this signature first.
					} else {
						req.Header.Set("Authorization", "Bearer "+token)
					}
					w := httptest.NewRecorder()
					router.ServeHTTP(w, req)
					require.Equalf(t, want, w.Code, "%s: %s", path, w.Body.String())
				}
			}
		})
	}
}
