package v1

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// scopeReadState is the process state of scoped reads: the key that signs
// page and resume tokens, the open streams, and the count cache.
type scopeReadState struct {
	key []byte

	mu       sync.Mutex
	byUser   map[string]int
	byTenant map[string]int

	counts scopeCountCache
}

// Open log streams per user and per tenant. A stream holds no history slot
// between polls, but each one polls every two seconds for as long as it
// stays open, so the number open at once is bounded.
var (
	scopeStreamsPerUser   = 4
	scopeStreamsPerTenant = 20
)

// errScopeStreams refuses a stream over either bound (429, with
// scopeStreamsMessage).
var errScopeStreams = errors.New("too many log streams")

const scopeStreamsMessage = "Too many live log streams are open. Close another Logs tab, or wait for one to end, and try again."

func newScopeReadState() *scopeReadState {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic("hosting scopes: no randomness for the token key: " + err.Error())
	}
	return &scopeReadState{key: key, byUser: map[string]int{}, byTenant: map[string]int{},
		counts: scopeCountCache{entries: map[[32]byte]scopeCountEntry{}}}
}

// SetHostingScopeTokenKey installs the key that signs scoped page and
// resume tokens. Every replica must use the same key, or a page token from
// one replica is refused by another (scope_changed, and the console starts
// again from page one). Without it, a random per-process key is used.
func (s *Server) SetHostingScopeTokenKey(key []byte) {
	if len(key) == 0 {
		return
	}
	if s.hostingScopeReads == nil {
		s.hostingScopeReads = newScopeReadState()
	}
	s.hostingScopeReads.key = append([]byte(nil), key...)
}

func (s *Server) scopeState() *scopeReadState {
	return s.hostingScopeReads
}

// sign is an HMAC over the JSON form of parts, so a token is only ever one
// this gateway issued for the same view, request and position.
func (st *scopeReadState) sign(parts ...any) string {
	mac := hmac.New(sha256.New, st.key)
	data, _ := json.Marshal(parts)
	mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (st *scopeReadState) verify(digest string, parts ...any) bool {
	return hmac.Equal([]byte(digest), []byte(st.sign(parts...)))
}

// openStream takes a stream slot for user and tenant, or refuses.
func (st *scopeReadState) openStream(tenant, user string) (release func(), err error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if user == "" || st.byUser[user] >= scopeStreamsPerUser || st.byTenant[tenant] >= scopeStreamsPerTenant {
		return nil, errScopeStreams
	}
	st.byUser[user]++
	st.byTenant[tenant]++
	var once sync.Once
	return func() {
		once.Do(func() {
			st.mu.Lock()
			defer st.mu.Unlock()
			if st.byUser[user]--; st.byUser[user] <= 0 {
				delete(st.byUser, user)
			}
			if st.byTenant[tenant]--; st.byTenant[tenant] <= 0 {
				delete(st.byTenant, tenant)
			}
		})
	}, nil
}

// The count cache keeps a trail for a minute. Its key holds the tenant,
// the resolved scope, the request window and filter, and the caller's view:
// membership, private right, retention days and both halves' member sets
// with their hidden machines. The retention refusal and the reader re-check
// run before every lookup, and a trail is stored only after its post-read
// fence check.
var (
	scopeCountTTL     = 60 * time.Second
	scopeCountEntries = 2048
)

type scopeCountEntry struct {
	at  time.Time
	out scopeCounts
}

type scopeCountCache struct {
	mu      sync.Mutex
	entries map[[32]byte]scopeCountEntry
}

func (c *scopeCountCache) get(key [32]byte, now time.Time) (scopeCounts, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || now.Sub(e.at) >= scopeCountTTL || now.Before(e.at) {
		return scopeCounts{}, false
	}
	return e.out.clone(), true
}

func (c *scopeCountCache) put(key [32]byte, out scopeCounts, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= scopeCountEntries {
		for k, e := range c.entries {
			if now.Sub(e.at) >= scopeCountTTL || now.Before(e.at) {
				delete(c.entries, k)
			}
		}
	}
	for k := range c.entries {
		if len(c.entries) < scopeCountEntries {
			break
		}
		delete(c.entries, k)
	}
	c.entries[key] = scopeCountEntry{at: now, out: out.clone()}
}

func (c scopeCounts) clone() scopeCounts {
	out := scopeCounts{Scope: c.Scope, Counts: make([]scopeCount, len(c.Counts))}
	for i, n := range c.Counts {
		if n.Count != nil {
			v := *n.Count
			n.Count = &v
		}
		out.Counts[i] = n
	}
	return out
}
