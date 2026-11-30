package issues

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Users cache bounds: a full users read is a scan over every span in the
// window, and the list is re-read on page changes, refetches after triage
// and other sorts over the same groups.
const (
	usersCacheTTL  = 60 * time.Second
	usersCacheSize = 128
)

// usersCacheKey identifies a users read: the tenant, the window, the source
// options and message search, and the exact set of groups. The tenant is
// part of the key, so one tenant's entry can never answer another's read.
func usersCacheKey(tenantID string, q UsersQuery, fingerprints []string) string {
	fps := append([]string(nil), fingerprints...)
	sort.Strings(fps)
	h := sha256.New()
	for _, fp := range fps {
		h.Write([]byte(fp))
		h.Write([]byte{0})
	}
	var b strings.Builder
	b.WriteString(tenantID)
	b.WriteByte(0)
	b.WriteString(strconv.FormatInt(q.From.UnixNano(), 10))
	b.WriteByte(0)
	b.WriteString(strconv.FormatInt(q.To.UnixNano(), 10))
	b.WriteByte(0)
	b.WriteString(strconv.FormatBool(q.SDKOnly))
	b.WriteByte(0)
	b.WriteString(q.Query)
	b.WriteByte(0)
	b.WriteString(hex.EncodeToString(h.Sum(nil)))
	return b.String()
}

type usersCacheEntry struct {
	r  usersResult
	at time.Time
}

// usersCache is a small in-memory cache of full users reads, bounded in
// size and age. Per gateway process; nothing is shared across replicas.
type usersCache struct {
	mu      sync.Mutex
	max     int
	ttl     time.Duration
	entries map[string]usersCacheEntry
}

func newUsersCache(max int, ttl time.Duration) *usersCache {
	return &usersCache{max: max, ttl: ttl, entries: make(map[string]usersCacheEntry, max)}
}

func (c *usersCache) get(key string, now time.Time) (usersResult, bool) {
	if c == nil {
		return usersResult{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return usersResult{}, false
	}
	if now.Sub(e.at) >= c.ttl {
		delete(c.entries, key)
		return usersResult{}, false
	}
	return e.r, true
}

// put stores a result. When full, it drops expired entries and then, if
// still full, the oldest one.
func (c *usersCache) put(key string, r usersResult, now time.Time) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[key]; !ok && len(c.entries) >= c.max {
		var oldestKey string
		var oldest time.Time
		for k, e := range c.entries {
			if now.Sub(e.at) >= c.ttl {
				delete(c.entries, k)
				continue
			}
			if oldestKey == "" || e.at.Before(oldest) {
				oldestKey, oldest = k, e.at
			}
		}
		if len(c.entries) >= c.max {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[key] = usersCacheEntry{r: r, at: now}
}
