package entryaccess

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

const (
	listedOrg      = "0b6f1c7e-5d0a-4a52-9d0b-3f2f3a7f1a11"
	listedInstance = "7c1e8f60-91b4-4f0e-8a55-6d2f0e1b2c22"
)

func listOf(organizations map[string][]string) enforcingSet {
	set := enforcingSet{organizations: map[string]struct{}{}, instances: map[string]string{}}
	for org, instances := range organizations {
		set.organizations[strings.ToLower(org)] = struct{}{}
		for _, instance := range instances {
			set.instances[strings.ToLower(instance)] = strings.ToLower(org)
		}
	}
	return set
}

// withList loads the given list into the checker, as a refresh would.
func withList(t *testing.T, c *checker, db *sqlx.DB, set enforcingSet) {
	t.Helper()
	c.loadEnforcing = func(context.Context, *sqlx.DB) (enforcingSet, error) { return set, nil }
	if err := c.refreshEnforcing(context.Background(), db); err != nil {
		t.Fatal(err)
	}
}

// An organization on the list is never "unknown". It is enforced with no
// per-organization read at all, in exactly the situations where that read
// used to leave it at the floor: a cold cache with a failing store, and a
// read pool with no free slot.
func TestListedOrganizationIsEnforcedWithoutAnyRead(t *testing.T) {
	failing := func(Target) (string, Mode, error) { return "", "", errors.New("connection refused") }
	for _, tc := range []struct {
		name      string
		saturated bool
		target    Target
		wantOrg   string
	}{
		{name: "cold cache, failing store", target: Target{OrganizationID: listedOrg, InstanceID: listedInstance}, wantOrg: listedOrg},
		{name: "no read slot", saturated: true, target: Target{OrganizationID: listedOrg, InstanceID: listedInstance}, wantOrg: listedOrg},
		// SSH, the CLI handler and bearer paths without a host name only
		// the instance. The list answers for it and supplies the org.
		{name: "instance only", target: Target{InstanceID: listedInstance}, wantOrg: listedOrg},
		{name: "instance only, no read slot", saturated: true, target: Target{InstanceID: strings.ToUpper(listedInstance)}, wantOrg: listedOrg},
		{name: "organization id in another case", target: Target{OrganizationID: strings.ToUpper(listedOrg), InstanceID: "unlisted-instance"}, wantOrg: strings.ToUpper(listedOrg)},
		// An enforcing organization's instance named under another
		// organization's id is still that instance.
		{name: "listed instance under another organization id", target: Target{OrganizationID: "another-org", InstanceID: listedInstance}, wantOrg: "another-org"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Before the first list succeeds, an unresolved policy is an outage.
			c, db, _, modeReads := modeChecker(excludedMember, failing)
			if tc.saturated {
				c.modeLoads = maxModeLoads
			}
			d := c.evaluate(context.Background(), db, "user", tc.target, "cookie", Shadow, false, nil, false).decision("user")
			if d.Allowed || !d.Unavailable || d.Mode != Enforce {
				t.Fatalf("cold policy lookup = %+v", d)
			}

			c, db, _, modeReads = modeChecker(excludedMember, failing)
			if tc.saturated {
				c.modeLoads = maxModeLoads
			}
			withList(t, c, db, listOf(map[string][]string{listedOrg: {listedInstance}}))
			for i := 0; i < 3; i++ {
				if got := c.effectiveMode(context.Background(), db, tc.target, Shadow); got != Enforce {
					t.Fatalf("listed organization mode = %s", got)
				}
			}
			d = c.evaluate(context.Background(), db, "user", tc.target, "path", Shadow, false, nil, false).decision("user")
			if d.Allowed || !d.Enforcing() || !d.Known || d.Unavailable || d.OrgID == "" {
				t.Fatalf("refused person on a listed organization: %+v", d)
			}
			sc := c.resolveMode(context.Background(), db, tc.target, targetResolver{}, false, Shadow)
			if sc.mode != Enforce || sc.organizationID != tc.wantOrg || sc.instanceID != tc.target.InstanceID || sc.undetermined {
				t.Fatalf("scope = %+v", sc)
			}
			if modeReads.Load() != 0 {
				t.Fatalf("listed organization still cost %d per-organization reads", modeReads.Load())
			}
		})
	}
}

// The list reaches the host-resolved branch through the resolved instance.
func TestListedOrganizationIsEnforcedOnTheHostBranch(t *testing.T) {
	c, db, _, modeReads := modeChecker(excludedMember, func(Target) (string, Mode, error) { return "", "", errors.New("connection refused") })
	withList(t, c, db, listOf(map[string][]string{listedOrg: {listedInstance}}))
	ctx := WithTargetResolver(context.Background(), "Listed.Example.Test:443", func(context.Context) (Target, error) {
		return Target{OrganizationID: listedOrg, InstanceID: listedInstance}, nil
	})
	d := c.evaluate(ctx, db, "user", Target{}, "local_session", Shadow, false, nil, false).decision("user")
	if d.Allowed || !d.Enforcing() || !d.Known || d.InstanceID != listedInstance || modeReads.Load() != 0 {
		t.Fatalf("decision = %+v, per-organization reads = %d", d, modeReads.Load())
	}
}

// The list only raises a shadow floor. The kill switch still wins, an
// enforce floor needs nothing from it, and a standalone gateway has no
// target for it to match.
func TestEnforcingListNeverBeatsTheKillSwitch(t *testing.T) {
	c, db, loads, modeReads := modeChecker(excludedMember, func(Target) (string, Mode, error) { return listedOrg, Enforce, nil })
	withList(t, c, db, listOf(map[string][]string{listedOrg: {listedInstance}}))
	target := Target{OrganizationID: listedOrg, InstanceID: listedInstance}
	if got := c.effectiveMode(context.Background(), db, target, Off); got != Off {
		t.Fatalf("floor off, listed organization: mode = %s", got)
	}
	d := c.evaluate(context.Background(), db, "user", target, "path", Off, false, nil, false).decision("user")
	if !d.Allowed || d.Enforcing() || d.Mode != Off || loads.Load() != 0 || modeReads.Load() != 0 {
		t.Fatalf("kill switch did not win: %+v loads=%d reads=%d", d, loads.Load(), modeReads.Load())
	}
	// The lookup itself goes through the floor too, wherever it is called.
	if listed, ok := c.listedEnforcing(target, Off); !ok || listed.mode != Off {
		t.Fatalf("list lookup under floor off = %+v ok=%v", listed, ok)
	}
	t.Setenv("EVS_PLATFORM_DSN", "")
	if got := c.effectiveMode(context.Background(), db, Target{}, Shadow); got != Off {
		t.Fatalf("standalone gateway mode = %s", got)
	}
	if got := c.effectiveMode(context.Background(), db, target, Enforce); got != Enforce {
		t.Fatalf("enforce floor mode = %s", got)
	}
}

// A failed refresh keeps the last list that was read. Only a successful
// read can take an organization off it.
func TestFailedRefreshKeepsTheLastEnforcingList(t *testing.T) {
	c, db, _, modeReads := modeChecker(excludedMember, func(Target) (string, Mode, error) { return "", "", errors.New("connection refused") })
	clock := newTestClock(c)
	var notes, alarms []string
	c.note = func(_ string, fields ...any) { notes = append(notes, fields[1].(string)) }
	c.alarm = func(_ string, fields ...any) { alarms = append(alarms, fields[1].(string)) }
	target := Target{OrganizationID: listedOrg, InstanceID: listedInstance}
	withList(t, c, db, listOf(map[string][]string{listedOrg: {listedInstance}}))

	c.loadEnforcing = func(context.Context, *sqlx.DB) (enforcingSet, error) {
		return enforcingSet{}, errors.New("connection refused")
	}
	for i := 0; i < 5; i++ {
		clock.advance(5 * time.Second)
		if err := c.refreshEnforcing(context.Background(), db); err == nil {
			t.Fatal("refresh error swallowed")
		}
		if got := c.effectiveMode(context.Background(), db, target, Shadow); got != Enforce {
			t.Fatalf("failed refresh %d dropped the enforcing list: mode = %s", i, got)
		}
		if c.allowed(context.Background(), db, "user", target, "path", Shadow) {
			t.Fatal("refused person admitted during a failed refresh")
		}
	}
	if modeReads.Load() != 0 || !c.anyEnforcing() {
		t.Fatalf("reads=%d", modeReads.Load())
	}
	// Reported, once per period, as a kept list and never as "not loaded".
	if len(alarms) != 0 || len(notes) != 1 || notes[0] != "enforcing_list_refresh_failed_kept_last" {
		t.Fatalf("notes=%v alarms=%v", notes, alarms)
	}
	// A successful read that no longer names the organization takes it off
	// the list; its own setting decides again (here: unreadable, so floor).
	withList(t, c, db, listOf(nil))
	if got := c.effectiveMode(context.Background(), db, target, Shadow); got != Shadow || c.anyEnforcing() {
		t.Fatalf("mode after a successful empty read = %s", got)
	}
}

// Until the list has been read once it says nothing: organizations are
// decided by their own cached or read setting, and the gap is reported.
func TestEnforcingListNeverLoadedIsReportedAndChangesNothing(t *testing.T) {
	c, db, _, modeReads := modeChecker(excludedMember, func(Target) (string, Mode, error) { return listedOrg, Enforce, nil })
	clock := newTestClock(c)
	var alarms []string
	c.alarm = func(message string, fields ...any) { alarms = append(alarms, message+" "+fields[1].(string)) }
	c.loadEnforcing = func(context.Context, *sqlx.DB) (enforcingSet, error) {
		return listOf(map[string][]string{"ignored-because-the-read-failed": nil}), errors.New("connection refused")
	}
	for i := 0; i < 4; i++ {
		if err := c.refreshEnforcing(context.Background(), db); err == nil {
			t.Fatal("refresh error swallowed")
		}
	}
	if len(alarms) != 1 || !strings.Contains(alarms[0], "not loaded") || !strings.Contains(alarms[0], "enforcing_list_never_loaded") {
		t.Fatalf("alarms=%v, want one per period", alarms)
	}
	clock.advance(31 * time.Second)
	_ = c.refreshEnforcing(context.Background(), db)
	if len(alarms) != 2 {
		t.Fatalf("a new period did not report again: %v", alarms)
	}
	if c.anyEnforcing() {
		t.Fatal("a failed first read published a list")
	}
	if _, ok := c.listedEnforcing(Target{OrganizationID: "ignored-because-the-read-failed"}, Shadow); ok {
		t.Fatal("a failed read's rows were used")
	}
	// The organization's own read still decides.
	target := Target{OrganizationID: listedOrg, InstanceID: listedInstance}
	if got := c.effectiveMode(context.Background(), db, target, Shadow); got != Enforce || modeReads.Load() != 1 {
		t.Fatalf("mode=%s reads=%d", got, modeReads.Load())
	}
}

// With nobody on the list, every request costs exactly the reads it cost
// before the list existed, and gets the same answer.
func TestEmptyEnforcingListChangesNoRead(t *testing.T) {
	run := func(loadList bool) (modes []Mode, reads int64, admitted []bool) {
		c, db, _, modeReads := modeChecker(excludedMember, func(target Target) (string, Mode, error) {
			if target.OrganizationID == "enforcing-by-own-setting" {
				return target.OrganizationID, Enforce, nil
			}
			return target.OrganizationID, "", nil
		})
		clock := newTestClock(c)
		if loadList {
			withList(t, c, db, listOf(nil))
		}
		for _, target := range []Target{
			{OrganizationID: "quiet", InstanceID: "i1"}, {OrganizationID: "quiet", InstanceID: "i1"},
			{InstanceID: "i2"}, {OrganizationID: "enforcing-by-own-setting", InstanceID: "i3"},
		} {
			for step := 0; step < 2; step++ {
				modes = append(modes, c.effectiveMode(context.Background(), db, target, Shadow))
				admitted = append(admitted, c.allowed(context.Background(), db, "user", target, "path", Shadow))
				joinLoads(c)
				clock.advance(31 * time.Second)
			}
		}
		return modes, modeReads.Load(), admitted
	}
	modesWithout, readsWithout, admittedWithout := run(false)
	modesWith, readsWith, admittedWith := run(true)
	if readsWithout != readsWith || len(modesWithout) != len(modesWith) {
		t.Fatalf("reads without the list %d, with an empty list %d", readsWithout, readsWith)
	}
	for i := range modesWithout {
		if modesWithout[i] != modesWith[i] || admittedWithout[i] != admittedWith[i] {
			t.Fatalf("step %d: mode %s/%s admitted %v/%v", i, modesWithout[i], modesWith[i], admittedWithout[i], admittedWith[i])
		}
	}
}

func TestWatchEnforcingLoadsFirstThenRefreshesUntilStopped(t *testing.T) {
	c := newChecker()
	c.note = func(string, ...any) {}
	c.alarm = func(string, ...any) {}
	db := new(sqlx.DB)
	var reads atomic.Int64
	c.loadEnforcing = func(context.Context, *sqlx.DB) (enforcingSet, error) {
		reads.Add(1)
		return listOf(map[string][]string{listedOrg: {listedInstance}}), nil
	}
	// No pool, nothing to watch.
	c.watchEnforcing(context.Background(), nil, time.Millisecond)
	if reads.Load() != 0 {
		t.Fatal("a nil pool was read")
	}
	// The first read is synchronous: the list is known when this returns.
	ctx, cancel := context.WithCancel(context.Background())
	c.watchEnforcing(ctx, db, time.Hour)
	if reads.Load() != 1 || !c.anyEnforcing() {
		t.Fatalf("reads=%d after the first load", reads.Load())
	}
	// One watcher per pool, however often startup code asks.
	c.watchEnforcing(ctx, db, time.Hour)
	if reads.Load() != 1 {
		t.Fatalf("a second watch read again (%d)", reads.Load())
	}
	cancel()

	other := new(sqlx.DB)
	ctx, cancel = context.WithCancel(context.Background())
	c.watchEnforcing(ctx, other, 2*time.Millisecond)
	deadline := time.Now().Add(2 * time.Second)
	for reads.Load() < 5 {
		if time.Now().After(deadline) {
			t.Fatalf("no background refresh (reads=%d)", reads.Load())
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	time.Sleep(20 * time.Millisecond)
	stopped := reads.Load()
	time.Sleep(30 * time.Millisecond)
	if reads.Load() != stopped {
		t.Fatal("the watcher kept reading after its context ended")
	}
}

// A slow first read does not hold startup past its bound, and the watcher
// still starts.
func TestWatchEnforcingFirstLoadIsBounded(t *testing.T) {
	c := newChecker()
	c.note = func(string, ...any) {}
	var alarms atomic.Int64
	c.alarm = func(string, ...any) { alarms.Add(1) }
	c.loadEnforcing = func(ctx context.Context, _ *sqlx.DB) (enforcingSet, error) {
		<-ctx.Done()
		return enforcingSet{}, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := time.Now()
	c.watchEnforcing(ctx, new(sqlx.DB), time.Hour)
	if took := time.Since(started); took > enforcingReadBudget+time.Second {
		t.Fatalf("startup waited %s for the list", took)
	}
	if alarms.Load() != 1 {
		t.Fatalf("a failed first load raised %d alarms", alarms.Load())
	}
}

func TestLoadEnforcingOrganizationsQueries(t *testing.T) {
	open := func(t *testing.T) (*sqlx.DB, sqlmock.Sqlmock) {
		raw, m, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { raw.Close() })
		return sqlx.NewDb(raw, "sqlmock"), m
	}
	const orgsQuery = `FROM everstack.organizations o WHERE o.access_enforcement = 'enforce'`
	const instancesQuery = `FROM everstack.tenant_config tc JOIN everstack.organizations o`

	t.Run("rows", func(t *testing.T) {
		db, m := open(t)
		m.ExpectQuery(orgsQuery).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(strings.ToUpper(listedOrg)))
		m.ExpectQuery(instancesQuery).WillReturnRows(sqlmock.NewRows([]string{"instance_id", "organization_id"}).AddRow(strings.ToUpper(listedInstance), listedOrg))
		set, err := loadEnforcingOrganizations(context.Background(), db)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := set.organizations[listedOrg]; !ok || set.instances[listedInstance] != listedOrg || len(set.organizations) != 1 || len(set.instances) != 1 {
			t.Fatalf("set = %+v", set)
		}
		if err := m.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("nobody enforces: one query", func(t *testing.T) {
		db, m := open(t)
		m.ExpectQuery(orgsQuery).WillReturnRows(sqlmock.NewRows([]string{"id"}))
		set, err := loadEnforcingOrganizations(context.Background(), db)
		if err != nil || len(set.organizations) != 0 || len(set.instances) != 0 {
			t.Fatalf("set=%+v err=%v", set, err)
		}
		if err := m.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
	// Before the migration, or on a database with no platform tables,
	// nothing enforces. That is an empty list, loaded, and not an error.
	for _, code := range []string{"42703", "42P01"} {
		t.Run("absent "+code, func(t *testing.T) {
			db, m := open(t)
			m.ExpectQuery(orgsQuery).WillReturnError(&pgconn.PgError{Code: code})
			set, err := loadEnforcingOrganizations(context.Background(), db)
			if err != nil || len(set.organizations) != 0 {
				t.Fatalf("set=%+v err=%v", set, err)
			}
			c := newChecker()
			c.alarm = func(message string, _ ...any) { t.Errorf("absent schema reported as a failure: %s", message) }
			c.note = func(message string, _ ...any) { t.Errorf("absent schema reported as a failure: %s", message) }
			m.ExpectQuery(orgsQuery).WillReturnError(&pgconn.PgError{Code: code})
			if err := c.refreshEnforcing(context.Background(), db); err != nil {
				t.Fatal(err)
			}
			if state := c.enforcingFor(db); state == nil || !state.loaded || c.anyEnforcing() {
				t.Fatalf("state = %+v", state)
			}
		})
	}
	t.Run("no instance table keeps the organizations", func(t *testing.T) {
		db, m := open(t)
		m.ExpectQuery(orgsQuery).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(listedOrg))
		m.ExpectQuery(instancesQuery).WillReturnError(&pgconn.PgError{Code: "42P01"})
		set, err := loadEnforcingOrganizations(context.Background(), db)
		if _, ok := set.organizations[listedOrg]; err != nil || !ok {
			t.Fatalf("set=%+v err=%v", set, err)
		}
	})
	t.Run("a real failure is a failure", func(t *testing.T) {
		db, m := open(t)
		m.ExpectQuery(orgsQuery).WillReturnError(errors.New("connection refused"))
		if _, err := loadEnforcingOrganizations(context.Background(), db); err == nil {
			t.Fatal("store error read as an empty list")
		}
		m.ExpectQuery(orgsQuery).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(listedOrg))
		m.ExpectQuery(instancesQuery).WillReturnError(errors.New("connection refused"))
		if _, err := loadEnforcingOrganizations(context.Background(), db); err == nil {
			t.Fatal("a failed instance read published a partial list")
		}
		if _, err := loadEnforcingOrganizations(context.Background(), nil); err == nil {
			t.Fatal("nil pool read as an empty list")
		}
	})
}

// An entry site may be handed a different pool object than the one the list
// was read through (a process can hold several pools on the platform
// database). The list still applies.
func TestEnforcingListAppliesWhicheverPoolTheSiteUses(t *testing.T) {
	c, watched, _, modeReads := modeChecker(excludedMember, func(Target) (string, Mode, error) { return "", "", errors.New("connection refused") })
	withList(t, c, watched, listOf(map[string][]string{listedOrg: {listedInstance}}))
	sitePool := new(sqlx.DB)
	if sitePool == watched {
		t.Fatal("fixture pools equal")
	}
	d := c.evaluate(context.Background(), sitePool, "user", Target{InstanceID: listedInstance}, "path", Shadow, false, nil, false).decision("user")
	if d.Allowed || !d.Enforcing() || !d.Known || modeReads.Load() != 0 {
		t.Fatalf("decision through another pool = %+v reads=%d", d, modeReads.Load())
	}
	if sc := c.resolveMode(context.Background(), sitePool, Target{InstanceID: listedInstance}, targetResolver{}, false, Shadow); sc.mode != Enforce || sc.organizationID != listedOrg {
		t.Fatalf("scope through another pool = %+v", sc)
	}
}

// Every process that decides entry on a platform pool must keep the
// enforcing list, or an enforcing organization there depends on its own
// first read again. This pins the gateway and SSH proxy and requires the
// watcher next to every WithAuthorizationDB. The hosted services process
// checks its own startup in services/cmd.
// It is a text check: it does not prove the call is reached, only that
// removing it does not go unnoticed.
func TestEveryEntryProcessWatchesTheEnforcingList(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	const call = "entryaccess.WatchEnforcingOrganizations("
	for _, rel := range []string{"cmd/serve/start_api.go", "cmd/serve/ssh_proxy.go"} {
		body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if !bytes.Contains(body, []byte(call)) {
			t.Errorf("%s no longer starts the enforcing list watcher", rel)
		}
	}
	skipDirs := map[string]bool{".git": true, "node_modules": true, "dist": true, ".artifacts": true, ".turbo": true, ".worktrees": true, "vendor": true}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skipDirs[d.Name()] || rel == "internal/auth/entryaccess" {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if bytes.Contains(body, []byte("entryaccess.WithAuthorizationDB(")) && !bytes.Contains(body, []byte(call)) {
			t.Errorf("%s installs the entry pool and does not start the enforcing list watcher", rel)
		}
		return nil
	})
}
