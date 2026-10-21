package serve

import (
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
)

// Negative cache for Host -> tenant_config resolution (EVS-324 item 7).
//
// resolveInstanceFromHost runs for every request that carries a session
// cookie or bearer token, and its predicate (slug || '-' || right(...)) is
// not index-backed. Without a negative cache a flood of requests with
// made-up Host headers turns into a table scan each. Misses are remembered
// for a short TTL, so a tenant provisioned right after a miss becomes
// routable within seconds. Only a definite "no such row" is cached; errors
// (timeouts, a missing table on self-hosted) always go back to the DB.
//
// Positive answers are deliberately not cached here: status and membership
// can change, and the existing lookup is the source of truth for them.
const (
	hostNegativeCacheTTL        = 15 * time.Second
	hostNegativeCacheMaxEntries = 4096
)

// hostNegativeCacheNow is swapped by tests.
var hostNegativeCacheNow = time.Now

type hostNegativeKey struct {
	db    *sqlx.DB
	label string
}

type hostNegativeCache struct {
	mu      sync.Mutex
	entries map[hostNegativeKey]time.Time // key -> expiry
}

var unknownHostCache = &hostNegativeCache{entries: make(map[hostNegativeKey]time.Time)}

// known reports whether label was recently confirmed not to exist.
func (c *hostNegativeCache) known(db *sqlx.DB, label string) bool {
	key := hostNegativeKey{db: db, label: label}
	c.mu.Lock()
	defer c.mu.Unlock()
	expiry, ok := c.entries[key]
	if !ok {
		return false
	}
	if hostNegativeCacheNow().After(expiry) {
		delete(c.entries, key)
		return false
	}
	return true
}

// remember records a confirmed miss. The map is bounded: when full, expired
// entries are swept, and if it is still full it is reset. Losing entries
// only costs a DB lookup.
func (c *hostNegativeCache) remember(db *sqlx.DB, label string) {
	now := hostNegativeCacheNow()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= hostNegativeCacheMaxEntries {
		for k, expiry := range c.entries {
			if now.After(expiry) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= hostNegativeCacheMaxEntries {
			c.entries = make(map[hostNegativeKey]time.Time)
		}
	}
	c.entries[hostNegativeKey{db: db, label: label}] = now.Add(hostNegativeCacheTTL)
}
