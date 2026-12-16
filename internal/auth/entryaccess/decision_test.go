package entryaccess

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/jmoiron/sqlx"
)

func sortedPerms(perms []string) []string {
	out := slices.Clone(perms)
	slices.Sort(out)
	return out
}

// joinLoads waits for every detached load. Requests can only join their own.
func joinLoads(c *checker) {
	for {
		c.mu.Lock()
		var pending *pendingLoad
		for _, f := range c.flights {
			pending = f
			break
		}
		c.mu.Unlock()
		if pending == nil {
			return
		}
		<-pending.done
	}
}

func TestAwaitVerifiedJoinsOnlyTheOriginalShadowLoad(t *testing.T) {
	c, _, _ := testChecker(snapshot{}, nil)
	started, release := make(chan struct{}), make(chan struct{})
	c.load = func(context.Context, *sqlx.DB, Target, string) (snapshot, error) {
		close(started)
		<-release
		return snapshot{organizationID: "org", member: true, role: "owner"}, nil
	}
	target := Target{OrganizationID: "org", InstanceID: "inst"}
	request := func() Decision {
		return c.evaluate(t.Context(), nil, "user", target, "path", Shadow, false, nil, false).decision("user")
	}
	first := request()
	<-started
	second := request()
	if first.Known || !first.Allowed || first.pending == nil || first.pending != second.pending {
		close(release)
		t.Fatal("ordinary shadow requests must return immediately and share the load")
	}
	short, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, ok := first.AwaitVerified(short, "inst"); ok || short.Err() == nil {
		close(release)
		t.Fatal("a pending grant must respect the caller deadline")
	}
	close(release)
	got, ok := second.AwaitVerified(t.Context(), "inst")
	if !ok || !got.VerifiedFor("inst") || !got.Perms.Has("sandboxes.write") || got.PlatformUserID != "user" {
		t.Fatal("another caller's timeout must not cancel the shared lookup")
	}
	delete(got.Perms, "sandboxes.write")
	warm, ok := request().AwaitVerified(t.Context(), "inst")
	if !ok || !warm.Perms.Has("sandboxes.write") {
		t.Fatal("resolving a pending lookup must not share the cache's permission map")
	}
	for _, change := range []func(*Decision){
		func(d *Decision) { d.UserID = "other" },
		func(d *Decision) { d.InstanceID = "other" },
		func(d *Decision) { d.OrgID = "other" },
		func(d *Decision) { d.Mode = Off },
		func(d *Decision) { d.Unavailable = true },
		func(d *Decision) { d.Allowed = false },
	} {
		changed := first
		change(&changed)
		if _, ok := changed.AwaitVerified(t.Context(), changed.InstanceID); ok {
			t.Fatal("a pending lookup cannot transfer to a different principal, scope or mode")
		}
	}
}

func TestAwaitVerifiedRejectsFailedOrExpiredShadowLookup(t *testing.T) {
	for _, tc := range []struct {
		name string
		s    snapshot
		err  error
		want error
	}{
		{"not a member", snapshot{}, nil, ErrPermissionDenied},
		{"read failure", snapshot{member: true, role: "owner"}, errors.New("unavailable"), ErrPolicyUnavailable},
		{"expired", snapshot{member: true, role: "owner"}, nil, ErrPolicyUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := testChecker(tc.s, tc.err)
			if tc.name == "expired" {
				c.now = func() time.Time { return time.Now().Add(-time.Minute) }
			}
			d := c.evaluate(t.Context(), nil, "user", Target{InstanceID: "inst"}, "path", Shadow, false, nil, false).decision("user")
			if _, ok := d.AwaitVerified(t.Context(), "inst"); ok {
				t.Fatal("unverified lookup granted access")
			}
			if _, err := d.RequireVerified(t.Context(), "inst"); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestDecideKeepsThePermissionSet(t *testing.T) {
	def := []access.Binding{{BuiltinRole: "org_role"}}
	custom := map[string]access.Role{"analyst": {ID: "analyst", Permissions: []string{"agents.read", "traces.read", "sandboxes.write"}}}
	tests := []struct {
		name    string
		s       snapshot
		allowed bool
		role    string
		want    []string
	}{
		{"owner holds the full set", snapshot{member: true, role: "owner"}, true, "owner", access.BuiltinPermissions("owner")},
		{"admin holds the full set", snapshot{member: true, role: "admin", workspaceID: "ws", exclusions: []access.Exclusion{{UserID: "user"}}}, true, "admin", access.BuiltinPermissions("admin")},
		{"member default binding", snapshot{member: true, role: "member", workspaceID: "ws", bindings: def}, true, "member", access.BuiltinPermissions("member")},
		{"viewer default binding", snapshot{member: true, role: "viewer", workspaceID: "ws", bindings: def}, true, "viewer", access.BuiltinPermissions("viewer")},
		{"unknown role is the viewer set", snapshot{member: true, role: "future_role", workspaceID: "ws", bindings: def}, true, "future_role", access.BuiltinPermissions("viewer")},
		// "traces.read" is not in the vocabulary and is dropped, never granted.
		{"custom role binding", snapshot{member: true, role: "member", workspaceID: "ws", roles: custom,
			bindings: []access.Binding{{BuiltinRole: "none"}, {UserID: "user", RoleID: "analyst", WorkspaceID: "ws"}}}, true, "member", []string{"agents.read", "sandboxes.write"}},
		{"custom role adds to a viewer default", snapshot{member: true, role: "viewer", workspaceID: "ws", roles: custom,
			bindings: []access.Binding{{BuiltinRole: "org_role"}, {UserID: "user", RoleID: "analyst"}}}, true, "viewer", append(access.BuiltinPermissions("viewer"), "sandboxes.write")},
		{"custom role on another workspace", snapshot{member: true, role: "member", workspaceID: "ws", roles: custom,
			bindings: []access.Binding{{BuiltinRole: "none"}, {UserID: "user", RoleID: "analyst", WorkspaceID: "other"}}}, false, "member", nil},
		{"excluded member", snapshot{member: true, role: "member", workspaceID: "ws", bindings: def, exclusions: []access.Exclusion{{UserID: "user"}}}, false, "member", nil},
		{"workspace missing", snapshot{member: true, role: "member", bindings: def}, false, "member", nil},
		{"legacy member", snapshot{member: true, role: "member", legacy: true}, true, "member", access.BuiltinPermissions("member")},
		{"legacy viewer", snapshot{member: true, role: "viewer", legacy: true}, true, "viewer", access.BuiltinPermissions("viewer")},
		{"legacy unknown role is the viewer set", snapshot{member: true, role: "future_role", legacy: true}, true, "future_role", access.BuiltinPermissions("viewer")},
		// Legacy ignores bindings entirely: the table is not there to read.
		{"legacy ignores stray bindings", snapshot{member: true, role: "viewer", legacy: true, roles: custom, bindings: []access.Binding{{UserID: "user", RoleID: "analyst"}}}, true, "viewer", access.BuiltinPermissions("viewer")},
		{"non-member", snapshot{role: "owner", legacy: true, bindings: def, workspaceID: "ws"}, false, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := decide("user", tt.s)
			if got.allowed != tt.allowed || got.role != tt.role {
				t.Fatalf("allowed=%v role=%q, want %v %q", got.allowed, got.role, tt.allowed, tt.role)
			}
			if !slices.Equal(got.perms.Sorted(), sortedPerms(tt.want)) {
				t.Fatalf("perms=%v want %v", got.perms.Sorted(), sortedPerms(tt.want))
			}
			if got.allowed == got.perms.Empty() {
				t.Fatal("entry must be exactly a non-empty set")
			}
		})
	}
	// Admin-only permissions never reach a member, even through a custom role.
	s := snapshot{member: true, role: "member", workspaceID: "ws", bindings: []access.Binding{{BuiltinRole: "org_role"}}}
	for _, p := range access.AdminOnly {
		if decide("user", s).perms.Has(p) {
			t.Fatalf("member holds admin-only %s", p)
		}
	}
}

// Decide and Allowed are one evaluation: the bool is the decision's Allowed.
func TestDecisionAllowedMatchesAllowed(t *testing.T) {
	def := []access.Binding{{BuiltinRole: "org_role"}}
	snapshots := map[string]snapshot{
		"owner":      {member: true, role: "owner", organizationID: "org"},
		"member":     {member: true, role: "member", organizationID: "org", workspaceID: "ws", bindings: def},
		"excluded":   {member: true, role: "member", organizationID: "org", workspaceID: "ws", bindings: def, exclusions: []access.Exclusion{{UserID: "user"}}},
		"non-member": {organizationID: "org"},
		"legacy":     {member: true, role: "viewer", organizationID: "org", legacy: true},
	}
	target := Target{OrganizationID: "org", InstanceID: "inst"}
	for name, s := range snapshots {
		for _, floor := range []Mode{Off, Shadow, Enforce} {
			t.Run(name+"/"+string(floor), func(t *testing.T) {
				a, _, _ := testChecker(s, nil)
				b, _, _ := testChecker(s, nil)
				allowed := a.allowed(context.Background(), nil, "user", target, "path", floor)
				d := b.evaluate(context.Background(), nil, "user", target, "path", floor, false, nil, false).decision("user")
				joinLoads(a)
				joinLoads(b)
				if d.Allowed != allowed {
					t.Fatalf("Decision.Allowed=%v, Allowed=%v", d.Allowed, allowed)
				}
				want := decide("user", s)
				switch floor {
				case Off:
					if d.Known || d.Enforcing() || d.Mode != Off || !d.Allowed || d.Perms != nil {
						t.Fatalf("off must not check: %+v", d)
					}
				case Shadow:
					// The first request never waits, so it has no answer yet.
					if d.Known || !d.Allowed || d.Perms != nil || d.Unavailable || d.Enforcing() {
						t.Fatalf("shadow miss: %+v", d)
					}
					d = b.evaluate(context.Background(), nil, "user", target, "path", floor, false, nil, false).decision("user")
					if !d.Known || !d.Allowed || d.Enforcing() {
						t.Fatalf("shadow hit must be known and admitted: %+v", d)
					}
					fallthrough
				case Enforce:
					if !d.Known || d.Unavailable || d.Role != want.role || !slices.Equal(d.Perms.Sorted(), want.perms.Sorted()) {
						t.Fatalf("decision=%+v want role=%q perms=%v", d, want.role, want.perms.Sorted())
					}
					if d.UserID != "user" || d.PlatformUserID != "user" || d.OrgID != "org" || d.InstanceID != "inst" || d.WorkspaceID != want.workspaceID {
						t.Fatalf("identity fields: %+v", d)
					}
				}
			})
		}
	}
}

func TestDecisionPermsAreNeverShared(t *testing.T) {
	c, calls, _ := testChecker(snapshot{member: true, role: "viewer", workspaceID: "ws", bindings: []access.Binding{{BuiltinRole: "org_role"}}}, nil)
	target := Target{OrganizationID: "org", InstanceID: "inst"}
	decideOnce := func() Decision {
		return c.evaluate(context.Background(), nil, "user", target, "path", Enforce, false, nil, false).decision("user")
	}
	first := decideOnce()
	if first.Perms.Has("api_keys.write") {
		t.Fatal("viewer holds a write")
	}
	// A handler that (wrongly) writes to its set must not change anyone else's.
	first.Perms["api_keys.write"] = struct{}{}
	delete(first.Perms, "agents.read")
	second := decideOnce()
	if calls.Load() != 1 {
		t.Fatalf("loads=%d, the second decision must come from the cache", calls.Load())
	}
	if second.Perms.Has("api_keys.write") || !second.Perms.Has("agents.read") {
		t.Fatal("a mutated decision leaked into the cache")
	}
}

func TestEnforceBlocksAndTimeoutIsUnavailable(t *testing.T) {
	c := newChecker()
	c.warn = func(string, ...any) {}
	c.enforceBudget = 40 * time.Millisecond
	release := make(chan struct{})
	c.load = func(ctx context.Context, _ *sqlx.DB, _ Target, _ string) (snapshot, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return snapshot{member: true, role: "owner"}, nil
	}
	target := Target{OrganizationID: "org", InstanceID: "inst"}
	started := time.Now()
	o := c.evaluate(context.Background(), nil, "user", target, "path", Enforce, false, nil, false)
	if waited := time.Since(started); waited < 30*time.Millisecond {
		t.Fatalf("enforce returned after %s without waiting for the load", waited)
	}
	d := o.decision("user")
	if d.Allowed || !d.Unavailable || d.Known || d.Perms != nil || !d.Enforcing() {
		t.Fatalf("a load past the budget must deny as unavailable: %+v", d)
	}
	// The same load, once it lands, admits the retry from the cache.
	close(release)
	joinLoads(c)
	d = c.evaluate(context.Background(), nil, "user", target, "path", Enforce, false, nil, false).decision("user")
	if !d.Allowed || d.Unavailable || !d.Known || !d.Perms.Has("api_keys.write") {
		t.Fatalf("retry after the load landed: %+v", d)
	}
}

func TestEnforceUnavailableVersusRefused(t *testing.T) {
	target := Target{OrganizationID: "org", InstanceID: "inst"}
	tests := []struct {
		name        string
		s           snapshot
		err         error
		unavailable bool
	}{
		{"store error", snapshot{member: true, role: "owner"}, errors.New("connection refused"), true},
		{"non-member", snapshot{}, nil, false},
		{"excluded", snapshot{member: true, role: "member", workspaceID: "ws", bindings: []access.Binding{{BuiltinRole: "org_role"}}, exclusions: []access.Exclusion{{UserID: "user"}}}, nil, false},
		{"workspace missing", snapshot{member: true, role: "member"}, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _, _ := testChecker(tt.s, tt.err)
			d := c.evaluate(context.Background(), nil, "user", target, "path", Enforce, false, nil, false).decision("user")
			if d.Allowed || d.Unavailable != tt.unavailable || d.Known == tt.unavailable || d.Perms != nil {
				t.Fatalf("decision=%+v want unavailable=%v", d, tt.unavailable)
			}
			// The same failure never denies under shadow.
			c, _, _ = testChecker(tt.s, tt.err)
			d = c.evaluate(context.Background(), nil, "user", target, "path", Shadow, false, nil, false).decision("user")
			joinLoads(c)
			if !d.Allowed || d.Unavailable {
				t.Fatalf("shadow changed the response: %+v", d)
			}
			d = c.evaluate(context.Background(), nil, "user", target, "path", Shadow, false, nil, false).decision("user")
			joinLoads(c)
			if !d.Allowed || d.Unavailable || d.Perms != nil {
				t.Fatalf("shadow changed the response on the second request: %+v", d)
			}
		})
	}
	// A managed gateway with no target is a definitive refusal, not an outage.
	t.Setenv("EVS_PLATFORM_DSN", "configured-server-side")
	c, calls, _ := testChecker(snapshot{member: true, role: "owner"}, nil)
	d := c.evaluate(context.Background(), nil, "user", Target{}, "path", Enforce, false, nil, false).decision("user")
	if d.Allowed || d.Unavailable || calls.Load() != 0 {
		t.Fatalf("missing target: %+v", d)
	}
}

func TestIdentityFailureKinds(t *testing.T) {
	target := Target{OrganizationID: testOrg, InstanceID: "instance"}
	// No such person: a refusal.
	db, m := mockStore(t)
	m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("unknown-subject").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	c := newChecker()
	c.warn = func(string, ...any) {}
	d := c.evaluate(context.Background(), db, "unknown-subject", target, "signin", Enforce, true, nil, false).decision("unknown-subject")
	if d.Allowed || d.Unavailable {
		t.Fatalf("unknown identity: %+v", d)
	}
	// The lookup failed: an outage.
	db, m = mockStore(t)
	m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("some-subject").WillReturnError(errors.New("connection reset"))
	c = newChecker()
	c.warn = func(string, ...any) {}
	d = c.evaluate(context.Background(), db, "some-subject", target, "signin", Enforce, true, nil, false).decision("some-subject")
	if d.Allowed || !d.Unavailable {
		t.Fatalf("identity store error: %+v", d)
	}
}

// A gateway-local user is mapped through its stored cloud identity. Only a
// failed lookup is an outage; a local account with no platform identity, or no
// local row at all, is a refusal that a retry will not change.
func TestLocalIdentityFailureKinds(t *testing.T) {
	const localQuery = "SELECT external_id FROM everstack.users WHERE id::text"
	target := Target{OrganizationID: testOrg, InstanceID: "instance"}
	tests := []struct {
		name        string
		storedUser  bool
		local       func(sqlmock.Sqlmock)
		platform    func(sqlmock.Sqlmock)
		allowed     bool
		unavailable bool
	}{
		{"null external id", false, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(localQuery).WithArgs(testUser).WillReturnRows(sqlmock.NewRows([]string{"external_id"}).AddRow(nil))
		}, nil, false, false},
		{"empty external id", false, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(localQuery).WithArgs(testUser).WillReturnRows(sqlmock.NewRows([]string{"external_id"}).AddRow(""))
		}, nil, false, false},
		{"no local row", false, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(localQuery).WithArgs(testUser).WillReturnError(sql.ErrNoRows)
		}, nil, false, false},
		{"local store error", false, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(localQuery).WithArgs(testUser).WillReturnError(errors.New("connection reset"))
		}, nil, false, true},
		{"local store error for a stored user", true, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(localQuery).WithArgs(testUser).WillReturnError(errors.New("connection reset"))
		}, nil, false, true},
		{"external id unknown to the platform", false, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(localQuery).WithArgs(testUser).WillReturnRows(sqlmock.NewRows([]string{"external_id"}).AddRow("ext-1"))
		}, func(m sqlmock.Sqlmock) {
			m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("ext-1").WillReturnRows(sqlmock.NewRows([]string{"id"}))
		}, false, false},
		{"platform identity store error", false, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(localQuery).WithArgs(testUser).WillReturnRows(sqlmock.NewRows([]string{"external_id"}).AddRow("ext-1"))
		}, func(m sqlmock.Sqlmock) {
			m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("ext-1").WillReturnError(errors.New("connection reset"))
		}, false, true},
		{"resolved owner", false, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(localQuery).WithArgs(testUser).WillReturnRows(sqlmock.NewRows([]string{"external_id"}).AddRow("ext-1"))
		}, func(m sqlmock.Sqlmock) {
			m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs("ext-1").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testOrg))
			m.ExpectBegin()
			m.ExpectQuery("FROM everstack.organization_members").WithArgs(testOrg, testOrg).WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("owner"))
			m.ExpectCommit()
		}, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			platformDB, pm := mockStore(t)
			localDB, lm := mockStore(t)
			tt.local(lm)
			if tt.platform != nil {
				tt.platform(pm)
			}
			c := newChecker()
			c.warn = func(string, ...any) {}
			d := c.evaluate(context.Background(), platformDB, testUser, target, "connect_cookie", Enforce, !tt.storedUser, localDB, tt.storedUser).decision(testUser)
			if d.Allowed != tt.allowed || d.Unavailable != tt.unavailable {
				t.Fatalf("decision=%+v want allowed=%v unavailable=%v", d, tt.allowed, tt.unavailable)
			}
			if tt.allowed && (d.UserID != testUser || d.PlatformUserID != testOrg || !d.Perms.Has("api_keys.write")) {
				t.Fatalf("resolved decision: %+v", d)
			}
		})
	}
}

// The enforce budget is the request's own. A caller's shorter lookup deadline
// (the cookie path's one second) does not turn a slow-but-fine load into a
// refusal; only an explicit cancellation ends the wait early.
func TestEnforceBudgetOutlivesCallerDeadline(t *testing.T) {
	c := newChecker()
	c.warn = func(string, ...any) {}
	c.enforceBudget = 2 * time.Second
	c.load = func(context.Context, *sqlx.DB, Target, string) (snapshot, error) {
		time.Sleep(80 * time.Millisecond)
		return snapshot{member: true, role: "owner"}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	d := c.evaluate(ctx, nil, "user", Target{InstanceID: "inst"}, "path", Enforce, false, nil, false).decision("user")
	if ctx.Err() == nil {
		t.Fatal("test did not outlive the caller deadline")
	}
	if !d.Allowed || d.Unavailable || !d.Known {
		t.Fatalf("caller deadline cut the enforce budget short: %+v", d)
	}

	// Cancellation still ends it at once, as an outage and never as a grant.
	c = newChecker()
	c.warn = func(string, ...any) {}
	release := make(chan struct{})
	defer close(release)
	entered := make(chan struct{})
	c.load = func(context.Context, *sqlx.DB, Target, string) (snapshot, error) {
		close(entered)
		<-release
		return snapshot{member: true, role: "owner"}, nil
	}
	cancelled, stop := context.WithCancel(context.Background())
	go func() { <-entered; stop() }()
	began := time.Now()
	d = c.evaluate(cancelled, nil, "user", Target{InstanceID: "inst"}, "path", Enforce, false, nil, false).decision("user")
	if d.Allowed || !d.Unavailable || time.Since(began) > time.Second {
		t.Fatalf("cancelled caller: %+v after %s", d, time.Since(began))
	}
}

func TestDecisionFromIsBoundToUserAndInstance(t *testing.T) {
	d := Decision{UserID: "user-a", InstanceID: "inst-a", OrgID: "org", Known: true, Allowed: true, Mode: Enforce, Perms: access.Set{"agents.read": {}}}
	ctx := WithDecision(context.Background(), d)
	tests := []struct {
		name, user, instance string
		ok                   bool
	}{
		{"same user and instance", "user-a", "inst-a", true},
		{"another user", "user-b", "inst-a", false},
		{"another instance", "user-a", "inst-b", false},
		{"both differ", "user-b", "inst-b", false},
		{"empty user", "", "inst-a", false},
		{"empty instance", "user-a", "", false},
		{"case is not identity", "USER-A", "inst-a", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := DecisionFrom(ctx, tt.user, tt.instance)
			if ok != tt.ok {
				t.Fatalf("ok=%v want %v", ok, tt.ok)
			}
			if !ok && (got.Allowed || got.Known || got.Perms != nil || got.UserID != "") {
				t.Fatalf("a mismatch returned part of someone else's decision: %+v", got)
			}
			if ok && (!got.Perms.Has("agents.read") || got.OrgID != "org") {
				t.Fatalf("decision lost: %+v", got)
			}
		})
	}
	if _, ok := DecisionFrom(context.Background(), "user-a", "inst-a"); ok {
		t.Fatal("decision from an empty context")
	}
	// A decision with no user binds to nobody, including "nobody".
	if _, ok := DecisionFrom(WithDecision(context.Background(), Decision{Allowed: true}), "", ""); ok {
		t.Fatal("empty decision matched an empty user")
	}
	// A standalone gateway has no instance; the user still binds.
	standaloneCtx := WithDecision(context.Background(), Decision{UserID: "user-a", Allowed: true, Mode: Off})
	if _, ok := DecisionFrom(standaloneCtx, "user-a", ""); !ok {
		t.Fatal("standalone decision lost")
	}
	if _, ok := DecisionFrom(standaloneCtx, "user-a", "inst-a"); ok {
		t.Fatal("standalone decision used on an instance")
	}
	// Two empty instances are not a match while anything is being checked: a
	// decision made for no instance authorizes no request.
	for _, mode := range []Mode{Shadow, Enforce, ""} {
		noInstance := WithDecision(context.Background(), Decision{UserID: "user-a", Allowed: true, Known: true, Mode: mode, Perms: access.Set{"agents.read": {}}})
		if got, ok := DecisionFrom(noInstance, "user-a", ""); ok || got.Allowed || got.Perms != nil {
			t.Fatalf("mode %q: a decision with no instance matched a request with no instance: %+v", mode, got)
		}
	}
}

type recorded struct {
	counts map[[4]string]int
	warns  []map[string]any
	fails  []map[string]any
}

func testRecorder() (*recorder, *recorded, *time.Time) {
	r, out, now := newRecorder(), &recorded{counts: map[[4]string]int{}}, time.Now()
	r.now = func() time.Time { return now }
	r.count = func(identifier, state, outcome, mode string) {
		out.counts[[4]string{identifier, state, outcome, mode}]++
	}
	row := func(message string, fields []any) map[string]any {
		m := map[string]any{"message": message}
		for i := 0; i+1 < len(fields); i += 2 {
			m[fields[i].(string)] = fields[i+1]
		}
		return m
	}
	r.warn = func(message string, fields ...any) { out.warns = append(out.warns, row(message, fields)) }
	r.fail = func(message string, fields ...any) { out.fails = append(out.fails, row(message, fields)) }
	return r, out, &now
}

func TestRecordKeepsThreeStatesApart(t *testing.T) {
	const proc = "/everstack.agents.v1.AgentService/DeleteAgent"
	viewer := access.Set{}
	for _, p := range access.BuiltinPermissions("viewer") {
		viewer[p] = struct{}{}
	}
	known := Decision{UserID: "local-id", PlatformUserID: "platform-id", OrgID: "org", InstanceID: "inst", WorkspaceID: "ws", Role: "viewer", Perms: viewer, Known: true, Allowed: true, Mode: Shadow}
	enforced := known
	enforced.Mode = Enforce
	refused := enforced
	refused.Allowed = false
	tests := []struct {
		name       string
		d          Decision
		ok         bool
		permission string
		state      State
		permitted  bool
		count      [4]string
		warn, fail string
	}{
		{"no decision", Decision{}, false, "agents.delete", StateMissing, false, [4]string{proc, "missing", "none", "unknown"}, "", "access check: no decision on a managed human request"},
		{"shadow cache miss", Decision{UserID: "local-id", InstanceID: "inst", Allowed: true, Mode: Shadow}, true, "agents.delete", StateUnknown, false, [4]string{proc, "unknown", "none", "shadow"}, "", ""},
		{"enforce outage", Decision{UserID: "local-id", InstanceID: "inst", Unavailable: true, Mode: Enforce}, true, "agents.delete", StateUnknown, false, [4]string{proc, "unknown", "unavailable", "enforce"}, "", ""},
		{"known and held", known, true, "agents.read", StateKnown, true, [4]string{proc, "known", "allow", "shadow"}, "", ""},
		{"known, nothing needed", known, true, "", StateKnown, true, [4]string{proc, "known", "allow", "shadow"}, "", ""},
		{"shadow would deny", known, true, "agents.delete", StateKnown, false, [4]string{proc, "known", "would_deny", "shadow"}, "access check: user would be denied", ""},
		{"enforce denies", enforced, true, "agents.delete", StateKnown, false, [4]string{proc, "known", "deny", "enforce"}, "access check: user denied", ""},
		// A person the entry check refused is never permitted: not for a
		// permission the stale set happens to hold, and not for "nothing".
		{"refused, nothing needed", refused, true, "", StateKnown, false, [4]string{proc, "known", "deny", "enforce"}, "access check: user denied", ""},
		{"refused, permission in the set", refused, true, "agents.read", StateKnown, false, [4]string{proc, "known", "deny", "enforce"}, "access check: user denied", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, out, _ := testRecorder()
			state, permitted := r.record(tt.d, tt.ok, proc, tt.permission)
			if state != tt.state || permitted != tt.permitted {
				t.Fatalf("state=%s permitted=%v", state, permitted)
			}
			if len(out.counts) != 1 || out.counts[tt.count] != 1 {
				t.Fatalf("counts=%v want %v", out.counts, tt.count)
			}
			if (tt.warn == "") != (len(out.warns) == 0) || (tt.fail == "") != (len(out.fails) == 0) {
				t.Fatalf("warns=%v fails=%v", out.warns, out.fails)
			}
			if tt.fail != "" && (out.fails[0]["message"] != tt.fail || out.fails[0]["identifier"] != proc) {
				t.Fatalf("error log=%v", out.fails[0])
			}
			if tt.warn != "" {
				row := out.warns[0]
				for k, v := range map[string]any{"message": tt.warn, "identifier": proc, "permission": tt.permission, "organization_id": "org", "instance_id": "inst", "workspace_id": "ws", "user_id": "platform-id", "role": "viewer", "mode": string(tt.d.Mode)} {
					if row[k] != v {
						t.Fatalf("log %s=%v want %v", k, row[k], v)
					}
				}
				for k, v := range row {
					if v == "local-id" || k == "email" || k == "token" || k == "cookie" || k == "key" {
						t.Fatalf("log carries a presented identifier or secret: %s=%v", k, v)
					}
				}
			}
		})
	}
}

func TestRecordCountsEveryCheckAndLogsOncePerPeriod(t *testing.T) {
	r, out, now := testRecorder()
	d := Decision{PlatformUserID: "u", OrgID: "org", InstanceID: "inst", Role: "viewer", Known: true, Allowed: true, Mode: Shadow, Perms: access.Set{"agents.read": {}}}
	for i := 0; i < 50; i++ {
		r.record(d, true, "proc", "agents.write")
		r.record(Decision{}, false, "proc", "agents.write")
		r.record(Decision{Mode: Shadow, Allowed: true}, true, "proc", "agents.write")
	}
	if out.counts[[4]string{"proc", "known", "would_deny", "shadow"}] != 50 || out.counts[[4]string{"proc", "missing", "none", "unknown"}] != 50 || out.counts[[4]string{"proc", "unknown", "none", "shadow"}] != 50 {
		t.Fatalf("every check must be counted: %v", out.counts)
	}
	if len(out.warns) != 1 || len(out.fails) != 1 {
		t.Fatalf("warns=%d fails=%d, want one each per period", len(out.warns), len(out.fails))
	}
	r.record(d, true, "other-proc", "agents.write")
	r.record(d, true, "proc", "agents.delete")
	if len(out.warns) != 3 {
		t.Fatal("identifier and permission are logged independently")
	}
	*now = now.Add(31 * time.Second)
	r.record(d, true, "proc", "agents.write")
	if len(out.warns) != 4 {
		t.Fatal("a new period logs again")
	}
	// A caller that passes raw paths cannot grow the label set without bound.
	for i := 0; i < maxCheckIdentifiers+100; i++ {
		r.record(d, true, "/raw/"+time.Duration(i).String(), "agents.read")
	}
	if len(r.identifiers) > maxCheckIdentifiers || out.counts[[4]string{"other", "known", "allow", "shadow"}] == 0 {
		t.Fatalf("identifiers=%d", len(r.identifiers))
	}
	if len(r.logged) > maxWarnings {
		t.Fatalf("log ledger=%d", len(r.logged))
	}
}

func TestStandaloneDecisionNeverEnforces(t *testing.T) {
	t.Setenv("EVS_PLATFORM_DSN", "")
	c, calls, _ := testChecker(snapshot{}, nil)
	d := c.evaluate(context.Background(), nil, "user", Target{}, "standalone", Enforce, false, nil, false).decision("user")
	if !d.Allowed || d.Enforcing() || d.Mode != Off || d.Known || calls.Load() != 0 {
		t.Fatalf("standalone: %+v", d)
	}
	if c.effectiveMode(context.Background(), nil, Target{}, Enforce) != Off {
		t.Fatal("standalone gateway reports a checking mode")
	}
}
