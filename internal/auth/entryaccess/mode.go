package entryaccess

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/sessionlive"
	"github.com/jmoiron/sqlx"
)

// The organization's own setting can only raise the floor. Only "shadow" and
// "enforce" are settings; anything else (null, a typo, "off") inherits. This is
// deliberately not ParseMode: a stored "off" must never become a per-org kill
// switch, and an unrecognized value must not silently mean shadow-on-purpose.
func parseOrgMode(value string) Mode {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "enforce":
		return Enforce
	case "shadow":
		return Shadow
	}
	return ""
}

// strongest combines the global floor with an organization's setting. Off as
// the floor is the kill switch and wins over everything. Otherwise enforce
// beats shadow, whichever side asks for it.
func strongest(floor, org Mode) Mode {
	switch {
	case floor == Off:
		return Off
	case floor == Enforce || org == Enforce:
		return Enforce
	}
	return Shadow
}

const (
	// One caller waits this long for a cold organization lookup, host
	// resolution included. It is kept well under the callers' own one-second
	// lookup contexts.
	defaultModeBudget = 500 * time.Millisecond
	// The read for a server-resolved target may outlast the caller that
	// started it. Otherwise a store that answers in 600 ms would never fill
	// the cache, and a cold enforcing organization would stay at the floor
	// for as long as the store stayed that slow. Host lookups get no such
	// allowance: their timeout is what pauses lookups on that branch.
	defaultModeReadBudget = 2 * time.Second
	// A failed lookup is not retried for this long, so an outage costs one
	// wait per target rather than one per request.
	modeRetryAfter = 5 * time.Second
	// Targets are server-resolved and few. Host lookups are driven by the
	// Host header, so they get their own smaller pool and their own map, and
	// can never starve or evict a server-resolved target's entry.
	maxModeLoads   = 256
	maxHostLoads   = 64
	maxModeEntries = 4096
	maxHostEntries = 4096
	// A host that names no instance is remembered for this long, so a
	// client that keeps sending it costs one lookup per period, not one per
	// request. Short, because the answer changes when an instance is
	// created; capped, because the key space is the Host header.
	hostMissTTL   = 5 * time.Second
	maxHostMisses = 4096
)

// modeKey is a server-resolved target on one pool. It never contains request
// data: a request that arrives with only a host is first resolved to its
// target (see resolveHost) and then looked up under that target's key, the
// same entry every other path to the instance uses.
type modeKey struct {
	db     *sqlx.DB
	target Target
}

type modeEntry struct {
	mode                       Mode // "" inherits the floor
	organizationID, instanceID string
	expires                    time.Time
	// retryAt is set on a kept-after-failure entry: the stored mode is the
	// last one read successfully, and the next read is not attempted before.
	retryAt time.Time
}

type modeFlight struct {
	done  chan struct{}
	entry modeEntry
}

// hostKey is a normalized host on one pool. The hosts map holds hits only
// (hosts that name an instance), so its size is bounded by the number of
// real instance hosts, not by what a client can type into a Host header.
// Misses go to hostMisses, which such a client can fill without touching a
// known host or an organization's mode.
type hostKey struct {
	db  *sqlx.DB
	key string
}

type hostEntry struct {
	target  Target
	expires time.Time
	// retryAt is set when a refresh failed: the mapping is kept, and the
	// next refresh is not attempted before.
	retryAt time.Time
}

type hostState int

const (
	// hostUndetermined: the lookup could not be run or did not answer in
	// time. Nothing is known about the host.
	hostUndetermined hostState = iota
	// hostFound: the host names this instance.
	hostFound
	// hostNone: the lookup answered, and the host names no instance.
	hostNone
)

type hostFlight struct {
	done   chan struct{}
	target Target
	state  hostState
}

type modeNoteKey struct {
	db   *sqlx.DB
	kind string
}

// scope is what the mode lookup learned about the target, from the server's
// own rows. It fills a decision that has no snapshot behind it yet.
type scope struct {
	mode                       Mode
	organizationID, instanceID string
	// undetermined: the request named only a host, the host could not be
	// resolved in time, and at least one organization enforces. The mode is
	// Enforce and the request must be answered as unavailable.
	undetermined bool
}

// resolveMode returns the effective mode for a target, and what the lookup
// learned about it. Only a shadow floor needs the organization's setting: off
// is the kill switch and enforce is already the maximum.
//
// An organization on the enforcing list (see enforcing.go) is enforce without
// any per-organization read, whatever the cache holds. For the rest, failure
// handling is asymmetric on purpose. A last known "enforce" is never
// downgraded by a failed or skipped read; only a successful read can lower
// it. With nothing known, a failure inherits the floor, so a database blip
// cannot deny anyone while no organization enforces.
func (c *checker) resolveMode(ctx context.Context, db *sqlx.DB, target Target, resolver targetResolver, useResolver bool, floor Mode) scope {
	known := scope{mode: floor, organizationID: target.OrganizationID, instanceID: target.InstanceID}
	if floor != Shadow {
		return known
	}
	// A failed first list refresh cannot establish that this pool serves
	// only shadow organizations. A successful target lookup can still settle
	// the request. Without either answer, return a retryable outage.
	unavailable := scope{mode: Enforce, undetermined: true, organizationID: target.OrganizationID, instanceID: target.InstanceID}
	if db == nil {
		if Managed(ctx) {
			return unavailable
		}
		return known
	}
	list := c.enforcingFor(db)
	listLoaded := list != nil && list.loaded
	// One budget covers the host lookup and the organization read.
	timer := time.NewTimer(c.modeBudget)
	defer timer.Stop()
	if useResolver {
		resolved, state := c.resolveHost(ctx, db, resolver, timer.C)
		switch state {
		case hostNone:
			return known // No instance, so no organization to ask about.
		case hostUndetermined:
			if !listLoaded || c.anyEnforcing() {
				// Admitting at the floor here would let a caller who keeps
				// host lookups busy or slow stay in shadow on an enforcing
				// organization's instance. While nobody enforces, nothing
				// changes: the floor applies as before.
				return scope{mode: strongest(floor, Enforce), undetermined: true}
			}
			return known
		}
		target = resolved
		known.organizationID, known.instanceID = target.OrganizationID, target.InstanceID
	}
	if target.InstanceID == "" && target.OrganizationID == "" {
		return known // No target to ask about; enforce floors deny this later.
	}
	if listed, ok := c.listedEnforcing(target, floor); ok {
		return listed
	}
	key := modeKey{db: db, target: target}
	apply := func(e modeEntry) scope {
		if !listLoaded && e.mode != Enforce && !c.now().Before(e.expires) {
			return unavailable
		}
		s := scope{mode: strongest(floor, e.mode), organizationID: e.organizationID, instanceID: e.instanceID}
		if s.organizationID == "" {
			s.organizationID = target.OrganizationID
		}
		if s.instanceID == "" {
			s.instanceID = target.InstanceID
		}
		return s
	}

	c.mu.Lock()
	now := c.now()
	entry, cached := c.modes[key]
	if cached && (now.Before(entry.expires) || now.Before(entry.retryAt)) {
		c.mu.Unlock()
		return apply(entry)
	}
	// From here the entry, if any, is stale: usable only as a last known value.
	fallback := known
	if !listLoaded {
		fallback = unavailable
	}
	if cached {
		fallback = apply(entry)
	}
	flight := c.modeFlights[key]
	if flight == nil {
		if c.modeLoads >= maxModeLoads {
			c.mu.Unlock()
			c.noteMode(db, "org_mode_lookup_saturated", fallback)
			return fallback
		}
		flight = &modeFlight{done: make(chan struct{})}
		c.modeFlights[key] = flight
		c.modeLoads++
		go c.runModeLoad(ctx, key, flight, entry, cached)
	}
	c.mu.Unlock()

	select {
	case <-flight.done:
		// On failure this is the last value read successfully, else an
		// entry with no setting, which inherits the floor.
		return apply(flight.entry)
	case <-timer.C:
	case <-ctx.Done():
	}
	return fallback
}

func (c *checker) runModeLoad(ctx context.Context, key modeKey, flight *modeFlight, previous modeEntry, hadPrevious bool) {
	started := c.now()
	// Detached from the caller: a cancelled first caller must not fail the
	// lookup for everyone who joined it.
	readBudget := c.modeReadBudget
	if readBudget < c.modeBudget {
		readBudget = c.modeBudget
	}
	loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readBudget)
	defer cancel()
	target := key.target
	entry := modeEntry{organizationID: target.OrganizationID, instanceID: target.InstanceID}
	var err error
	entry.organizationID, entry.mode, err = c.loadMode(loadCtx, key.db, target)
	if err != nil {
		entry.mode = ""
	}
	if err == nil {
		entry.expires = started.Add(sessionlive.MaxCacheTTL)
	}

	c.mu.Lock()
	switch {
	case err == nil:
		c.storeMode(key, entry, started)
	case hadPrevious:
		// Keep the last value read successfully, and do not hammer the store.
		previous.retryAt = c.now().Add(modeRetryAfter)
		c.storeMode(key, previous, started)
		entry = previous
	default:
		// Nothing known: inherit the floor, and remember that briefly. The
		// entry is expired, so it is never read as a fresh setting.
		c.storeMode(key, modeEntry{organizationID: entry.organizationID, instanceID: entry.instanceID, retryAt: c.now().Add(modeRetryAfter)}, started)
	}
	flight.entry = entry
	delete(c.modeFlights, key)
	c.modeLoads--
	close(flight.done)
	c.mu.Unlock()

	if err != nil {
		kind := "org_mode_lookup_failed"
		if hadPrevious && previous.mode == Enforce {
			kind = "org_mode_lookup_failed_kept_enforce"
		}
		c.noteMode(key.db, kind, scope{mode: entry.mode, organizationID: entry.organizationID, instanceID: entry.instanceID})
	}
}

// resolveHost turns the resolver's host into the instance it names, from the
// server's own configuration. A known mapping is used at once, fresh or not:
// which instance a host names almost never changes, so an expired mapping is
// refreshed in the background and kept if the refresh fails. Forgetting it on
// a failure would let anyone who can slow host lookups down push a known
// instance back to "unknown". Only an answer replaces or removes a mapping.
//
// An unknown host waits for the lookup within the caller's budget. Lookups
// are coalesced per host, capped, and paused after a timeout, so the Host
// header cannot buy unbounded database work.
func (c *checker) resolveHost(ctx context.Context, db *sqlx.DB, resolver targetResolver, budget <-chan time.Time) (Target, hostState) {
	key := hostKey{db: db, key: resolver.key}
	c.mu.Lock()
	now := c.now()
	entry, cached := c.hosts[key]
	if cached && now.Before(entry.expires) {
		c.mu.Unlock()
		return entry.target, hostFound
	}
	if until, missed := c.hostMisses[key]; missed && !cached {
		if now.Before(until) {
			c.mu.Unlock()
			return Target{}, hostNone
		}
		delete(c.hostMisses, key)
	}
	flight := c.hostFlights[key]
	saturated := false
	if flight == nil && !now.Before(entry.retryAt) && !now.Before(c.resolverModeSlowUntil[db]) {
		if c.hostLoads < maxHostLoads {
			flight = &hostFlight{done: make(chan struct{})}
			c.hostFlights[key] = flight
			c.hostLoads++
			go c.runHostLoad(ctx, key, flight, resolver, entry, cached)
		} else {
			saturated = true
		}
	}
	c.mu.Unlock()
	if saturated {
		c.noteMode(db, "host_lookup_saturated", scope{})
	}
	if cached {
		return entry.target, hostFound
	}
	if flight == nil {
		return Target{}, hostUndetermined
	}
	select {
	case <-flight.done:
		return flight.target, flight.state
	case <-budget:
	case <-ctx.Done():
	}
	return Target{}, hostUndetermined
}

func (c *checker) runHostLoad(ctx context.Context, key hostKey, flight *hostFlight, resolver targetResolver, previous hostEntry, hadPrevious bool) {
	started := c.now()
	// Detached from the caller, like the organization read.
	loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.modeBudget)
	defer cancel()
	target, err := resolver.resolve(loadCtx)
	state := hostFound
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// An unknown host is an answer, not an outage.
		state, target, err = hostNone, Target{}, nil
	case err != nil:
		state, target = hostUndetermined, Target{}
	case target.InstanceID == "":
		state, target = hostNone, Target{}
	}
	slow := err != nil && loadCtx.Err() != nil

	c.mu.Lock()
	switch state {
	case hostFound:
		delete(c.hostMisses, key)
		c.storeHost(key, hostEntry{target: target, expires: started.Add(sessionlive.MaxCacheTTL)}, started)
	case hostNone:
		// Never stored with the hits: the key space is the Host header.
		delete(c.hosts, key)
		c.storeHostMiss(key, started)
	case hostUndetermined:
		if hadPrevious {
			previous.retryAt = c.now().Add(modeRetryAfter)
			c.hosts[key] = previous
			target, state = previous.target, hostFound
		}
	}
	if slow {
		// A hanging store must not add the budget to every request on the
		// host-resolved branch. Only timeouts trip this, never a fast error
		// that a crafted Host header could produce.
		c.resolverModeSlowUntil[key.db] = c.now().Add(modeRetryAfter)
	}
	flight.target, flight.state = target, state
	delete(c.hostFlights, key)
	c.hostLoads--
	close(flight.done)
	c.mu.Unlock()

	if err != nil {
		kind := "host_lookup_failed"
		if hadPrevious {
			kind = "host_lookup_failed_kept_last"
		}
		c.noteMode(key.db, kind, scope{organizationID: target.OrganizationID, instanceID: target.InstanceID})
	}
}

// storeHost bounds the host map. It never touches the mode cache: whatever a
// client does with the Host header, a server-resolved organization's entry
// stays where it is. Callers hold c.mu.
func (c *checker) storeHost(key hostKey, entry hostEntry, now time.Time) {
	if _, present := c.hosts[key]; !present && len(c.hosts) >= maxHostEntries {
		for k, v := range c.hosts {
			if !now.Before(v.expires) && !now.Before(v.retryAt) {
				delete(c.hosts, k)
			}
		}
		for k := range c.hosts {
			if len(c.hosts) < maxHostEntries {
				break
			}
			delete(c.hosts, k)
		}
	}
	c.hosts[key] = entry
}

// storeHostMiss bounds the map of hosts that name no instance. Callers hold
// c.mu.
func (c *checker) storeHostMiss(key hostKey, now time.Time) {
	if _, present := c.hostMisses[key]; !present && len(c.hostMisses) >= maxHostMisses {
		for k, until := range c.hostMisses {
			if !now.Before(until) {
				delete(c.hostMisses, k)
			}
		}
		for k := range c.hostMisses {
			if len(c.hostMisses) < maxHostMisses {
				break
			}
			delete(c.hostMisses, k)
		}
	}
	c.hostMisses[key] = now.Add(hostMissTTL)
}

// storeMode bounds the mode cache. Entries that keep a last known "enforce"
// are evicted last: dropping one would let a later failed read fall to the
// floor. Callers hold c.mu.
func (c *checker) storeMode(key modeKey, entry modeEntry, now time.Time) {
	if _, present := c.modes[key]; !present && len(c.modes) >= maxModeEntries {
		for k, v := range c.modes {
			if !now.Before(v.expires) && !now.Before(v.retryAt) && v.mode != Enforce {
				delete(c.modes, k)
			}
		}
		for _, sparing := range []bool{true, false} {
			if len(c.modes) < maxModeEntries {
				break
			}
			for k, v := range c.modes {
				if !sparing || v.mode != Enforce {
					delete(c.modes, k)
					break
				}
			}
		}
	}
	c.modes[key] = entry
}

const modeNotePeriod = sessionlive.MaxCacheTTL

// noteMode logs a mode lookup problem at most once per cache period per pool
// and kind. It never goes through c.warn, whose budget belongs to denials.
func (c *checker) noteMode(db *sqlx.DB, kind string, s scope) {
	key := modeNoteKey{db: db, kind: kind}
	c.mu.Lock()
	now := c.now()
	if now.Before(c.modeNotes[key]) {
		c.mu.Unlock()
		return
	}
	c.modeNotes[key] = now.Add(modeNotePeriod)
	c.mu.Unlock()
	c.note("access entry: organization mode unavailable", "kind", kind, "organization_id", s.organizationID, "instance_id", s.instanceID, "using_mode", string(s.mode))
}

// EffectiveMode reports the mode that applies to a server-resolved target:
// the stronger of the global floor and the organization's own setting, with a
// floor of off disabling every check. A standalone gateway reports off. It
// reads the same 30 second cache as the entry check.
func EffectiveMode(ctx context.Context, db *sqlx.DB, target Target) Mode {
	return process.effectiveMode(ctx, db, target, modeFromEnv())
}

func (c *checker) effectiveMode(ctx context.Context, db *sqlx.DB, target Target, floor Mode) Mode {
	if floor == Off {
		return Off
	}
	resolver, hasResolver := ctx.Value(targetResolverKey{}).(targetResolver)
	if standalone(ctx, target, hasResolver) {
		return Off
	}
	return c.resolveMode(ctx, db, target, resolver, hasResolver && target.InstanceID == "", floor).mode
}

// standalone is a self-hosted gateway with no platform behind it: there is no
// target and nothing to check. Decided by server configuration only.
func standalone(ctx context.Context, target Target, hasResolver bool) bool {
	return target.InstanceID == "" && !hasResolver && !Managed(ctx) && target.OrganizationID == "" && target.OrganizationSlug == ""
}
