package entryaccess

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

func TestStrongestModeMatrix(t *testing.T) {
	// floor x organization setting. Off as the floor is the kill switch.
	tests := []struct{ floor, org, want Mode }{
		{Off, "", Off}, {Off, Shadow, Off}, {Off, Enforce, Off},
		{Shadow, "", Shadow}, {Shadow, Shadow, Shadow}, {Shadow, Enforce, Enforce},
		{Enforce, "", Enforce}, {Enforce, Shadow, Enforce}, {Enforce, Enforce, Enforce},
		// An organization can never switch checks off, whatever is stored.
		{Shadow, Off, Shadow}, {Enforce, Off, Enforce},
	}
	for _, tt := range tests {
		if got := strongest(tt.floor, tt.org); got != tt.want {
			t.Errorf("floor=%q org=%q = %q, want %q", tt.floor, tt.org, got, tt.want)
		}
	}
	for value, want := range map[string]Mode{"": "", "shadow": Shadow, "enforce": Enforce, " ENFORCE ": Enforce, "off": "", "typo": "", "enforced": ""} {
		if got := parseOrgMode(value); got != want {
			t.Errorf("stored %q = %q, want %q", value, got, want)
		}
	}
}

// modeChecker has a real (unused) pool pointer, so the organization lookup
// runs, and counts both kinds of read.
func modeChecker(s snapshot, orgMode func(Target) (string, Mode, error)) (*checker, *sqlx.DB, *atomic.Int64, *atomic.Int64) {
	c, loads, _ := testChecker(s, nil)
	modeReads := &atomic.Int64{}
	c.note = func(string, ...any) {}
	c.loadMode = func(_ context.Context, _ *sqlx.DB, target Target) (string, Mode, error) {
		modeReads.Add(1)
		return orgMode(target)
	}
	return c, new(sqlx.DB), loads, modeReads
}

var excludedMember = snapshot{member: true, role: "member", organizationID: "org", workspaceID: "ws", bindings: []access.Binding{{BuiltinRole: "org_role"}}, exclusions: []access.Exclusion{{UserID: "user"}}}

func TestEffectiveModeFloorAndOrganization(t *testing.T) {
	target := Target{OrganizationID: "org", InstanceID: "inst"}
	for _, floor := range []Mode{Off, Shadow, Enforce} {
		for _, org := range []Mode{"", Shadow, Enforce} {
			t.Run(fmt.Sprintf("floor=%s/org=%q", floor, org), func(t *testing.T) {
				c, db, loads, modeReads := modeChecker(excludedMember, func(Target) (string, Mode, error) { return "org", org, nil })
				want := strongest(floor, org)
				if got := c.effectiveMode(context.Background(), db, target, floor); got != want {
					t.Fatalf("effective=%s want %s", got, want)
				}
				// A person the policy refuses is only refused when enforcing.
				d := c.evaluate(context.Background(), db, "user", target, "path", floor, false, nil, false).decision("user")
				joinLoads(c)
				if d.Mode != want || d.Enforcing() != (want == Enforce) || d.Allowed != (want != Enforce) {
					t.Fatalf("decision=%+v want mode %s", d, want)
				}
				if want == Enforce && (!d.Known || d.Unavailable) {
					t.Fatalf("enforce must block for the answer: %+v", d)
				}
				if c.allowed(context.Background(), db, "user", target, "path", floor) != (want != Enforce) {
					t.Fatal("Allowed disagrees with the effective mode")
				}
				joinLoads(c)
				// Off does no work at all. Enforce as the floor needs no lookup.
				if floor == Off && (loads.Load() != 0 || modeReads.Load() != 0) {
					t.Fatal("kill switch did work")
				}
				if floor == Enforce && modeReads.Load() != 0 {
					t.Fatal("enforce floor read the organization setting")
				}
				if floor == Shadow && modeReads.Load() != 1 {
					t.Fatalf("organization reads=%d, want one cached read", modeReads.Load())
				}
			})
		}
	}
}

// The organization whose setting applies is the target's. Nothing a request
// can put in the context changes which organization is asked about.
func TestModeOrganizationComesFromTheTargetOnly(t *testing.T) {
	var asked []Target
	var mu sync.Mutex
	c, db, _, _ := modeChecker(excludedMember, func(target Target) (string, Mode, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, target)
		if target.OrganizationID == "enforcing-org" {
			return target.OrganizationID, Enforce, nil
		}
		return target.OrganizationID, "", nil
	})
	// Context claims of every kind point at the enforcing organization.
	ctx := tenant.WithConfig(context.Background(), &tenant.Config{OrganizationID: "enforcing-org", OrgSlug: "enforcing", InstanceID: "enforcing-inst"})
	ctx = contextkeys.WithRequestInstanceScope(ctx, contextkeys.RequestInstanceScope{OrganizationID: "enforcing-org", InstanceID: "enforcing-inst"})
	ctx = WithTarget(ctx, Target{OrganizationID: "enforcing-org", InstanceID: "enforcing-inst"})
	ctx = WithTargetResolver(ctx, "enforcing.example", func(context.Context) (Target, error) {
		t.Error("resolver used although the target names its instance")
		return Target{OrganizationID: "enforcing-org", InstanceID: "enforcing-inst"}, nil
	})
	passed := Target{OrganizationID: "quiet-org", InstanceID: "quiet-inst"}
	if got := c.effectiveMode(ctx, db, passed, Shadow); got != Shadow {
		t.Fatalf("mode=%s: taken from the context, not the target", got)
	}
	if len(asked) != 1 || asked[0] != passed {
		t.Fatalf("asked about %+v, want only %+v", asked, passed)
	}
	// And the reverse: an enforcing target stays enforcing under quiet claims.
	quiet := tenant.WithConfig(context.Background(), &tenant.Config{OrganizationID: "quiet-org", InstanceID: "quiet-inst"})
	if got := c.effectiveMode(quiet, db, Target{OrganizationID: "enforcing-org", InstanceID: "enforcing-inst"}, Shadow); got != Enforce {
		t.Fatalf("mode=%s: an enforcing target was downgraded by context", got)
	}
}

func TestLoadOrgModeUsesTargetOrgElseTenantConfig(t *testing.T) {
	const modeQuery = `SELECT COALESCE\(to_jsonb\(o\) ->> 'access_enforcement',''\) FROM everstack.organizations o WHERE o.id=\$1::uuid`
	t.Run("target organization", func(t *testing.T) {
		db, m := mockStore(t)
		m.ExpectQuery(modeQuery).WithArgs(testOrg).WillReturnRows(sqlmock.NewRows([]string{"mode"}).AddRow("enforce"))
		org, mode, err := loadOrgMode(context.Background(), db, Target{OrganizationID: testOrg, InstanceID: "instance"})
		if err != nil || org != testOrg || mode != Enforce {
			t.Fatalf("org=%s mode=%q err=%v", org, mode, err)
		}
	})
	t.Run("instance row", func(t *testing.T) {
		db, m := mockStore(t)
		m.ExpectQuery("SELECT tc.organization_id::text").WithArgs("instance", "configured-slug").WillReturnRows(sqlmock.NewRows([]string{"org"}).AddRow(testOrg))
		m.ExpectQuery(modeQuery).WithArgs(testOrg).WillReturnRows(sqlmock.NewRows([]string{"mode"}).AddRow("shadow"))
		org, mode, err := loadOrgMode(context.Background(), db, Target{OrganizationSlug: "configured-slug", InstanceID: "instance"})
		if err != nil || org != testOrg || mode != Shadow {
			t.Fatalf("org=%s mode=%q err=%v", org, mode, err)
		}
	})
	t.Run("null inherits", func(t *testing.T) {
		db, m := mockStore(t)
		m.ExpectQuery(modeQuery).WithArgs(testOrg).WillReturnRows(sqlmock.NewRows([]string{"mode"}).AddRow(""))
		if _, mode, err := loadOrgMode(context.Background(), db, Target{OrganizationID: testOrg, InstanceID: "instance"}); err != nil || mode != "" {
			t.Fatalf("mode=%q err=%v", mode, err)
		}
	})
	t.Run("stored off is not a kill switch", func(t *testing.T) {
		db, m := mockStore(t)
		m.ExpectQuery(modeQuery).WithArgs(testOrg).WillReturnRows(sqlmock.NewRows([]string{"mode"}).AddRow("off"))
		if _, mode, err := loadOrgMode(context.Background(), db, Target{OrganizationID: testOrg, InstanceID: "instance"}); err != nil || mode != "" {
			t.Fatalf("mode=%q err=%v", mode, err)
		}
	})
	t.Run("no instance row", func(t *testing.T) {
		db, m := mockStore(t)
		m.ExpectQuery("SELECT tc.organization_id::text").WithArgs("instance", "").WillReturnError(sql.ErrNoRows)
		if org, mode, err := loadOrgMode(context.Background(), db, Target{InstanceID: "instance"}); err != nil || org != "" || mode != "" {
			t.Fatalf("org=%q mode=%q err=%v", org, mode, err)
		}
	})
	t.Run("no organization row", func(t *testing.T) {
		db, m := mockStore(t)
		m.ExpectQuery(modeQuery).WithArgs(testOrg).WillReturnError(sql.ErrNoRows)
		if _, mode, err := loadOrgMode(context.Background(), db, Target{OrganizationID: testOrg}); err != nil || mode != "" {
			t.Fatalf("mode=%q err=%v", mode, err)
		}
	})
	t.Run("non-UUID organization is never cast", func(t *testing.T) {
		db, _ := mockStore(t) // any query would fail the test
		if _, mode, err := loadOrgMode(context.Background(), db, Target{OrganizationID: "org'; DROP", InstanceID: "instance"}); err != nil || mode != "" {
			t.Fatalf("mode=%q err=%v", mode, err)
		}
	})
	t.Run("no target", func(t *testing.T) {
		db, _ := mockStore(t)
		if org, mode, err := loadOrgMode(context.Background(), db, Target{}); err != nil || org != "" || mode != "" {
			t.Fatalf("org=%q mode=%q err=%v", org, mode, err)
		}
	})
	t.Run("store error is an error", func(t *testing.T) {
		db, m := mockStore(t)
		m.ExpectQuery(modeQuery).WithArgs(testOrg).WillReturnError(errors.New("connection reset"))
		if _, mode, err := loadOrgMode(context.Background(), db, Target{OrganizationID: testOrg}); err == nil || mode != "" {
			t.Fatalf("mode=%q err=%v", mode, err)
		}
		if _, _, err := loadOrgMode(context.Background(), nil, Target{OrganizationID: testOrg}); err == nil {
			t.Fatal("nil pool read as a setting")
		}
	})
}

// A gateway that rolls before the services migration has no column to read.
// That is "inherit", exactly like a null, and never an error or a refusal.
func TestMissingEnforcementColumnInherits(t *testing.T) {
	db, m := mockStore(t)
	m.MatchExpectationsInOrder(false)
	undefined := &pgconn.PgError{Code: "42703", Message: `column o.access_enforcement does not exist`}
	m.ExpectQuery("FROM everstack.organizations o WHERE o.id").WithArgs(testOrg).WillReturnError(undefined)
	org, mode, err := loadOrgMode(context.Background(), db, Target{OrganizationID: testOrg, InstanceID: "instance"})
	if err != nil || org != testOrg || mode != "" {
		t.Fatalf("org=%s mode=%q err=%v, want inherit", org, mode, err)
	}
	// End to end under the default floor: the member is admitted as today,
	// and the setting read is not treated as a failure (it is cached).
	m.ExpectQuery("FROM everstack.organizations o WHERE o.id").WithArgs(testOrg).WillReturnError(undefined)
	m.ExpectBegin()
	expectMember(m, "owner")
	m.ExpectCommit()
	c := newChecker()
	c.warn = func(string, ...any) { t.Error("a missing column must not warn about anyone") }
	notes := 0
	c.note = func(string, ...any) { notes++ }
	target := Target{OrganizationID: testOrg, InstanceID: "instance"}
	for i := 0; i < 3; i++ {
		d := c.evaluate(context.Background(), db, testUser, target, "test", Shadow, false, nil, false).decision(testUser)
		joinLoads(c)
		if !d.Allowed || d.Mode != Shadow || d.Unavailable {
			t.Fatalf("missing column changed the response: %+v", d)
		}
	}
	if notes != 0 {
		t.Fatalf("missing column reported as a failed lookup %d times", notes)
	}
	// Any other undefined-object error is a real failure, not "inherit".
	db, m = mockStore(t)
	m.ExpectQuery("FROM everstack.organizations o WHERE o.id").WithArgs(testOrg).WillReturnError(&pgconn.PgError{Code: "42P01", Message: `relation "everstack.organizations" does not exist`})
	if _, _, err := loadOrgMode(context.Background(), db, Target{OrganizationID: testOrg}); err == nil {
		t.Fatal("a missing organizations table read as inherit")
	}
}

// While the floor is shadow and nothing is known to enforce, a failed
// organization lookup changes nothing: the request proceeds as before.
func TestModeLookupFailureUnderShadowFloorProceeds(t *testing.T) {
	failing := errors.New("connection refused")
	for name, s := range map[string]snapshot{"owner": {member: true, role: "owner"}, "refused by policy": excludedMember, "non-member": {}} {
		t.Run(name, func(t *testing.T) {
			c, db, _, modeReads := modeChecker(s, func(Target) (string, Mode, error) { return "", "", failing })
			withList(t, c, db, listOf(nil))
			now := time.Now()
			c.now = func() time.Time { return now }
			target := Target{OrganizationID: "org", InstanceID: "inst"}
			for i := 0; i < 5; i++ {
				d := c.evaluate(context.Background(), db, "user", target, "path", Shadow, false, nil, false).decision("user")
				joinLoads(c)
				if !d.Allowed || d.Unavailable || d.Mode != Shadow {
					t.Fatalf("a failed mode lookup changed the response: %+v", d)
				}
				if !c.allowed(context.Background(), db, "user", target, "path", Shadow) {
					t.Fatal("Allowed denied on a failed mode lookup")
				}
				joinLoads(c)
			}
			if modeReads.Load() != 1 {
				t.Fatalf("mode reads=%d: a failing store was asked on every request", modeReads.Load())
			}
			now = now.Add(modeRetryAfter)
			c.effectiveMode(context.Background(), db, target, Shadow)
			if modeReads.Load() != 2 {
				t.Fatalf("mode reads=%d: the lookup was not retried after the pause", modeReads.Load())
			}
		})
	}
}

// A slow lookup costs the first caller the budget and no more, and never
// consumes or cancels the caller's own context.
func TestSlowModeLookupFallsBackWithinBudget(t *testing.T) {
	release := make(chan struct{})
	c, db, _, _ := modeChecker(snapshot{member: true, role: "owner"}, nil)
	withList(t, c, db, listOf(nil))
	c.modeBudget = 30 * time.Millisecond
	c.loadMode = func(ctx context.Context, _ *sqlx.DB, _ Target) (string, Mode, error) {
		select {
		case <-release:
			return "org", "", nil
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	}
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := time.Now()
	if !c.allowed(ctx, db, "user", Target{OrganizationID: "org", InstanceID: "inst"}, "path", Shadow) {
		t.Fatal("slow mode lookup denied under a shadow floor")
	}
	if waited := time.Since(started); waited > time.Second || ctx.Err() != nil {
		t.Fatalf("waited %s past the budget", waited)
	}
	joinLoads(c)
}

// A store slower than one request's patience still fills the cache: the read
// outlives the caller that started it, so the next request sees the setting.
func TestSlowModeReadStillFillsTheCache(t *testing.T) {
	c, db, _, modeReads := modeChecker(excludedMember, nil)
	withList(t, c, db, listOf(nil))
	c.modeBudget, c.modeReadBudget = 20*time.Millisecond, 5*time.Second
	c.loadMode = func(ctx context.Context, _ *sqlx.DB, _ Target) (string, Mode, error) {
		modeReads.Add(1)
		select {
		case <-time.After(80 * time.Millisecond):
			return "org", Enforce, nil
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	}
	target := Target{OrganizationID: "org", InstanceID: "inst"}
	if c.effectiveMode(context.Background(), db, target, Shadow) != Shadow {
		t.Fatal("the first caller waited past its budget")
	}
	deadline := time.Now().Add(2 * time.Second)
	for c.effectiveMode(context.Background(), db, target, Shadow) != Enforce {
		if time.Now().After(deadline) {
			t.Fatal("a slow read never filled the cache: the organization stayed at the floor")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if modeReads.Load() != 1 {
		t.Fatalf("mode reads=%d, want the one slow read", modeReads.Load())
	}
}

// The asymmetry that keeps a blip from opening an enforcing organization: a
// failed read never lowers a setting that was read successfully before.
func TestLastKnownEnforceSurvivesFailedRefresh(t *testing.T) {
	var fail atomic.Bool
	var stored atomic.Value
	stored.Store(Enforce)
	c, db, _, modeReads := modeChecker(excludedMember, func(Target) (string, Mode, error) {
		if fail.Load() {
			return "", "", errors.New("connection refused")
		}
		return "org", stored.Load().(Mode), nil
	})
	now := time.Now()
	c.now = func() time.Time { return now }
	target := Target{OrganizationID: "org", InstanceID: "inst"}
	mode := func() Mode { return c.effectiveMode(context.Background(), db, target, Shadow) }
	if mode() != Enforce {
		t.Fatal("enforcing organization not enforced")
	}
	fail.Store(true)
	for i := 0; i < 4; i++ {
		now = now.Add(31 * time.Second)
		if mode() != Enforce {
			t.Fatalf("failed refresh %d downgraded an enforcing organization", i)
		}
		if c.allowed(context.Background(), db, "user", target, "path", Shadow) {
			t.Fatal("refused person admitted during a failed refresh")
		}
	}
	if modeReads.Load() != 5 {
		t.Fatalf("mode reads=%d", modeReads.Load())
	}
	// Within the retry pause the store is left alone and the answer holds.
	if mode() != Enforce || modeReads.Load() != 5 {
		t.Fatal("retry pause not honoured")
	}
	// Rollback is a successful read: it takes effect at the next refresh.
	fail.Store(false)
	stored.Store(Mode(""))
	now = now.Add(31 * time.Second)
	if mode() != Shadow {
		t.Fatal("rollback to inherit did not take effect")
	}
	if !c.allowed(context.Background(), db, "user", target, "path", Shadow) {
		t.Fatal("shadow denied after rollback")
	}
	joinLoads(c)
}

func TestOrganizationSettingIsCachedThirtySecondsPerTarget(t *testing.T) {
	settings := map[string]Mode{"org-a": Enforce, "org-b": ""}
	var mu sync.Mutex
	c, db, _, modeReads := modeChecker(excludedMember, func(target Target) (string, Mode, error) {
		mu.Lock()
		defer mu.Unlock()
		return target.OrganizationID, settings[target.OrganizationID], nil
	})
	now := time.Now()
	c.now = func() time.Time { return now }
	a, b := Target{OrganizationID: "org-a", InstanceID: "inst-a"}, Target{OrganizationID: "org-b", InstanceID: "inst-b"}
	for i := 0; i < 20; i++ {
		// One organization enforcing never changes another's response.
		if c.allowed(context.Background(), db, "user", a, "path", Shadow) {
			t.Fatal("enforcing organization admitted a refused person")
		}
		if !c.allowed(context.Background(), db, "user", b, "path", Shadow) {
			t.Fatal("a quiet organization was enforced")
		}
		joinLoads(c)
	}
	if modeReads.Load() != 2 {
		t.Fatalf("mode reads=%d, want one per target", modeReads.Load())
	}
	// A change is picked up after the cache period, without a restart.
	mu.Lock()
	settings["org-a"], settings["org-b"] = "", Enforce
	mu.Unlock()
	if c.effectiveMode(context.Background(), db, a, Shadow) != Enforce {
		t.Fatal("setting changed inside the cache period")
	}
	now = now.Add(31 * time.Second)
	if c.effectiveMode(context.Background(), db, a, Shadow) != Shadow || c.effectiveMode(context.Background(), db, b, Shadow) != Enforce {
		t.Fatal("setting change not picked up after the cache period")
	}
}

func TestConcurrentModeLookupsShareOneRead(t *testing.T) {
	release := make(chan struct{})
	c, db, _, modeReads := modeChecker(snapshot{member: true, role: "owner"}, func(Target) (string, Mode, error) {
		<-release
		return "org", Enforce, nil
	})
	c.modeBudget = 5 * time.Second
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if c.effectiveMode(context.Background(), db, Target{OrganizationID: "org", InstanceID: "inst"}, Shadow) != Enforce {
				t.Error("waiter missed the shared read")
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if modeReads.Load() != 1 {
		t.Fatalf("mode reads=%d", modeReads.Load())
	}
}

// The host-resolved branch has no instance until its resolver runs. To learn
// the organization the resolver now runs before the mode is chosen, so an
// enforcing organization is enforced on this branch too.
func TestResolverBranchResolvesOrganizationBeforeMode(t *testing.T) {
	resolved := Target{OrganizationID: "org", InstanceID: "inst"}
	c, db, _, _ := modeChecker(excludedMember, func(target Target) (string, Mode, error) {
		if target != resolved {
			t.Errorf("asked about %+v", target)
		}
		return "org", Enforce, nil
	})
	ctx := WithTargetResolver(context.Background(), "inst.example", func(context.Context) (Target, error) { return resolved, nil })
	d := c.evaluate(ctx, db, "user", Target{}, "local_session", Shadow, false, nil, false).decision("user")
	if d.Allowed || !d.Enforcing() || !d.Known || d.Unavailable || d.InstanceID != "inst" || d.OrgID != "org" {
		t.Fatalf("enforcing organization not enforced on the host-resolved branch: %+v", d)
	}

	// Under shadow the decision still names the resolved instance, so it
	// binds to the request even before the snapshot has loaded.
	c, db, _, _ = modeChecker(excludedMember, func(Target) (string, Mode, error) { return "org", "", nil })
	d = c.evaluate(ctx, db, "user", Target{}, "local_session", Shadow, false, nil, false).decision("user")
	joinLoads(c)
	if !d.Allowed || d.Known || d.InstanceID != "inst" || d.OrgID != "org" {
		t.Fatalf("shadow miss on the host-resolved branch: %+v", d)
	}
	if _, ok := DecisionFrom(WithDecision(ctx, d), "user", "inst"); !ok {
		t.Fatal("unknown decision does not bind to its resolved instance")
	}
}

func TestResolverBranchUnknownHostsAreNotStoredOrStarved(t *testing.T) {
	c, db, loads, modeReads := modeChecker(snapshot{}, func(Target) (string, Mode, error) { return "", "", nil })
	var notes atomic.Int64
	c.note = func(string, ...any) { notes.Add(1) }
	for i := 0; i < 5000; i++ {
		ctx := WithTargetResolver(context.Background(), fmt.Sprintf("rnd%d.example", i), func(context.Context) (Target, error) { return Target{}, sql.ErrNoRows })
		if !c.allowed(ctx, db, "user", Target{}, "local_session", Shadow) {
			t.Fatal("unknown host denied under shadow")
		}
	}
	joinLoads(c)
	if len(c.modes) != 0 || len(c.hosts) != 0 || modeReads.Load() != 0 || loads.Load() != 0 {
		t.Fatalf("random hosts stored %d mode entries, %d host entries, %d mode reads, %d policy loads", len(c.modes), len(c.hosts), modeReads.Load(), loads.Load())
	}
	if notes.Load() != 0 {
		t.Fatalf("an unknown host is an answer, not a failed lookup (%d notes)", notes.Load())
	}
	// A crafted Host that makes the resolver fail fast cannot pause lookups.
	bad := WithTargetResolver(context.Background(), ".", func(context.Context) (Target, error) { return Target{}, errors.New("empty host label") })
	for i := 0; i < 10; i++ {
		c.allowed(bad, db, "user", Target{}, "local_session", Shadow)
	}
	joinLoads(c)
	if len(c.resolverModeSlowUntil) != 0 || len(c.modes) != 0 || len(c.hosts) != 0 {
		t.Fatal("a fast resolver error paused or stored host lookups")
	}

	// Hanging host lookups fill only their own pool: a server-resolved
	// target's lookup still runs and still enforces.
	release := make(chan struct{})
	defer close(release)
	c, db, _, _ = modeChecker(excludedMember, func(Target) (string, Mode, error) { return "org", Enforce, nil })
	c.modeBudget = time.Second
	// Let each caller return immediately while its detached lookup waits.
	// Keep the budget immutable until the last loader exits.
	caller, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < maxHostLoads+20; i++ {
		ctx := WithTargetResolver(caller, fmt.Sprintf("slow%d.example", i), func(loadCtx context.Context) (Target, error) {
			select {
			case <-release:
			case <-loadCtx.Done():
			}
			return Target{}, loadCtx.Err()
		})
		c.effectiveMode(ctx, db, Target{}, Shadow)
	}
	c.mu.Lock()
	active := c.hostLoads
	c.mu.Unlock()
	if active != maxHostLoads {
		t.Fatalf("wanted a full resolver pool, got %d host lookups", active)
	}
	if c.effectiveMode(context.Background(), db, Target{OrganizationID: "org", InstanceID: "inst"}, Shadow) != Enforce {
		t.Fatal("host lookups starved a server-resolved target")
	}
}

// A hanging store on the host-resolved branch costs one budget, then lookups
// on that branch pause instead of adding the budget to every request.
func TestResolverBranchPausesAfterTimeout(t *testing.T) {
	c, db, _, _ := modeChecker(snapshot{}, func(Target) (string, Mode, error) { return "", "", nil })
	withList(t, c, db, listOf(nil))
	c.modeBudget = 20 * time.Millisecond
	var resolves atomic.Int64
	hang := func(key string) context.Context {
		return WithTargetResolver(context.Background(), key, func(loadCtx context.Context) (Target, error) {
			resolves.Add(1)
			<-loadCtx.Done()
			return Target{}, loadCtx.Err()
		})
	}
	if c.effectiveMode(hang("a.example"), db, Target{}, Shadow) != Shadow {
		t.Fatal("hanging lookup did not inherit the floor")
	}
	// Let the detached lookup record its timeout.
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		paused := len(c.resolverModeSlowUntil) == 1 && len(c.hostFlights) == 0
		c.mu.Unlock()
		if paused {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timeout never recorded")
		}
		time.Sleep(time.Millisecond)
	}
	started := time.Now()
	for i := 0; i < 20; i++ {
		c.effectiveMode(hang(fmt.Sprintf("h%d.example", i)), db, Target{}, Shadow)
	}
	if resolves.Load() != 1 || time.Since(started) > 15*time.Millisecond*20 {
		t.Fatalf("resolves=%d in %s: every request paid the budget", resolves.Load(), time.Since(started))
	}
}

func TestModeCacheIsBoundedAndKeepsEnforce(t *testing.T) {
	c := newChecker()
	now := time.Now()
	db := new(sqlx.DB)
	enforcing := modeKey{db: db, target: Target{OrganizationID: "enforcing", InstanceID: "inst"}}
	c.storeMode(enforcing, modeEntry{mode: Enforce, expires: now.Add(30 * time.Second)}, now)
	for i := 0; i < maxModeEntries+500; i++ {
		c.storeMode(modeKey{db: db, target: Target{InstanceID: fmt.Sprint(i)}}, modeEntry{expires: now.Add(30 * time.Second)}, now)
	}
	if len(c.modes) > maxModeEntries {
		t.Fatalf("mode cache=%d", len(c.modes))
	}
	if c.modes[enforcing].mode != Enforce {
		t.Fatal("eviction dropped a last known enforce while other entries remained")
	}
}
