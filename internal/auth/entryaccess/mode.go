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
	// One caller waits this long for a cold organization lookup. It is kept
	// well under the callers' own one-second lookup contexts.
	defaultModeBudget = 500 * time.Millisecond
	// The read for a server-resolved target may outlast the caller that
	// started it. Otherwise a store that answers in 600 ms would never fill
	// the cache, and a cold enforcing organization would stay at the floor
	// for as long as the store stayed that slow. Host-keyed reads get no such
	// allowance: their timeout is what pauses lookups on that branch.
	defaultModeReadBudget = 2 * time.Second
	// A failed lookup is not retried for this long, so an outage costs one
	// wait per target rather than one per request.
	modeRetryAfter = 5 * time.Second
	// Targets are server-resolved and few. Host-keyed lookups are driven by
	// the Host header, so they get their own smaller pool and can never
	// starve a server-resolved target's lookup.
	maxModeLoads         = 256
	maxResolverModeLoads = 64
	maxModeEntries       = 4096
)

// modeKey never contains request data other than the resolver's cache
// discriminator, and that only when the target has no instance yet.
type modeKey struct {
	db          *sqlx.DB
	target      Target
	resolverKey string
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

type modeNoteKey struct {
	db   *sqlx.DB
	kind string
}

// scope is what the mode lookup learned about the target, from the server's
// own rows. It fills a decision that has no snapshot behind it yet.
type scope struct {
	mode                       Mode
	organizationID, instanceID string
}

// resolveMode returns the effective mode for a target, and what the lookup
// learned about it. Only a shadow floor needs the organization's setting: off
// is the kill switch and enforce is already the maximum.
//
// Failure handling is asymmetric on purpose. A last known "enforce" is never
// downgraded by a failed or skipped read; only a successful read can lower it.
// With nothing known, a failure inherits the floor, so a database blip cannot
// deny anyone while no organization enforces.
func (c *checker) resolveMode(ctx context.Context, db *sqlx.DB, target Target, resolver targetResolver, useResolver bool, floor Mode) scope {
	known := scope{mode: floor, organizationID: target.OrganizationID, instanceID: target.InstanceID}
	if floor != Shadow || db == nil {
		return known
	}
	if target.InstanceID == "" && target.OrganizationID == "" && !useResolver {
		return known // No target to ask about; enforce floors deny this later.
	}
	key := modeKey{db: db, target: target}
	if useResolver {
		key.resolverKey = resolver.key
	}
	apply := func(e modeEntry) scope {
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
	if cached {
		fallback = apply(entry)
	}
	flight := c.modeFlights[key]
	if flight == nil {
		limit, inFlight := maxModeLoads, c.modeLoads
		if useResolver {
			limit, inFlight = maxResolverModeLoads, c.resolverModeLoads
			if now.Before(c.resolverModeSlowUntil[db]) {
				c.mu.Unlock()
				return fallback
			}
		}
		if inFlight >= limit {
			c.mu.Unlock()
			c.noteMode(db, "org_mode_lookup_saturated", fallback)
			return fallback
		}
		flight = &modeFlight{done: make(chan struct{})}
		c.modeFlights[key] = flight
		if useResolver {
			c.resolverModeLoads++
		} else {
			c.modeLoads++
		}
		go c.runModeLoad(ctx, key, flight, resolver, useResolver, entry, cached)
	}
	c.mu.Unlock()

	timer := time.NewTimer(c.modeBudget)
	defer timer.Stop()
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

func (c *checker) runModeLoad(ctx context.Context, key modeKey, flight *modeFlight, resolver targetResolver, useResolver bool, previous modeEntry, hadPrevious bool) {
	started := c.now()
	// Detached from the caller: a cancelled first caller must not fail the
	// lookup for everyone who joined it.
	readBudget := c.modeReadBudget
	if useResolver || readBudget < c.modeBudget {
		readBudget = c.modeBudget
	}
	loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readBudget)
	defer cancel()
	target, err := key.target, error(nil)
	definitive := false
	if useResolver {
		target, err = resolver.resolve(loadCtx)
		// An unknown host is an answer, not an outage: there is no
		// organization to ask about.
		if errors.Is(err, sql.ErrNoRows) {
			err, definitive = nil, true
			target = Target{}
		}
	}
	entry := modeEntry{organizationID: target.OrganizationID, instanceID: target.InstanceID}
	if err == nil && !definitive {
		entry.organizationID, entry.mode, err = c.loadMode(loadCtx, key.db, target)
	}
	if err != nil {
		entry.mode = ""
	}
	slow := err != nil && loadCtx.Err() != nil
	entry.expires = started.Add(sessionlive.MaxCacheTTL)

	c.mu.Lock()
	switch {
	case err == nil && useResolver && entry.instanceID == "":
		// Host-keyed misses are not stored: the key space is the Host header.
	case err == nil:
		c.storeMode(key, entry, started)
	case hadPrevious:
		// Keep the last value read successfully, and do not hammer the store.
		previous.retryAt = c.now().Add(modeRetryAfter)
		c.storeMode(key, previous, started)
		entry = previous
	case !useResolver:
		// Nothing known: inherit the floor, and remember that briefly. The
		// entry is expired, so it is never read as a fresh setting.
		c.storeMode(key, modeEntry{organizationID: entry.organizationID, instanceID: entry.instanceID, retryAt: c.now().Add(modeRetryAfter)}, started)
	}
	if useResolver && slow {
		// A hanging store must not add the budget to every request on the
		// host-resolved branch. Only timeouts trip this, never a fast error
		// that a crafted Host header could produce.
		c.resolverModeSlowUntil[key.db] = c.now().Add(modeRetryAfter)
	}
	flight.entry = entry
	delete(c.modeFlights, key)
	if useResolver {
		c.resolverModeLoads--
	} else {
		c.modeLoads--
	}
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
	c.modeNotes[key] = now.Add(sessionlive.MaxCacheTTL)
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
