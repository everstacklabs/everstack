package entryaccess

import (
	"context"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// The enforcing list is the set of organizations whose setting is "enforce",
// with their instances, read from the platform every few seconds. An
// organization on it is enforced whatever the per-organization cache holds:
// cold, expired, failed, or unable to get a read slot. Without it, an
// enforcing organization was "unknown" on a fresh gateway until its first
// read landed, and unknown means the floor.
//
// The list only raises. An organization that is not on it is decided by the
// per-organization read as before, which is also what picks up a setting
// changed since the last refresh.

const (
	enforcingRefreshEvery    = 5 * time.Second
	enforcingReadBudget      = 2 * time.Second
	enforcingFirstLoadBudget = 3 * time.Second
)

// enforcingSet is immutable once published: a refresh builds a new one.
type enforcingSet struct {
	// organizations holds lowercased organization ids.
	organizations map[string]struct{}
	// instances maps a lowercased instance id to its organization id, so a
	// target that names only an instance is recognized without a read.
	instances map[string]string
}

type enforcingState struct {
	set enforcingSet
	// loaded: at least one read succeeded. Until then the list says nothing
	// and organizations are decided by their own read.
	loaded bool
}

var (
	enforcingRefreshes = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "everstack",
		Subsystem: "gateway",
		Name:      "access_enforcing_list_refresh_total",
		Help:      "Refreshes of the list of organizations that enforce role permissions, by result (ok, error).",
	}, []string{"result"})
	// 0 until the first successful read on this gateway. While it is 0 an
	// enforcing organization can still run at the floor on a cold cache.
	enforcingLoaded = promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "everstack",
		Subsystem: "gateway",
		Name:      "access_enforcing_list_loaded",
		Help:      "1 once the list of enforcing organizations has been read successfully at least once, else 0.",
	})
	enforcingSize = promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "everstack",
		Subsystem: "gateway",
		Name:      "access_enforcing_organizations",
		Help:      "Organizations on the last successfully read enforcing list.",
	})
)

// WatchEnforcingOrganizations loads the enforcing list for a platform pool
// and keeps it fresh until ctx ends. Call it once at startup with the pool
// the entry checks use. The first read is synchronous and bounded, so a
// gateway normally knows the list before it serves its first request; if
// that read fails the gateway still starts, says so loudly, and keeps trying.
//
// It does nothing unless the floor is shadow: off checks nothing, and
// enforce already enforces everyone.
func WatchEnforcingOrganizations(ctx context.Context, db *sqlx.DB) {
	if modeFromEnv() != Shadow {
		return
	}
	process.watchEnforcing(ctx, db, enforcingRefreshEvery)
}

func (c *checker) watchEnforcing(ctx context.Context, db *sqlx.DB, every time.Duration) {
	if db == nil {
		return
	}
	c.mu.Lock()
	if c.watching[db] {
		c.mu.Unlock()
		return
	}
	c.watching[db] = true
	c.mu.Unlock()

	firstCtx, cancel := context.WithTimeout(ctx, enforcingFirstLoadBudget)
	_ = c.refreshEnforcing(firstCtx, db)
	cancel()
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = c.refreshEnforcing(ctx, db)
			}
		}
	}()
}

// refreshEnforcing reads the list once. A failed read keeps the last list
// that was read successfully: dropping it would turn a database blip into
// "nobody enforces".
func (c *checker) refreshEnforcing(ctx context.Context, db *sqlx.DB) error {
	readCtx, cancel := context.WithTimeout(ctx, enforcingReadBudget)
	set, err := c.loadEnforcing(readCtx, db)
	cancel()

	c.mu.Lock()
	next := enforcingState{}
	if current := c.enforcing[db]; current != nil {
		next = *current
	}
	if err == nil {
		next.set, next.loaded = set, true
	}
	c.enforcing[db] = &next
	c.mu.Unlock()

	if err == nil {
		enforcingRefreshes.WithLabelValues("ok").Inc()
		enforcingLoaded.Set(1)
		enforcingSize.Set(float64(len(set.organizations)))
		return nil
	}
	enforcingRefreshes.WithLabelValues("error").Inc()
	if next.loaded {
		c.noteMode(db, "enforcing_list_refresh_failed_kept_last", scope{})
		return err
	}
	// Never loaded: an enforcing organization is not protected from a cold
	// cache on this gateway yet. This is the state to alert on.
	c.noteAlarm(db, "enforcing_list_never_loaded")
	return err
}

func (c *checker) enforcingFor(db *sqlx.DB) *enforcingState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.enforcing[db]
}

// loadedLists returns every list read successfully so far. Lookups consult
// all of them, whichever pool the entry site was handed: a process may hold
// more than one pool on the platform database, and an organization that
// enforces must be enforced through each of them. Matching is by UUID, so a
// list from another pool can only ever raise.
func (c *checker) loadedLists() []*enforcingState {
	c.mu.Lock()
	defer c.mu.Unlock()
	var lists []*enforcingState
	for _, state := range c.enforcing {
		if state.loaded {
			lists = append(lists, state)
		}
	}
	return lists
}

// anyEnforcing reports whether a last good list names any organization.
func (c *checker) anyEnforcing() bool {
	for _, state := range c.loadedLists() {
		if len(state.set.organizations) > 0 {
			return true
		}
	}
	return false
}

// listedEnforcing reports whether the target belongs to an organization on
// a list, by organization id or by instance id. Either match is enough: a
// target that names an enforcing organization's instance under another
// organization's id is not a reason to relax.
func (c *checker) listedEnforcing(target Target, floor Mode) (scope, bool) {
	listed := scope{mode: strongest(floor, Enforce), organizationID: target.OrganizationID, instanceID: target.InstanceID}
	for _, state := range c.loadedLists() {
		if target.OrganizationID != "" {
			if _, ok := state.set.organizations[strings.ToLower(target.OrganizationID)]; ok {
				return listed, true
			}
		}
		if target.InstanceID != "" {
			if organizationID, ok := state.set.instances[strings.ToLower(target.InstanceID)]; ok {
				if listed.organizationID == "" {
					listed.organizationID = organizationID
				}
				return listed, true
			}
		}
	}
	return scope{}, false
}

// noteAlarm is noteMode at error level, with the same once-per-period bound.
func (c *checker) noteAlarm(db *sqlx.DB, kind string) {
	key := modeNoteKey{db: db, kind: kind}
	c.mu.Lock()
	now := c.now()
	if now.Before(c.modeNotes[key]) {
		c.mu.Unlock()
		return
	}
	c.modeNotes[key] = now.Add(modeNotePeriod)
	c.mu.Unlock()
	c.alarm("access entry: enforcing organizations not loaded; an enforcing organization may run in shadow on a cold cache", "kind", kind)
}
