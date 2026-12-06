package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/jmoiron/sqlx"
)

const (
	wiringOrg      = "11111111-1111-1111-1111-111111111111"
	wiringInstance = "instance-b"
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

func newWiringDB(t *testing.T) (*sqlx.DB, sqlmock.Sqlmock) {
	t.Helper()
	raw, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	return sqlx.NewDb(raw, "sqlmock"), m
}

// serveCookie sends one cookie request through the middleware and returns
// the context the handler ran with (nil if it never ran) and the status.
func serveCookie(i *APIKeyInterceptor) (context.Context, int) {
	var seen context.Context
	req := httptest.NewRequest(http.MethodGet, "https://instance.test/v1/chat/completions", nil)
	req.AddCookie(&http.Cookie{Name: "es_everstack_session", Value: "cookie"})
	req = req.WithContext(httpHostScopedCtx())
	rec := httptest.NewRecorder()
	i.WithAPIKeyValidation(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.Context() })).ServeHTTP(rec, req)
	return seen, rec.Code
}

// handlerDecision reads the decision the way a handler will: with the user
// and the instance its own context carries, nothing from the test.
func handlerDecision(ctx context.Context) (entryaccess.Decision, bool) {
	return entryaccess.DecisionFrom(ctx, contextkeys.GetUserID(ctx), contextkeys.GetTenantID(ctx))
}

func cachedSession(t *testing.T, i *APIKeyInterceptor, key string) sessionAuth {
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

// An HTTP session request reaches its handler with the entry decision for
// its own user on its own instance, whatever mode applies.
func TestHTTPSessionDecisionReachesHandler(t *testing.T) {
	const user = "22222222-2222-2222-2222-222222222222"
	for _, tc := range []struct {
		name, floor string
		mode        entryaccess.Mode
		known       bool
	}{
		{name: "enforce floor", floor: "enforce", mode: entryaccess.Enforce, known: true},
		// The default: nothing is set anywhere. The request is admitted on a
		// cold cache with a decision that is bound but not yet known.
		{name: "default floor", floor: "", mode: entryaccess.Shadow, known: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", tc.floor)
			t.Setenv("MF_ACCESS_ENTRY_MODE", "")
			i, m := newHTTPSessionMock(t)
			i.SetEntryAuthorizationDB(i.sessionDB)
			m.ExpectQuery(sessionlivetest.QueryPattern).WithArgs("cookie").
				WillReturnRows(sessionlivetest.LegacyRows(user, time.Now().Add(time.Hour)))
			m.ExpectQuery(`om\.organization_id = \$2::uuid`).WithArgs(user, wiringOrg).
				WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("member"))
			if tc.floor == "" {
				m.ExpectQuery(`to_jsonb\(o\) ->> 'access_enforcement'`).WithArgs(wiringOrg).
					WillReturnRows(sqlmock.NewRows([]string{"mode"}).AddRow(""))
			}
			expectEntryRole(m, wiringOrg, user, wiringInstance, "member")

			ctx, status := serveCookie(i)
			if ctx == nil {
				t.Fatalf("handler not reached, status=%d", status)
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
func TestHTTPCachedSessionDoesNotCarryDecision(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	const localUser = "33333333-3333-3333-3333-333333333333"
	const firstPlatformUser = "22222222-2222-2222-2222-222222222222"
	const secondPlatformUser = "44444444-4444-4444-4444-444444444444"
	const cacheKey = "cookie\x00" + wiringInstance
	i, local := newHTTPSessionMock(t)
	firstDB, first := newWiringDB(t)
	secondDB, second := newWiringDB(t)

	// Request one: the only session and membership reads of the test.
	i.SetEntryAuthorizationDB(firstDB)
	local.ExpectQuery(sessionlivetest.QueryPattern).WithArgs("cookie").
		WillReturnRows(sessionlivetest.LegacyRows(localUser, time.Now().Add(time.Hour)))
	local.ExpectQuery(`om\.organization_id = \$2::uuid`).WithArgs(localUser, wiringOrg).
		WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("member"))
	local.ExpectQuery("SELECT external_id FROM everstack.users").WithArgs(localUser).
		WillReturnRows(sqlmock.NewRows([]string{"external_id"}).AddRow("cloud-subject"))
	first.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("cloud-subject").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(firstPlatformUser))
	expectEntryRole(first, wiringOrg, firstPlatformUser, wiringInstance, "owner")

	ctx, status := serveCookie(i)
	if ctx == nil {
		t.Fatalf("first request not served, status=%d", status)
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

	ctx, status = serveCookie(i)
	if ctx == nil {
		t.Fatalf("second request not served, status=%d", status)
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
	if ctx, status = serveCookie(i); ctx == nil {
		t.Fatalf("third request not served, status=%d", status)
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
// answers 503, never a sign-out.
func TestHTTPEntryUnavailableIsNotARefusal(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	const user = "22222222-2222-2222-2222-222222222222"
	i, m := newHTTPSessionMock(t)
	i.SetEntryAuthorizationDB(i.sessionDB)
	i.sessionCache.Store("cookie\x00"+wiringInstance, sessionAuth{valid: true, userID: user, tenantID: wiringInstance, role: "member", expiresAt: time.Now().Add(time.Minute)})
	m.ExpectBegin().WillReturnError(context.DeadlineExceeded)
	if auth := i.resolveSession(httpHostScopedCtx(), "cookie"); auth.valid || !auth.unavailable {
		t.Fatalf("auth = %+v", auth)
	}
	if ctx, status := serveCookie(i); ctx != nil || status != http.StatusServiceUnavailable {
		t.Fatalf("served=%v status=%d", ctx != nil, status)
	}
}
