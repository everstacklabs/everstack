package middleware

import (
	"context"
	"net/http"
	"reflect"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/jmoiron/sqlx"
)

const (
	wiringOrg      = "11111111-1111-1111-1111-111111111111"
	wiringInstance = "instance-b"
	wiringProc     = "/everstack.providers.v1.ProvidersService/GetConfigYAML"
)

// expectEntryRole models the Controls read for a person the policy admits:
// an owner is settled by the membership row, a member by the bindings.
func expectEntryRole(m sqlmock.Sqlmock, org, user, instance, role string) {
	m.ExpectBegin()
	m.ExpectQuery("SELECT COALESCE\\(role,''\\) FROM everstack.organization_members").WithArgs(org, user).
		WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow(role))
	if role != "owner" && role != "admin" {
		m.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"present"}).AddRow(true))
		m.ExpectQuery("JOIN everstack.workspaces").WithArgs(org, instance).
			WillReturnRows(sqlmock.NewRows([]string{"workspace"}).AddRow("workspace"))
		m.ExpectQuery("SELECT jsonb_build_object").WithArgs(org).
			WillReturnRows(sqlmock.NewRows([]string{"policy"}).AddRow(`{"Bindings":[{"BuiltinRole":"org_role"}],"Exclusions":[],"Roles":[]}`))
	}
	m.ExpectCommit()
}

// expectOrgMode models the organization's own enforcement setting, which is
// read only under a shadow floor.
func expectOrgMode(m sqlmock.Sqlmock, org, value string) {
	m.ExpectQuery(`to_jsonb\(o\) ->> 'access_enforcement'`).WithArgs(org).
		WillReturnRows(sqlmock.NewRows([]string{"mode"}).AddRow(value))
}

// handlerDecision reads the decision the way a handler will: with the user
// and the instance its own context carries, nothing from the test.
func handlerDecision(ctx context.Context) (entryaccess.Decision, bool) {
	return entryaccess.DecisionFrom(ctx, contextkeys.GetUserID(ctx), contextkeys.GetTenantID(ctx))
}

func cachedSession(t *testing.T, i *APIKeyConnectInterceptor, key string) sessionAuth {
	t.Helper()
	raw, ok := i.sessionCache.Load(key)
	if !ok {
		t.Fatalf("no cached session under %q", key)
	}
	entry, ok := raw.(sessionAuth)
	if !ok || !entry.valid {
		t.Fatalf("cached session = %+v", raw)
	}
	return entry
}

func newWiringDB(t *testing.T) (*sqlx.DB, sqlmock.Sqlmock) {
	t.Helper()
	raw, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	return sqlx.NewDb(raw, "sqlmock"), m
}

// A Connect cookie request reaches its handler with the entry decision for
// its own user on its own instance, whatever mode applies.
func TestConnectCookieDecisionReachesHandler(t *testing.T) {
	const user = "22222222-2222-2222-2222-222222222222"
	for _, tc := range []struct {
		name, floor, orgMode string
		mode                 entryaccess.Mode
		known                bool
	}{
		{name: "enforce floor", floor: "enforce", mode: entryaccess.Enforce, known: true},
		// The default: nothing is set anywhere. The request is admitted on a
		// cold cache with a decision that is bound but not yet known.
		{name: "default floor", floor: "", orgMode: "", mode: entryaccess.Shadow, known: false},
		{name: "organization enforces under the default floor", floor: "", orgMode: "enforce", mode: entryaccess.Enforce, known: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", tc.floor)
			t.Setenv("MF_ACCESS_ENTRY_MODE", "")
			db, m := newWiringDB(t)
			i := NewAPIKeyInterceptorWithSessionDB(false, nil, db)
			m.ExpectQuery(sessionlivetest.QueryPattern).WithArgs("cookie").
				WillReturnRows(sessionlivetest.LegacyRows(user, time.Now().Add(time.Hour)))
			m.ExpectQuery(`FROM everstack\.organization_members om[\s\S]*om\.organization_id = \$2::uuid`).
				WithArgs(user, wiringOrg).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("member"))
			if tc.floor == "" {
				expectOrgMode(m, wiringOrg, tc.orgMode)
			}
			expectEntryRole(m, wiringOrg, user, wiringInstance, "member")

			ctx, err := i.validateAPIKey(hostScopedCtx(), cookieHeader("cookie"), wiringProc, "corr")
			if err != nil {
				t.Fatalf("validateAPIKey: %v", err)
			}
			if contextkeys.GetUserID(ctx) != user || contextkeys.GetTenantID(ctx) != wiringInstance {
				t.Fatalf("context user=%q tenant=%q", contextkeys.GetUserID(ctx), contextkeys.GetTenantID(ctx))
			}
			d, ok := handlerDecision(ctx)
			if !ok {
				t.Fatal("handler context carries no decision for its own user and instance")
			}
			if d.UserID != user || d.InstanceID != wiringInstance || d.OrgID != wiringOrg || !d.Allowed || d.Mode != tc.mode || d.Known != tc.known {
				t.Fatalf("decision = %+v", d)
			}
			if tc.known && (d.Role != "member" || d.PlatformUserID != user || d.WorkspaceID != "workspace" || d.Perms.Empty()) {
				t.Fatalf("known decision = %+v", d)
			}
			if !tc.known && (d.Role != "" || d.Perms != nil) {
				t.Fatalf("unknown decision carries an answer: %+v", d)
			}
			// The decision answers only for the identity it was made for.
			if _, ok := entryaccess.DecisionFrom(ctx, "33333333-3333-3333-3333-333333333333", wiringInstance); ok {
				t.Fatal("decision served to another user")
			}
			if _, ok := entryaccess.DecisionFrom(ctx, user, "instance-a"); ok {
				t.Fatal("decision served for another instance")
			}
			if err := waitEntryExpectations(m); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The session cache is shared by every request that presents the cookie; the
// decision belongs to one request. The cached entry never holds a decision,
// and a later request served from that entry gets the entry check's current
// answer, not the answer the first request was given.
func TestConnectCachedSessionDoesNotCarryDecision(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	const localUser = "33333333-3333-3333-3333-333333333333"
	const firstPlatformUser = "22222222-2222-2222-2222-222222222222"
	const secondPlatformUser = "44444444-4444-4444-4444-444444444444"
	const cacheKey = "cookie\x00" + wiringInstance
	localDB, local := newWiringDB(t)
	firstDB, first := newWiringDB(t)
	secondDB, second := newWiringDB(t)
	i := NewAPIKeyInterceptorWithSessionDB(false, nil, localDB)

	// Request one: the only session and membership reads of the test.
	i.SetEntryAuthorizationDB(firstDB)
	local.ExpectQuery(sessionlivetest.QueryPattern).WithArgs("cookie").
		WillReturnRows(sessionlivetest.LegacyRows(localUser, time.Now().Add(time.Hour)))
	local.ExpectQuery(`FROM everstack\.organization_members om[\s\S]*om\.organization_id = \$2::uuid`).
		WithArgs(localUser, wiringOrg).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("member"))
	local.ExpectQuery("SELECT external_id FROM everstack.users").WithArgs(localUser).
		WillReturnRows(sqlmock.NewRows([]string{"external_id"}).AddRow("cloud-subject"))
	first.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("cloud-subject").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(firstPlatformUser))
	expectEntryRole(first, wiringOrg, firstPlatformUser, wiringInstance, "owner")

	ctx, err := i.validateAPIKey(hostScopedCtx(), cookieHeader("cookie"), wiringProc, "corr")
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	d, ok := handlerDecision(ctx)
	if !ok || !d.Known || d.Role != "owner" || d.PlatformUserID != firstPlatformUser || d.UserID != localUser {
		t.Fatalf("first decision = %+v ok=%v", d, ok)
	}
	if entry := cachedSession(t, i, cacheKey); !reflect.DeepEqual(entry.decision, entryaccess.Decision{}) {
		t.Fatalf("session cache stores a decision: %+v", entry.decision)
	}

	// Request two: same cookie, same host, served from the cached session
	// (the session mock expects no second session or membership read). The
	// policy now answers differently.
	i.SetEntryAuthorizationDB(secondDB)
	local.ExpectQuery("SELECT external_id FROM everstack.users").WithArgs(localUser).
		WillReturnRows(sqlmock.NewRows([]string{"external_id"}).AddRow("cloud-subject"))
	second.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("cloud-subject").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(secondPlatformUser))
	expectEntryRole(second, wiringOrg, secondPlatformUser, wiringInstance, "member")

	ctx, err = i.validateAPIKey(hostScopedCtx(), cookieHeader("cookie"), wiringProc, "corr")
	if err != nil {
		t.Fatalf("second request: %v", err)
	}
	d, ok = handlerDecision(ctx)
	if !ok || !d.Known || d.Role != "member" || d.PlatformUserID != secondPlatformUser || d.UserID != localUser {
		t.Fatalf("second request saw the first request's decision: %+v ok=%v", d, ok)
	}
	if entry := cachedSession(t, i, cacheKey); !reflect.DeepEqual(entry.decision, entryaccess.Decision{}) {
		t.Fatalf("session cache stores a decision: %+v", entry.decision)
	}

	// Even a cache entry that somehow held a decision never reaches a
	// request: the entry check's answer replaces it every time.
	poisoned := cachedSession(t, i, cacheKey)
	poisoned.decision = entryaccess.Decision{UserID: localUser, InstanceID: wiringInstance, Mode: entryaccess.Enforce,
		Known: true, Allowed: true, Role: "owner", PlatformUserID: firstPlatformUser}
	i.sessionCache.Store(cacheKey, poisoned)
	ctx, err = i.validateAPIKey(hostScopedCtx(), cookieHeader("cookie"), wiringProc, "corr")
	if err != nil {
		t.Fatalf("third request: %v", err)
	}
	if d, ok = handlerDecision(ctx); !ok || d.Role != "member" || d.PlatformUserID != secondPlatformUser {
		t.Fatalf("a decision in the session cache reached the handler: %+v ok=%v", d, ok)
	}
	for name, m := range map[string]sqlmock.Sqlmock{"local": local, "first": first, "second": second} {
		if err := waitEntryExpectations(m); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// A refusal that is an outage (the policy could not be read under enforce)
// answers Unavailable on both Connect paths, never a sign-out.
func TestConnectEntryUnavailableIsNotARefusal(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	const user = "22222222-2222-2222-2222-222222222222"
	t.Run("cookie", func(t *testing.T) {
		db, m := newWiringDB(t)
		i := NewAPIKeyInterceptorWithSessionDB(false, nil, db)
		i.sessionCache.Store("cookie\x00"+wiringInstance, sessionAuth{valid: true, userID: user, tenantID: wiringInstance, role: "member", expiresAt: time.Now().Add(time.Minute)})
		m.ExpectBegin().WillReturnError(context.DeadlineExceeded)
		auth := i.lookupSession(hostScopedCtx(), "cookie")
		if auth.valid || !auth.unavailable {
			t.Fatalf("auth = %+v", auth)
		}
		if _, err := i.validateAPIKey(hostScopedCtx(), cookieHeader("cookie"), wiringProc, "corr"); connect.CodeOf(err) != connect.CodeUnavailable {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("cli bearer", func(t *testing.T) {
		db, m := newWiringDB(t)
		tokens, tok := wiringCLIToken(t, user)
		i := &APIKeyConnectInterceptor{cliTokens: tokens, cliAuthDB: db}
		expectCLIMembership(m, user, "member")
		m.ExpectBegin().WillReturnError(context.DeadlineExceeded)
		hdr := http.Header{}
		hdr.Set("Authorization", "Bearer "+tok)
		if _, err := i.applyCLIBearerContext(hostScopedCtx(), hdr, "/everstack.agents.v1.AgentsService/ListAgents", "corr"); connect.CodeOf(err) != connect.CodeUnavailable {
			t.Fatalf("err = %v", err)
		}
	})
}

func wiringCLIToken(t *testing.T, user string) (*deviceauth.TokenManager, string) {
	t.Helper()
	tokens, err := deviceauth.NewTokenManager([]byte("01234567890123456789012345678901"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := tokens.Issue(deviceauth.Identity{UserID: user, OrganizationID: wiringOrg, ClientID: "evs-cli"})
	if err != nil {
		t.Fatal(err)
	}
	return tokens, tok
}

func expectCLIMembership(m sqlmock.Sqlmock, user, role string) {
	m.ExpectQuery("FROM everstack.organization_members om").WithArgs(user, wiringOrg, wiringInstance).
		WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow(role, user))
	m.ExpectQuery("user_credential_revocations").WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
	m.ExpectQuery("FROM everstack.user_bans").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
}

// A CLI bearer request reaches its handler with the decision for the member
// the token resolved to, on the instance the host selected.
func TestConnectCLIBearerDecisionReachesHandler(t *testing.T) {
	const user = "22222222-2222-2222-2222-222222222222"
	for _, floor := range []string{"enforce", ""} {
		t.Run("floor="+floor, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", floor)
			t.Setenv("MF_ACCESS_ENTRY_MODE", "")
			db, m := newWiringDB(t)
			tokens, tok := wiringCLIToken(t, user)
			i := &APIKeyConnectInterceptor{cliTokens: tokens, cliAuthDB: db}
			expectCLIMembership(m, user, "member")
			if floor == "" {
				expectOrgMode(m, wiringOrg, "")
			}
			expectEntryRole(m, wiringOrg, user, wiringInstance, "member")
			hdr := http.Header{}
			hdr.Set("Authorization", "Bearer "+tok)
			ctx, err := i.applyCLIBearerContext(hostScopedCtx(), hdr, "/everstack.agents.v1.AgentsService/ListAgents", "corr")
			if err != nil {
				t.Fatalf("applyCLIBearerContext: %v", err)
			}
			if contextkeys.GetUserID(ctx) != user || contextkeys.GetTenantID(ctx) != wiringInstance {
				t.Fatalf("context user=%q tenant=%q", contextkeys.GetUserID(ctx), contextkeys.GetTenantID(ctx))
			}
			d, ok := handlerDecision(ctx)
			if !ok {
				t.Fatal("handler context carries no decision for its own user and instance")
			}
			known := floor == "enforce"
			if d.UserID != user || d.InstanceID != wiringInstance || d.OrgID != wiringOrg || !d.Allowed || d.Known != known {
				t.Fatalf("decision = %+v", d)
			}
			if known && (d.Role != "member" || d.Mode != entryaccess.Enforce || d.Perms.Empty()) {
				t.Fatalf("known decision = %+v", d)
			}
			if _, ok := entryaccess.DecisionFrom(ctx, "33333333-3333-3333-3333-333333333333", wiringInstance); ok {
				t.Fatal("decision served to another user")
			}
			if err := waitEntryExpectations(m); err != nil {
				t.Fatal(err)
			}
		})
	}
}
