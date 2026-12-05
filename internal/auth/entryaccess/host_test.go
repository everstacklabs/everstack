package entryaccess

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

// testClock is a clock tests can move while detached loads read it.
type testClock struct {
	base   time.Time
	offset atomic.Int64
}

func newTestClock(c *checker) *testClock {
	clock := &testClock{base: time.Now()}
	c.now = func() time.Time { return clock.base.Add(time.Duration(clock.offset.Load())) }
	return clock
}

func (k *testClock) advance(d time.Duration) { k.offset.Add(int64(d)) }

// joinHostLoads waits for every detached host lookup. Only tests wait.
func joinHostLoads(c *checker) {
	for {
		c.mu.Lock()
		var pending *hostFlight
		for _, f := range c.hostFlights {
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

func TestNormalizeHost(t *testing.T) {
	for in, want := range map[string]string{
		"inst-abc123.example.test":       "inst-abc123.example.test",
		"Inst-ABC123.Example.Test":       "inst-abc123.example.test",
		"inst-abc123.example.test:443":   "inst-abc123.example.test",
		"INST-abc123.example.test.":      "inst-abc123.example.test",
		"inst-abc123.example.test.:8443": "inst-abc123.example.test",
		"  inst-abc123.example.test  ":   "inst-abc123.example.test",
		"[::1]:8089":                     "::1",
		"localhost":                      "localhost",
		"":                               "",
		// Not the same host, so not the same key: the lookup treats a
		// second trailing dot and another parent domain as different hosts.
		"inst-abc123.example.test..":    "inst-abc123.example.test.",
		"inst-abc123.attacker.example.": "inst-abc123.attacker.example",
	} {
		if got := NormalizeHost(in); got != want {
			t.Errorf("NormalizeHost(%q)=%q want %q", in, got, want)
		}
	}
}

// Every spelling of one host is one key: one host lookup, one host entry,
// one mode entry, one policy load. A caller cannot reach a cold key (and the
// shadow window that comes with it) by respelling the Host header.
func TestHostSpellingsShareOneLookupAndOneEntry(t *testing.T) {
	resolved := Target{OrganizationID: "org", InstanceID: "inst"}
	c, db, loads, modeReads := modeChecker(excludedMember, func(Target) (string, Mode, error) { return "org", Enforce, nil })
	var resolves atomic.Int64
	spellings := []string{
		"inst-abc123.example.test", "Inst-ABC123.Example.Test", "inst-abc123.example.test:443",
		"INST-abc123.example.test.", "inst-abc123.example.test.:8443", " INST-ABC123.EXAMPLE.TEST ",
	}
	for round := 0; round < 3; round++ {
		for _, host := range spellings {
			ctx := WithTargetResolver(context.Background(), host, func(context.Context) (Target, error) {
				resolves.Add(1)
				return resolved, nil
			})
			d := c.evaluate(ctx, db, "user", Target{}, "local_session", Shadow, false, nil, false).decision("user")
			if d.Allowed || !d.Enforcing() || !d.Known || d.InstanceID != "inst" {
				t.Fatalf("%q: enforcing organization not enforced: %+v", host, d)
			}
		}
	}
	joinLoads(c)
	c.mu.Lock()
	hosts, modes, entries := len(c.hosts), len(c.modes), len(c.entries)
	c.mu.Unlock()
	// One resolver call for the host lookup and one inside the policy load.
	if resolves.Load() != 2 || hosts != 1 || modes != 1 || entries != 1 || modeReads.Load() != 1 || loads.Load() != 1 {
		t.Fatalf("resolves=%d hosts=%d modes=%d decisions=%d mode reads=%d policy loads=%d; want 2 1 1 1 1 1",
			resolves.Load(), hosts, modes, entries, modeReads.Load(), loads.Load())
	}
	// The mode entry is the server-resolved one: a request that arrives with
	// the instance already resolved shares it, with no further read.
	if c.effectiveMode(context.Background(), db, resolved, Shadow) != Enforce || modeReads.Load() != 1 {
		t.Fatalf("host-resolved and server-resolved requests do not share the mode entry (reads=%d)", modeReads.Load())
	}
}

// Host lookups live in their own bounded map. However many hosts resolve,
// no server-resolved organization's entry is evicted to make room.
func TestHostMapNeverEvictsServerResolvedModes(t *testing.T) {
	c := newChecker()
	c.note = func(string, ...any) {}
	c.loadMode = func(_ context.Context, _ *sqlx.DB, target Target) (string, Mode, error) {
		return target.OrganizationID, Enforce, nil
	}
	db := new(sqlx.DB)
	now := time.Now()
	const enforcingOrgs = 300
	for i := 0; i < enforcingOrgs; i++ {
		c.storeMode(modeKey{db: db, target: Target{OrganizationID: fmt.Sprintf("enforcing-%d", i), InstanceID: fmt.Sprintf("inst-%d", i)}},
			modeEntry{mode: Enforce, organizationID: fmt.Sprintf("enforcing-%d", i), expires: now.Add(30 * time.Second)}, now)
	}
	// Far more resolving hosts than the host map holds, all on four
	// instances whose organization enforces (the entries eviction spares
	// longest, so the hardest case for the old shared map).
	for i := 0; i < maxHostEntries+500; i++ {
		target := Target{OrganizationID: "busy", InstanceID: fmt.Sprintf("busy-%d", i%4)}
		ctx := WithTargetResolver(context.Background(), fmt.Sprintf("h%d.example.test", i), func(context.Context) (Target, error) { return target, nil })
		if c.effectiveMode(ctx, db, Target{}, Shadow) != Enforce {
			t.Fatalf("host %d not enforced", i)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.hosts) > maxHostEntries {
		t.Fatalf("host map=%d, cap %d", len(c.hosts), maxHostEntries)
	}
	if len(c.modes) != enforcingOrgs+4 {
		t.Fatalf("mode cache=%d, want %d: host traffic changed the server-resolved cache", len(c.modes), enforcingOrgs+4)
	}
	for i := 0; i < enforcingOrgs; i++ {
		key := modeKey{db: db, target: Target{OrganizationID: fmt.Sprintf("enforcing-%d", i), InstanceID: fmt.Sprintf("inst-%d", i)}}
		if c.modes[key].mode != Enforce {
			t.Fatalf("server-resolved enforce entry %d evicted by host lookups", i)
		}
	}
	for key := range c.modes {
		if key.target.InstanceID == "" {
			t.Fatalf("a mode entry without an instance: %+v", key.target)
		}
	}
}

// Once a host is known it stays known. Saturating the host lookup pool,
// letting the mapping expire, and failing every refresh cannot push an
// enforcing organization's host back to "unknown, so the floor".
func TestKnownHostStaysEnforcedWhenLookupsSaturateOrFail(t *testing.T) {
	resolved := Target{OrganizationID: "org", InstanceID: "inst"}
	c, db, _, _ := modeChecker(excludedMember, func(Target) (string, Mode, error) { return "org", Enforce, nil })
	clock := newTestClock(c)
	c.modeBudget = 20 * time.Millisecond
	var fail atomic.Bool
	var resolves atomic.Int64
	victim := func(spelling string) context.Context {
		return WithTargetResolver(context.Background(), spelling, func(context.Context) (Target, error) {
			resolves.Add(1)
			if fail.Load() {
				return Target{}, errors.New("connection refused")
			}
			return resolved, nil
		})
	}
	refused := func(spelling, when string) {
		t.Helper()
		d := c.evaluate(victim(spelling), db, "user", Target{}, "local_session", Shadow, false, nil, false).decision("user")
		if d.Allowed || !d.Enforcing() {
			t.Fatalf("%s: refused person admitted through %q: %+v", when, spelling, d)
		}
	}
	refused("victim.example.test", "first request")
	joinLoads(c)

	// Fill the host lookup pool with lookups that never return.
	release := make(chan struct{})
	for i := 0; i < maxHostLoads; i++ {
		ctx := WithTargetResolver(context.Background(), fmt.Sprintf("flood%d.example.test", i), func(loadCtx context.Context) (Target, error) {
			select {
			case <-release:
			case <-loadCtx.Done():
			}
			return Target{}, sql.ErrNoRows
		})
		go c.effectiveMode(ctx, db, Target{}, Shadow)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		c.mu.Lock()
		full := c.hostLoads >= maxHostLoads
		c.mu.Unlock()
		if full {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("host lookup pool never filled")
		}
		time.Sleep(time.Millisecond)
	}
	// Every spelling is the known host, even while the mapping is past its
	// cache period and no lookup can run.
	clock.advance(31 * time.Second)
	for _, spelling := range []string{"victim.example.test", "VICTIM.example.test", "victim.example.test:443", "victim.example.test."} {
		refused(spelling, "pool saturated")
	}
	close(release)
	joinHostLoads(c)
	joinLoads(c)

	// Refreshes now run and fail. The mapping is kept each time.
	fail.Store(true)
	for i := 0; i < 4; i++ {
		clock.advance(31 * time.Second)
		refused("victim.example.test", fmt.Sprintf("failed refresh %d", i))
		joinHostLoads(c)
		joinLoads(c)
	}
	c.mu.Lock()
	entry, kept := c.hosts[hostKey{db: db, key: "victim.example.test"}]
	c.mu.Unlock()
	if !kept || entry.target != resolved {
		t.Fatalf("a failed refresh dropped a known host: %+v kept=%v", entry, kept)
	}
	// A definitive answer does replace it: the host no longer names an
	// instance, so nothing is left to enforce through it.
	fail.Store(false)
	gone := WithTargetResolver(context.Background(), "victim.example.test", func(context.Context) (Target, error) { return Target{}, sql.ErrNoRows })
	clock.advance(31 * time.Second)
	c.effectiveMode(gone, db, Target{}, Shadow)
	joinHostLoads(c)
	c.mu.Lock()
	_, kept = c.hosts[hostKey{db: db, key: "victim.example.test"}]
	c.mu.Unlock()
	if kept {
		t.Fatal("an answered miss left a stale mapping behind")
	}
}

// A host that has never been resolved, and cannot be right now, is the one
// case the host map cannot settle. While no organization enforces it keeps
// the floor, exactly as before. Once any organization enforces it is an
// outage, not an admission: the host may be one of that organization's.
func TestUnresolvableColdHostIsUnavailableOnlyWhenSomeoneEnforces(t *testing.T) {
	for _, tc := range []struct {
		name      string
		enforcing []string
		loaded    bool
		wantAdmit bool
		wantMode  Mode
	}{
		{name: "list never loaded", wantAdmit: false, wantMode: Enforce},
		{name: "nobody enforces", loaded: true, wantAdmit: true, wantMode: Shadow},
		{name: "another organization enforces", loaded: true, enforcing: []string{"some-org"}, wantAdmit: false, wantMode: Enforce},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db, loads, modeReads := modeChecker(excludedMember, func(Target) (string, Mode, error) { return "", "", nil })
			c.modeBudget = 10 * time.Millisecond
			if tc.loaded {
				set := enforcingSet{organizations: map[string]struct{}{}, instances: map[string]string{}}
				for _, org := range tc.enforcing {
					set.organizations[org] = struct{}{}
				}
				c.loadEnforcing = func(context.Context, *sqlx.DB) (enforcingSet, error) { return set, nil }
				if err := c.refreshEnforcing(context.Background(), db); err != nil {
					t.Fatal(err)
				}
			}
			release := make(chan struct{})
			ctx := WithTargetResolver(context.Background(), "cold.example.test", func(loadCtx context.Context) (Target, error) {
				select {
				case <-release:
					return Target{}, errors.New("connection reset")
				case <-loadCtx.Done():
					return Target{}, loadCtx.Err()
				}
			})
			d := c.evaluate(ctx, db, "user", Target{}, "local_session", Shadow, false, nil, false).decision("user")
			if d.Allowed != tc.wantAdmit || d.Mode != tc.wantMode || d.Unavailable == tc.wantAdmit || d.Known {
				t.Fatalf("decision = %+v", d)
			}
			if got := c.effectiveMode(ctx, db, Target{}, Shadow); got != tc.wantMode {
				t.Fatalf("effective mode = %s", got)
			}
			close(release)
			joinHostLoads(c)
			joinLoads(c)
			if !tc.wantAdmit && (loads.Load() != 0 || modeReads.Load() != 0) {
				t.Fatalf("an undetermined host ran %d policy loads and %d mode reads", loads.Load(), modeReads.Load())
			}
			// A host that answers "no such instance" is not undetermined:
			// it keeps the floor whoever enforces.
			unknown := WithTargetResolver(context.Background(), "nobody.example.test", func(context.Context) (Target, error) { return Target{}, sql.ErrNoRows })
			c.mu.Lock()
			delete(c.resolverModeSlowUntil, db)
			c.mu.Unlock()
			if got := c.effectiveMode(unknown, db, Target{}, Shadow); got != Shadow {
				t.Fatalf("unknown host mode = %s", got)
			}
		})
	}
}

// A host that names no instance is remembered briefly, in its own map. The
// same host costs one lookup per period, not one per request, and any number
// of such hosts leaves known hosts and organizations' modes alone.
func TestHostThatNamesNoInstanceIsRememberedBriefly(t *testing.T) {
	c, db, _, modeReads := modeChecker(excludedMember, func(Target) (string, Mode, error) { return "org", Enforce, nil })
	clock := newTestClock(c)
	var resolves atomic.Int64
	var exists atomic.Bool
	created := Target{OrganizationID: "org", InstanceID: "inst-new"}
	ctx := WithTargetResolver(context.Background(), "Later.Example.Test:443", func(context.Context) (Target, error) {
		resolves.Add(1)
		if exists.Load() {
			return created, nil
		}
		return Target{}, sql.ErrNoRows
	})
	for i := 0; i < 50; i++ {
		if got := c.effectiveMode(ctx, db, Target{}, Shadow); got != Shadow {
			t.Fatalf("request %d: mode = %s", i, got)
		}
	}
	if resolves.Load() != 1 || modeReads.Load() != 0 {
		t.Fatalf("50 requests for a host with no instance ran %d lookups and %d mode reads", resolves.Load(), modeReads.Load())
	}
	// The instance is created. The miss is not believed past its period.
	exists.Store(true)
	if got := c.effectiveMode(ctx, db, Target{}, Shadow); got != Shadow || resolves.Load() != 1 {
		t.Fatalf("inside the period: mode = %s lookups = %d", got, resolves.Load())
	}
	clock.advance(hostMissTTL)
	if got := c.effectiveMode(ctx, db, Target{}, Shadow); got != Enforce {
		t.Fatalf("after the period: mode = %s", got)
	}
	c.mu.Lock()
	_, stillMissed := c.hostMisses[hostKey{db: db, key: "later.example.test"}]
	known := c.hosts[hostKey{db: db, key: "later.example.test"}].target
	c.mu.Unlock()
	if stillMissed || known != created || resolves.Load() != 2 {
		t.Fatalf("missed=%v known=%+v lookups=%d", stillMissed, known, resolves.Load())
	}

	// Far more unknown hosts than the miss map holds.
	modesBefore := 0
	c.mu.Lock()
	modesBefore = len(c.modes)
	c.mu.Unlock()
	for i := 0; i < maxHostMisses+500; i++ {
		junk := WithTargetResolver(context.Background(), fmt.Sprintf("junk-%d.example.test", i), func(context.Context) (Target, error) { return Target{}, sql.ErrNoRows })
		if got := c.effectiveMode(junk, db, Target{}, Shadow); got != Shadow {
			t.Fatalf("junk host %d: mode = %s", i, got)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.hostMisses) > maxHostMisses {
		t.Fatalf("miss map=%d, cap %d", len(c.hostMisses), maxHostMisses)
	}
	if len(c.hosts) != 1 || c.hosts[hostKey{db: db, key: "later.example.test"}].target != created {
		t.Fatalf("unknown hosts changed the known hosts: %+v", c.hosts)
	}
	if len(c.modes) != modesBefore {
		t.Fatalf("unknown hosts changed the mode cache: %d, was %d", len(c.modes), modesBefore)
	}
}
