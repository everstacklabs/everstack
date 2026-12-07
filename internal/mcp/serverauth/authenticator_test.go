package serverauth

import (
	"context"
	"errors"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/tenantlive"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	"github.com/everstacklabs/everstack/internal/query"
	apikey "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
)

func TestMain(m *testing.M) {
	// A configured HMAC secret is a precondition for hashing; set one so
	// apikeylib.HashFromContext succeeds in tests (otherwise auth fails closed
	// before the lookup, which is itself covered by TestNoSecretFailsClosed-style
	// behavior in production).
	if os.Getenv("EVS_MCP_AUTH_TEST_NO_SECRET") == "" {
		_ = os.Setenv("EVS_API_KEY_HASH_SECRET", "test-secret-for-mcp-auth")
	}
	os.Exit(m.Run())
}

type fakeLookup struct {
	result interface{}
	err    error
}

func (f fakeLookup) Handle(_ context.Context, _ query.Query) (interface{}, error) {
	return f.result, f.err
}

func strptr(s string) *string { return &s }

func req(t *testing.T, header, value string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	if header != "" {
		r.Header.Set(header, value)
	}
	return r
}

func TestNoKeyFailsClosed(t *testing.T) {
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{OrgID: strptr("tenant-A")}}, nil)
	if tid, ok := a.Authenticate(req(t, "", "")); ok || tid != "" {
		t.Fatalf("expected no auth without a key, got (%q,%v)", tid, ok)
	}
}

func TestBearerKeyResolvesInstanceID(t *testing.T) {
	// instance_id wins over org_id.
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{
		InstanceID: strptr("inst-123"),
		OrgID:      strptr("org-should-not-win"),
	}}, nil)
	tid, ok := a.Authenticate(req(t, "Authorization", "Bearer sk-test"))
	if !ok || tid != "inst-123" {
		t.Fatalf("want inst-123, got (%q,%v)", tid, ok)
	}
}

func TestBearerKeyResolvesOrgIDWhenNoInstance(t *testing.T) {
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{OrgID: strptr("org-A")}}, nil)
	tid, ok := a.Authenticate(req(t, "Authorization", "Bearer sk-test"))
	if !ok || tid != "org-A" {
		t.Fatalf("want org-A, got (%q,%v)", tid, ok)
	}
}

func TestEverstackApiKeyHeaderAccepted(t *testing.T) {
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{OrgID: strptr("org-A")}}, nil)
	tid, ok := a.Authenticate(req(t, "x-everstack-api-key", "sk-test"))
	if !ok || tid != "org-A" {
		t.Fatalf("want org-A via api-key header, got (%q,%v)", tid, ok)
	}
}

func TestUnknownKeyFailsClosed(t *testing.T) {
	// Lookup returns nil (no row) => unknown/revoked key.
	a := newWithLookup(fakeLookup{result: nil}, nil)
	if tid, ok := a.Authenticate(req(t, "Authorization", "Bearer sk-bad")); ok || tid != "" {
		t.Fatalf("expected fail-closed for unknown key, got (%q,%v)", tid, ok)
	}
}

func TestLookupErrorFailsClosed(t *testing.T) {
	a := newWithLookup(fakeLookup{err: errors.New("db down")}, nil)
	if tid, ok := a.Authenticate(req(t, "Authorization", "Bearer sk-test")); ok || tid != "" {
		t.Fatalf("expected fail-closed on lookup error, got (%q,%v)", tid, ok)
	}
}

func TestNeitherOrgNorInstanceFailsClosed(t *testing.T) {
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{}}, nil)
	if tid, ok := a.Authenticate(req(t, "Authorization", "Bearer sk-test")); ok || tid != "" {
		t.Fatalf("expected fail-closed when key has no tenant, got (%q,%v)", tid, ok)
	}
}

func TestEmptyBearerFailsClosed(t *testing.T) {
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{OrgID: strptr("org-A")}}, nil)
	if tid, ok := a.Authenticate(req(t, "Authorization", "Bearer ")); ok || tid != "" {
		t.Fatalf("expected fail-closed for empty bearer, got (%q,%v)", tid, ok)
	}
}

// A key of a deleted managed instance does not authenticate.
func TestKeyOfADeletedInstanceFailsClosed(t *testing.T) {
	tenantlive.SetDeletedCheck(func(id string) bool { return id == "inst-deleted" })
	t.Cleanup(func() { tenantlive.SetDeletedCheck(nil) })
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{InstanceID: strptr("inst-deleted")}}, nil)
	if tid, ok := a.Authenticate(req(t, "Authorization", "Bearer sk-test")); ok || tid != "" {
		t.Fatalf("deleted instance key authenticated as (%q,%v)", tid, ok)
	}
}

// A suspended organisation's key, or a banned user's key, does not
// authenticate.
func TestKeyOfABannedUserOrSuspendedOrgFailsClosed(t *testing.T) {
	tenantlive.SetModerationCheck(func(tenantID, keyID, userID string) bool {
		return tenantID == "inst-suspended" || userID == "user-banned"
	})
	t.Cleanup(func() { tenantlive.SetModerationCheck(nil) })
	for name, rm := range map[string]apikey.APIKeyReadModel{
		"suspended": {ID: "k1", InstanceID: strptr("inst-suspended")},
		"banned":    {ID: "k2", InstanceID: strptr("inst-live"), UserID: strptr("user-banned")},
	} {
		a := newWithLookup(fakeLookup{result: rm}, nil)
		if tid, ok := a.Authenticate(req(t, "Authorization", "Bearer sk-test")); ok || tid != "" {
			t.Fatalf("%s: key authenticated as (%q,%v)", name, tid, ok)
		}
	}
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{ID: "k3", InstanceID: strptr("inst-live"), UserID: strptr("user-ok")}}, nil)
	if tid, ok := a.Authenticate(req(t, "Authorization", "Bearer sk-test")); !ok || tid != "inst-live" {
		t.Fatalf("live key: (%q,%v)", tid, ok)
	}
}

// MCP and OTLP ingest authenticate keys here, outside the API-key
// interceptors: a key bound to one tenant is refused on another tenant's
// hostname exactly like an unknown key, and keeps working on its own host and
// where the Host names no tenant.
func TestKeyOnAnotherTenantsHostFailsClosed(t *testing.T) {
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{OrgID: strptr("inst-A")}}, nil)
	onHost := func(instance string) *http.Request {
		r := req(t, "Authorization", "Bearer sk-test")
		if instance == "" {
			return r
		}
		return r.WithContext(contextkeys.WithHostSelectedTenant(r.Context(), contextkeys.RequestInstanceScope{InstanceID: instance, OrganizationID: "org-of-" + instance}))
	}
	if tid, ok := a.Authenticate(onHost("inst-B")); ok || tid != "" {
		t.Fatalf("key of inst-A authenticated on inst-B's host as (%q,%v)", tid, ok)
	}
	for _, host := range []string{"inst-A", ""} {
		if tid, ok := a.Authenticate(onHost(host)); !ok || tid != "inst-A" {
			t.Fatalf("host %q: want inst-A, got (%q,%v)", host, tid, ok)
		}
	}
}

// The key's id comes back with its tenant, for spend attribution.
func TestAuthenticateKeyReturnsKeyID(t *testing.T) {
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{ID: "key-123", OrgID: strptr("org-A")}}, nil)
	tid, keyID, ok := a.AuthenticateKey(req(t, "Authorization", "Bearer sk-test"))
	if !ok || tid != "org-A" || keyID != "key-123" {
		t.Fatalf("got (%q,%q,%v), want (org-A,key-123,true)", tid, keyID, ok)
	}
	if tid, keyID, ok := a.AuthenticateKey(req(t, "", "")); ok || tid != "" || keyID != "" {
		t.Fatalf("no key must fail closed with no id: (%q,%q,%v)", tid, keyID, ok)
	}
}

// Every protocol view must declare its own surface, including AuthenticateKey.
func TestDeclaredSurfaces(t *testing.T) {
	for _, held := range []string{"mcp", "a2a", "telemetry", "inference"} {
		a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{ID: "key", OrgID: strptr("tenant"), Surfaces: []string{held}}}, nil)
		for _, declared := range []string{"", "mcp", "a2a", "telemetry", "inference"} {
			view := a.ForSurface(apikeylib.Surface(declared))
			tenant, id, ok := view.AuthenticateKey(req(t, "Authorization", "Bearer sk-test"))
			if ok != (held == declared) {
				t.Fatalf("key=%s view=%s allowed=%v", held, declared, ok)
			}
			if !ok && (tenant != "" || id != "") {
				t.Fatal("identity escaped on refusal")
			}
			if _, ok := view.Authenticate(req(t, "Authorization", "Bearer sk-test")); ok != (held == declared) {
				t.Fatal("Authenticate differed")
			}
		}
		if _, ok := a.Authenticate(req(t, "Authorization", "Bearer sk-test")); ok {
			t.Fatal("undeclared authenticator accepted bot")
		}
	}
}

func TestAuthenticateKeyContextVerifiedPrincipal(t *testing.T) {
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{ID: "key-123", OrgID: strptr("org-A"), Hash: "matched-rotation-hash"}}, nil)
	ctx, tenant, id, ok := a.AuthenticateKeyContext(req(t, "Authorization", "Bearer sk-test"))
	if !ok || tenant != "org-A" || id != "key-123" || !contextkeys.HasVerifiedTenantPrincipal(ctx) || contextkeys.GetTenantID(ctx) != tenant || contextkeys.GetAPIKeyHash(ctx) != "matched-rotation-hash" {
		t.Fatalf("verified principal missing: tenant=%q id=%q ok=%v", tenant, id, ok)
	}
}

func TestAuthenticateKeyContextFailuresHaveNoPrincipal(t *testing.T) {
	tenantlive.SetDeletedCheck(func(id string) bool { return id == "deleted" })
	tenantlive.SetModerationCheck(func(tenant, _, _ string) bool { return tenant == "suspended" })
	t.Cleanup(func() { tenantlive.SetDeletedCheck(nil); tenantlive.SetModerationCheck(nil) })
	valid := apikey.APIKeyReadModel{ID: "key", OrgID: strptr("org-A"), Hash: "matched"}
	for _, tc := range []struct {
		name   string
		lookup fakeLookup
		header string
		host   string
	}{
		{name: "missing key", lookup: fakeLookup{result: valid}},
		{name: "malformed", header: "Bearer "},
		{name: "unknown", header: "Bearer sk-test"},
		{name: "lookup error", header: "Bearer sk-test", lookup: fakeLookup{err: errors.New("offline")}},
		{name: "wrong result", header: "Bearer sk-test", lookup: fakeLookup{result: "wrong"}},
		{name: "no tenant", header: "Bearer sk-test", lookup: fakeLookup{result: apikey.APIKeyReadModel{ID: "key", Hash: "hash"}}},
		{name: "wrong surface", header: "Bearer sk-test", lookup: fakeLookup{result: apikey.APIKeyReadModel{OrgID: strptr("org-A"), Surfaces: []string{"inference"}}}},
		{name: "deleted", header: "Bearer sk-test", lookup: fakeLookup{result: apikey.APIKeyReadModel{OrgID: strptr("deleted")}}},
		{name: "suspended", header: "Bearer sk-test", lookup: fakeLookup{result: apikey.APIKeyReadModel{OrgID: strptr("suspended")}}},
		{name: "foreign host", header: "Bearer sk-test", lookup: fakeLookup{result: valid}, host: "org-B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := req(t, "Authorization", tc.header)
			if tc.host != "" {
				r = r.WithContext(contextkeys.WithHostSelectedTenant(r.Context(), contextkeys.RequestInstanceScope{InstanceID: tc.host}))
			}
			ctx, tenant, id, ok := newWithLookup(tc.lookup, nil).ForSurface(apikeylib.SurfaceMCP).AuthenticateKeyContext(r)
			if ok || tenant != "" || id != "" || contextkeys.HasVerifiedTenantPrincipal(ctx) || contextkeys.IsTenantAuthenticated(ctx) || contextkeys.GetTenantID(ctx) != "" || contextkeys.GetAPIKeyHash(ctx) != "" {
				t.Fatalf("failure marked principal: tenant=%q id=%q ok=%v", tenant, id, ok)
			}
		})
	}
}

func TestAuthenticateKeyContextNoSecretHasNoPrincipal(t *testing.T) {
	if os.Getenv("EVS_MCP_AUTH_TEST_NO_SECRET") == "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe, "-test.run=^TestAuthenticateKeyContextNoSecretHasNoPrincipal$")
		cmd.Env = append(os.Environ(), "EVS_MCP_AUTH_TEST_NO_SECRET=1", "EVS_API_KEY_HASH_SECRET=", "EVS_SERVER_SECURITY_API_KEY_HASH_SECRET=")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("no secret subprocess: %v %s", err, out)
		}
		return
	}
	a := newWithLookup(fakeLookup{result: apikey.APIKeyReadModel{ID: "key", OrgID: strptr("org-A"), Hash: "hash"}}, nil)
	ctx, tenant, id, ok := a.AuthenticateKeyContext(req(t, "Authorization", "Bearer sk-test"))
	if ok || tenant != "" || id != "" || contextkeys.HasVerifiedTenantPrincipal(ctx) || contextkeys.IsTenantAuthenticated(ctx) || contextkeys.GetAPIKeyHash(ctx) != "" {
		t.Fatal("missing secret marked principal")
	}
}
