package entryaccess

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/sessionlive"
	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/jmoiron/sqlx"
)

func TestDefaultAndRestrictedDecisions(t *testing.T) {
	for _, role := range []string{"owner", "admin", "member", "viewer", "future_role"} {
		for _, missing := range []bool{false, true} {
			for _, excluded := range []bool{false, true} {
				t.Run(role+"/missing="+boolName(missing)+"/excluded="+boolName(excluded), func(t *testing.T) {
					s := snapshot{member: true, role: role, workspaceID: "workspace", bindings: []access.Binding{{BuiltinRole: "org_role"}}}
					if missing {
						s.workspaceID = ""
					}
					if excluded {
						s.exclusions = []access.Exclusion{{UserID: "user"}}
					}
					got := decide("user", s)
					want := role == "owner" || role == "admin" || (!missing && !excluded)
					if got.allowed != want {
						t.Fatalf("got %+v want allowed=%v", got, want)
					}
				})
			}
		}
	}
	// A stale privileged role must never replace membership.
	if decide("user", snapshot{role: "owner", legacy: true}).allowed {
		t.Fatal("nonmember owner admitted")
	}
}
func boolName(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

func TestExplicitGrantsAreUnionsAndEmptyRoleDenies(t *testing.T) {
	s := snapshot{member: true, role: "member", workspaceID: "a", bindings: []access.Binding{{BuiltinRole: "org_role"}}, exclusions: []access.Exclusion{{UserID: "user"}}}
	s.roles = map[string]access.Role{"custom": {ID: "custom", Permissions: []string{"agents.read", "future.read"}}}
	s.bindings = append(s.bindings, access.Binding{UserID: "user", RoleID: "custom", WorkspaceID: "b"})
	if decide("user", s).allowed {
		t.Fatal("foreign workspace binding applied")
	}
	s.bindings = append(s.bindings, access.Binding{UserID: "user", RoleID: "custom", WorkspaceID: "a"})
	if !decide("user", s).allowed {
		t.Fatal("explicit grant lost to exclusion")
	}
	s.roles["custom"] = access.Role{}
	if decide("user", s).allowed {
		t.Fatal("empty custom role admitted")
	}
}

func testChecker(s snapshot, err error) (*checker, *atomic.Int64, *[]map[string]any) {
	c := newChecker()
	calls := &atomic.Int64{}
	logs := &[]map[string]any{}
	c.load = func(context.Context, *sqlx.DB, Target, string) (snapshot, error) { calls.Add(1); return s, err }
	c.warn = func(message string, fields ...any) {
		row := map[string]any{"message": message}
		for i := 0; i+1 < len(fields); i += 2 {
			row[fields[i].(string)] = fields[i+1]
		}
		*logs = append(*logs, row)
	}
	return c, calls, logs
}
func TestModesAndLogs(t *testing.T) {
	for _, mode := range []Mode{Off, Shadow, Enforce} {
		c, calls, logs := testChecker(snapshot{member: true, role: "member", organizationID: "org", workspaceID: "ws", bindings: []access.Binding{{BuiltinRole: "org_role"}}, exclusions: []access.Exclusion{{UserID: "user"}}}, nil)
		allowed := c.allowed(context.Background(), nil, "user", Target{OrganizationID: "org", InstanceID: "inst"}, "test_path", mode)
		if allowed != (mode != Enforce) {
			t.Fatalf("%s allowed=%v", mode, allowed)
		}
		if mode == Off {
			if calls.Load() != 0 || len(*logs) != 0 {
				t.Fatal("off did work")
			}
			continue
		}
		if mode == Shadow {
			c.allowed(context.Background(), nil, "user", Target{OrganizationID: "org", InstanceID: "inst"}, "test_path", Enforce)
		}
		if len(*logs) != 1 {
			t.Fatalf("logs=%v", *logs)
		}
		row := (*logs)[0]
		for k, v := range map[string]string{"organization_id": "org", "workspace_id": "ws", "user_id": "user", "entry_path": "test_path", "reason": "no_instance_permissions"} {
			if row[k] != v {
				t.Fatalf("log %s=%v", k, row[k])
			}
		}
		for k := range row {
			if k == "email" || k == "token" || k == "cookie" || k == "key" {
				t.Fatalf("sensitive log field %s", k)
			}
		}
	}
}
func TestModeParsingAndEnvPrecedence(t *testing.T) {
	for value, want := range map[string]Mode{"": Shadow, "shadow": Shadow, "off": Off, "enforce": Enforce, "typo": Shadow, "ENFORCE": Enforce, " enforce ": Enforce} {
		if got := ParseMode(value); got != want {
			t.Fatalf("%q = %s", value, got)
		}
	}
	t.Setenv("MF_ACCESS_ENTRY_MODE", "enforce")
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "")
	if modeFromEnv() != Shadow {
		t.Fatal("empty canonical must default shadow")
	}
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "off")
	if modeFromEnv() != Off {
		t.Fatal("canonical must win")
	}
}
func TestCacheBoundAndIsolation(t *testing.T) {
	for _, allow := range []bool{false, true} {
		c, calls, _ := testChecker(snapshot{member: true, role: "member", workspaceID: "ws", legacy: allow}, nil)
		now := time.Now()
		c.now = func() time.Time { return now }
		target := Target{OrganizationID: "org-a", InstanceID: "inst-a"}
		for i := 0; i < 2; i++ {
			if c.allowed(context.Background(), nil, "user-a", target, "path", Enforce) != allow {
				t.Fatal("wrong cached decision")
			}
		}
		if calls.Load() != 1 {
			t.Fatalf("store calls=%d", calls.Load())
		}
		now = now.Add(sessionlive.MaxCacheTTL)
		c.allowed(context.Background(), nil, "user-a", target, "path", Enforce)
		if calls.Load() != 2 {
			t.Fatal("expiry did not re-read")
		}
		c.allowed(context.Background(), nil, "user-b", target, "path", Enforce)
		c.allowed(context.Background(), nil, "user-a", Target{OrganizationID: "org-b", InstanceID: "inst-a"}, "path", Enforce)
		c.allowed(context.Background(), nil, "user-a", Target{OrganizationID: "org-a", InstanceID: "inst-b"}, "path", Enforce)
		if calls.Load() != 5 {
			t.Fatal("cache crossed user/org/instance boundary")
		}
	}
}
func TestLegacyOnceAndErrors(t *testing.T) {
	c, calls, logs := testChecker(snapshot{member: true, legacy: true}, nil)
	for _, user := range []string{"a", "b", "a"} {
		if !c.allowed(context.Background(), nil, user, Target{InstanceID: "inst"}, "path", Enforce) {
			t.Fatal("legacy member denied")
		}
	}
	if calls.Load() != 2 || len(*logs) != 1 {
		t.Fatalf("calls=%d logs=%v", calls.Load(), *logs)
	}
	c, _, _ = testChecker(snapshot{member: true, legacy: true}, errors.New("database failed"))
	if c.allowed(context.Background(), nil, "a", Target{InstanceID: "inst"}, "path", Enforce) {
		t.Fatal("store failure admitted")
	}
	if !c.allowed(context.Background(), nil, "a", Target{InstanceID: "inst"}, "path", Shadow) {
		t.Fatal("store failure changed shadow response")
	}
}
func TestConcurrentRequestsShareRead(t *testing.T) {
	c := newChecker()
	var calls atomic.Int64
	c.warn = func(string, ...any) {}
	c.load = func(context.Context, *sqlx.DB, Target, string) (snapshot, error) {
		calls.Add(1)
		return snapshot{member: true, role: "owner"}, nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !c.allowed(context.Background(), nil, "u", Target{InstanceID: "i"}, "p", Enforce) {
				t.Error("denied")
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("calls=%d", calls.Load())
	}
}

func TestContextTargetNeverUsesClientTenantHints(t *testing.T) {
	ctx := context.Background()
	if FromContext(ctx).InstanceID != "" {
		t.Fatal("standalone context acquired tenant")
	}
	target := Target{OrganizationID: "configured-org", InstanceID: "configured-instance"}
	ctx = WithTarget(ctx, target)
	if FromContext(ctx) != target {
		t.Fatal("private target lost on rejection branch")
	}
}

func TestCacheStartsBeforeStoreRead(t *testing.T) {
	c, _, _ := testChecker(snapshot{member: true, role: "owner"}, nil)
	started := time.Now()
	now := started
	c.now = func() time.Time { return now }
	c.load = func(context.Context, *sqlx.DB, Target, string) (snapshot, error) {
		now = now.Add(5 * time.Second)
		return snapshot{member: true, role: "owner"}, nil
	}
	target := Target{InstanceID: "i"}
	if !c.allowed(context.Background(), nil, "u", target, "p", Enforce) {
		t.Fatal("denied")
	}
	c.mu.Lock()
	expires := c.entries[cacheKey{target: target, userID: "u", path: "p"}].expires
	c.mu.Unlock()
	if expires != started.Add(sessionlive.MaxCacheTTL) {
		t.Fatalf("store latency extended TTL to %s", expires)
	}
}

func TestOverlongSnapshotNeverAdmits(t *testing.T) {
	c, _, _ := testChecker(snapshot{}, nil)
	now := time.Now()
	c.now = func() time.Time { return now }
	c.load = func(ctx context.Context, _ *sqlx.DB, _ Target, _ string) (snapshot, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 5*time.Second {
			t.Error("store snapshot has no bounded deadline")
		}
		now = now.Add(sessionlive.MaxCacheTTL)
		return snapshot{member: true, role: "owner"}, nil
	}
	if c.allowed(context.Background(), nil, "u", Target{InstanceID: "i"}, "p", Enforce) {
		t.Fatal("expired snapshot admitted")
	}
}

func TestCancelledFirstCallerDoesNotPoisonSharedLoad(t *testing.T) {
	c := newChecker()
	c.warn = func(string, ...any) {}
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	c.load = func(ctx context.Context, _ *sqlx.DB, _ Target, _ string) (snapshot, error) {
		calls.Add(1)
		close(started)
		select {
		case <-release:
			return snapshot{member: true, role: "owner"}, nil
		case <-ctx.Done():
			return snapshot{}, ctx.Err()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	target := Target{InstanceID: "instance"}
	first := make(chan bool, 1)
	go func() { first <- c.allowed(ctx, nil, "user", target, "path", Enforce) }()
	<-started
	cancel()
	if <-first {
		t.Fatal("cancelled waiter admitted")
	}
	second := make(chan bool, 1)
	go func() { second <- c.allowed(context.Background(), nil, "user", target, "path", Enforce) }()
	close(release)
	if !<-second || calls.Load() != 1 {
		t.Fatalf("second failed or repeated load: %d", calls.Load())
	}
}

func TestStoreErrorsAreNotCached(t *testing.T) {
	c := newChecker()
	var calls atomic.Int64
	var logs atomic.Int64
	c.warn = func(string, ...any) { logs.Add(1) }
	c.load = func(context.Context, *sqlx.DB, Target, string) (snapshot, error) {
		if calls.Add(1) == 1 {
			return snapshot{}, errors.New("temporary outage")
		}
		return snapshot{member: true, role: "owner"}, nil
	}
	target := Target{InstanceID: "instance"}
	if c.allowed(context.Background(), nil, "user", target, "path", Enforce) {
		t.Fatal("error admitted")
	}
	if !c.allowed(context.Background(), nil, "user", target, "path", Enforce) || calls.Load() != 2 {
		t.Fatal("cached store error")
	}
}

func TestShadowNeverWaitsOrConsumesCallerDeadline(t *testing.T) {
	c := newChecker()
	started, release, logged := make(chan struct{}), make(chan struct{}), make(chan struct{})
	c.warn = func(string, ...any) { close(logged) }
	type key struct{}
	c.load = func(ctx context.Context, _ *sqlx.DB, _ Target, _ string) (snapshot, error) {
		if ctx.Value(key{}) != "kept" {
			t.Error("lost context values")
		}
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			t.Error("shared load inherited caller deadline")
		}
		return snapshot{member: true, role: "member", workspaceID: "ws"}, nil
	}
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), key{}, "kept"), 100*time.Millisecond)
	defer cancel()
	ctx = WithTargetResolver(ctx, "server-host", func(loadCtx context.Context) (Target, error) {
		if loadCtx.Err() != nil {
			t.Error("target lookup inherited cancellation")
		}
		return Target{InstanceID: "instance"}, nil
	})
	deadline, _ := ctx.Deadline()
	returned := make(chan bool, 1)
	go func() { returned <- c.allowed(ctx, nil, "user", Target{}, "path", Shadow) }()
	select {
	case ok := <-returned:
		if !ok || ctx.Err() != nil {
			t.Fatal("shadow changed caller")
		}
	case <-ctx.Done():
		t.Fatal("shadow blocked on store")
	}
	if after, _ := ctx.Deadline(); after != deadline {
		t.Fatal("changed deadline")
	}
	<-started
	<-ctx.Done() // lookup outlives the caller deadline
	select {
	case <-logged:
		t.Fatal("logged before lookup finished")
	default:
	}
	close(release)
	select {
	case <-logged:
	case <-time.After(time.Second):
		t.Fatal("missing background would-deny log")
	}
}

func TestDenialLoggedOncePerKeyAndFill(t *testing.T) {
	c, calls, logs := testChecker(snapshot{}, nil)
	now := time.Now()
	c.now = func() time.Time { return now }
	target := Target{OrganizationID: "org", InstanceID: "instance"}
	for i := 0; i < 100; i++ {
		c.allowed(context.Background(), nil, "user", target, "path", Enforce)
	}
	if calls.Load() != 1 || len(*logs) != 1 {
		t.Fatalf("calls=%d logs=%d", calls.Load(), len(*logs))
	}
	c.allowed(context.Background(), nil, "user", target, "other_path", Enforce)
	if len(*logs) != 2 {
		t.Fatal("paths not independently logged")
	}
	now = now.Add(sessionlive.MaxCacheTTL)
	c.allowed(context.Background(), nil, "user", target, "path", Enforce)
	if len(*logs) != 3 {
		t.Fatal("new cache fill not logged")
	}
}

func TestManagedEmptyTargetAndStandalone(t *testing.T) {
	t.Setenv("EVS_PLATFORM_DSN", "")
	c, calls, _ := testChecker(snapshot{member: true, role: "owner"}, nil)
	if !c.allowed(context.Background(), nil, "user", Target{}, "standalone", Enforce) {
		t.Fatal("standalone denied")
	}
	t.Setenv("EVS_PLATFORM_DSN", "configured-server-side")
	if c.allowed(context.Background(), nil, "user", Target{}, "connect_cli", Enforce) {
		t.Fatal("managed empty target admitted")
	}
	if !c.allowed(context.Background(), nil, "user", Target{}, "cli_handler", Shadow) {
		t.Fatal("shadow denied")
	}
	if calls.Load() != 0 {
		t.Fatal("queried without target")
	}
	// Join the asynchronous shadow load before the test returns.
	c.allowed(context.Background(), nil, "user", Target{}, "cli_handler", Enforce)
}

func TestTenantConfigurationAloneMakesMissingTargetDeny(t *testing.T) {
	t.Setenv("EVS_PLATFORM_DSN", "")
	c, calls, _ := testChecker(snapshot{member: true, role: "owner"}, nil)
	ctx := tenant.WithConfig(context.Background(), &tenant.Config{OrganizationID: "configured-org"})
	if c.allowed(ctx, nil, "user", FromContext(ctx), "cli_handler", Enforce) {
		t.Fatal("tenant-configured gateway admitted without instance")
	}
	if calls.Load() != 0 {
		t.Fatal("queried policy without target")
	}
	// A configured but unavailable platform pool is also managed.
	ctx = WithAuthorizationDB(context.Background(), nil)
	if c.allowed(ctx, nil, "user", Target{}, "connect_cli", Enforce) {
		t.Fatal("unavailable configured platform treated as standalone")
	}
}

func TestShadowDefersSlowTargetResolution(t *testing.T) {
	c := newChecker()
	started, release, logged := make(chan struct{}), make(chan struct{}), make(chan struct{})
	c.warn = func(string, ...any) { close(logged) }
	c.load = func(context.Context, *sqlx.DB, Target, string) (snapshot, error) { return snapshot{}, nil }
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	ctx = WithTargetResolver(ctx, "server-configured-host", func(loadCtx context.Context) (Target, error) {
		close(started)
		select {
		case <-release:
		case <-loadCtx.Done():
			return Target{}, loadCtx.Err()
		}
		return Target{OrganizationID: "org", InstanceID: "instance"}, nil
	})
	returned := make(chan bool, 1)
	go func() { returned <- c.allowed(ctx, nil, "user", Target{}, "local_session", Shadow) }()
	select {
	case allowed := <-returned:
		if !allowed || ctx.Err() != nil {
			t.Fatal("shadow affected caller")
		}
	case <-ctx.Done():
		t.Fatal("shadow waited for target resolution")
	}
	<-started
	<-ctx.Done()
	close(release)
	select {
	case <-logged:
	case <-time.After(time.Second):
		t.Fatal("background target lookup lost would-deny log")
	}
}
