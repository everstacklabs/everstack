package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/jmoiron/sqlx"
)

const (
	wiringUser     = "22222222-2222-2222-2222-222222222222"
	wiringOrg      = "11111111-1111-1111-1111-111111111111"
	wiringInstance = "instance"
	wiringHostURL  = "https://prod-a1b2c3.dev.eu-gra-1.everstack.ai/everstack.agents.v1.AgentsService/ListAgents"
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

// expectGatewayCookie models the session, host and membership reads the
// gateway cookie middleware makes before the entry check.
func expectGatewayCookie(m sqlmock.Sqlmock, role string) {
	m.ExpectQuery(sessionlivetest.QueryPattern).WithArgs("cookie").
		WillReturnRows(sessionlivetest.LegacyRows(wiringUser, time.Now().Add(time.Hour)))
	m.ExpectQuery(`SELECT[\s\S]*tc\.instance_id::text[\s\S]*FROM everstack\.tenant_config AS tc`).WithArgs("prod-a1b2c3").
		WillReturnRows(sqlmock.NewRows([]string{"instance_id", "organization_id", "organization_slug"}).AddRow(wiringInstance, wiringOrg, "acme"))
	m.ExpectQuery(`SELECT COALESCE\(role, ''\) FROM everstack\.organization_members`).WithArgs(wiringUser, wiringOrg).
		WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow(role))
}

// serveGatewayCookie sends one cookie request through the middleware and
// returns the context the next handler ran with.
func serveGatewayCookie(t *testing.T, db, policyDB *sqlx.DB) context.Context {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, wiringHostURL, nil)
	req.AddCookie(&http.Cookie{Name: "es_everstack_session", Value: "cookie"})
	var seen context.Context
	cookieSessionAuthMiddleware(func() *sqlx.DB { return db }, func() *sqlx.DB { return policyDB })(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Context()
	})).ServeHTTP(httptest.NewRecorder(), req)
	if seen == nil {
		t.Fatal("enrichment middleware must always reach the next handler")
	}
	return seen
}

// A gateway cookie request reaches its handler with the entry decision for
// its own user on the host's instance, whatever mode applies. This path
// stamps the cloud user id, so that is the id the decision is bound to.
func TestGatewayCookieDecisionReachesHandler(t *testing.T) {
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
			db, m := newWiringDB(t)
			policyDB, policy := newWiringDB(t)
			expectGatewayCookie(m, "member")
			if tc.floor == "" {
				policy.ExpectQuery(`to_jsonb\(o\) ->> 'access_enforcement'`).WithArgs(wiringOrg).
					WillReturnRows(sqlmock.NewRows([]string{"mode"}).AddRow(""))
			}
			expectEntryRole(policy, wiringOrg, wiringUser, wiringInstance, "member")

			ctx := serveGatewayCookie(t, db, policyDB)
			if !contextkeys.IsTenantAuthenticated(ctx) {
				t.Fatal("member not authenticated")
			}
			user, instance := contextkeys.CloudUserIDFromContext(ctx), contextkeys.GetTenantID(ctx)
			if user != wiringUser || instance != wiringInstance {
				t.Fatalf("context user=%q tenant=%q", user, instance)
			}
			d, ok := entryaccess.DecisionFrom(ctx, user, instance)
			if !ok {
				t.Fatal("handler context carries no decision for its own user and instance")
			}
			if d.UserID != wiringUser || d.InstanceID != wiringInstance || d.OrgID != wiringOrg || !d.Allowed || d.Mode != tc.mode || d.Known != tc.known {
				t.Fatalf("decision = %+v", d)
			}
			if tc.known && (d.Role != "member" || d.PlatformUserID != wiringUser || d.WorkspaceID != "workspace" || d.Perms.Empty()) {
				t.Fatalf("known decision = %+v", d)
			}
			if !tc.known && (d.Role != "" || d.Perms != nil) {
				t.Fatalf("unknown decision carries an answer: %+v", d)
			}
			// The decision answers only for the identity it was made for.
			if _, ok := entryaccess.DecisionFrom(ctx, "33333333-3333-3333-3333-333333333333", instance); ok {
				t.Fatal("decision served to another user")
			}
			if _, ok := entryaccess.DecisionFrom(ctx, user, "another-instance"); ok {
				t.Fatal("decision served for another instance")
			}
			if err := waitEntryExpectations(policy); err != nil {
				t.Fatal(err)
			}
			if err := waitEntryExpectations(m); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Under enforce, a member whose policy could not be read gets no identity
// and no decision, and the request is marked so an authenticated route
// answers 503 rather than treating the outage as a sign-out.
func TestGatewayCookieEntryUnavailableIsMarked(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	db, m := newWiringDB(t)
	policyDB, policy := newWiringDB(t)
	expectGatewayCookie(m, "member")
	policy.ExpectBegin().WillReturnError(context.DeadlineExceeded)
	ctx := serveGatewayCookie(t, db, policyDB)
	if contextkeys.IsTenantAuthenticated(ctx) || !contextkeys.IsTenantAuthRejected(ctx) {
		t.Fatal("an unreadable policy must not authenticate the request")
	}
	if !contextkeys.IsSessionUnavailable(ctx) {
		t.Fatal("an unreadable policy must be reported as unavailable, not as a refusal")
	}
	if _, ok := entryaccess.DecisionFrom(ctx, wiringUser, wiringInstance); ok {
		t.Fatal("a refused request carries a decision")
	}
	if err := waitEntryExpectations(m); err != nil {
		t.Fatal(err)
	}
}

// A refusal by the policy itself is not an outage: no unavailable marker.
func TestGatewayCookieEntryRefusalIsNotMarkedUnavailable(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	db, m := newWiringDB(t)
	policyDB, policy := newWiringDB(t)
	expectGatewayCookie(m, "member")
	expectEntrySnapshot(policy, wiringOrg, wiringUser, wiringInstance, true)
	ctx := serveGatewayCookie(t, db, policyDB)
	if contextkeys.IsTenantAuthenticated(ctx) || !contextkeys.IsTenantAuthRejected(ctx) {
		t.Fatal("an excluded member must be refused")
	}
	if contextkeys.IsSessionUnavailable(ctx) {
		t.Fatal("a policy refusal reported as an outage")
	}
	if err := waitEntryExpectations(policy); err != nil {
		t.Fatal(err)
	}
}
