// Package entryaccess narrows an already verified user's instance admission.
// Callers MUST run their existing membership and credential checks first. This
// package never authenticates credentials and never grants membership.
package entryaccess

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/sessionlive"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/jmoiron/sqlx"
)

type Mode string

const (
	Off     Mode = "off"
	Shadow  Mode = "shadow"
	Enforce Mode = "enforce"
)

// ParseMode defaults empty and unrecognized values to shadow.
func ParseMode(value string) Mode {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "off":
		return Off
	case "enforce":
		return Enforce
	default:
		return Shadow
	}
}

func modeFromEnv() Mode {
	value, set := os.LookupEnv("EVS_ACCESS_ENTRY_MODE")
	if !set {
		value = os.Getenv("MF_ACCESS_ENTRY_MODE")
	}
	return ParseMode(value)
}

// Target identifies server-resolved instance configuration, NEVER routing
// headers, request bodies or token org claims. InstanceID may come from a
// verified signed token only after the caller's existing ownership check.
// An empty InstanceID is permitted only on a standalone self-hosted gateway.
// OrganizationSlug supports legacy tenant_config rows lacking an org UUID.
// When OrganizationID is empty it is resolved from the instance's own row.
type Target struct{ OrganizationID, OrganizationSlug, InstanceID string }

type recheckKey struct{}

// ForRecheck requires a new authorization lookup for an open connection.
// Concurrent refreshes still share a single in-flight read and its budget.
func ForRecheck(ctx context.Context) context.Context {
	return context.WithValue(ctx, recheckKey{}, true)
}

type authorizationDBKey struct{}

// WithAuthorizationDB installs the server-opened platform pool, including nil
// when configuration requested a platform pool but opening it failed.
func WithAuthorizationDB(ctx context.Context, db *sqlx.DB) context.Context {
	return context.WithValue(ctx, authorizationDBKey{}, db)
}
func AuthorizationDBFromContext(ctx context.Context) (*sqlx.DB, bool) {
	db, ok := ctx.Value(authorizationDBKey{}).(*sqlx.DB)
	return db, ok
}

// A rejected platform cookie can still be a valid gateway-local cookie. Its
// host lookup is deferred to the entry check. Under a shadow floor the check
// runs it once, within a short budget, to learn which organization the host
// belongs to (an enforcing organization must be enforced on this branch too),
// and again inside the policy load. With no platform pool there is no setting
// to read and the lookup stays entirely in the detached load. The lookup must
// read server instance configuration; key is only a cache discriminator,
// never an organization ID.
type targetResolverKey struct{}
type targetResolver struct {
	key     string
	resolve func(context.Context) (Target, error)
}

func WithTargetResolver(ctx context.Context, key string, resolve func(context.Context) (Target, error)) context.Context {
	// The key is a Host header in practice. It is normalized here, once, so
	// every cache and every coalesced load keyed by it sees one spelling per
	// host: no caller can reach a fresh key by changing case, adding a port
	// or a trailing dot.
	return context.WithValue(ctx, targetResolverKey{}, targetResolver{NormalizeHost(key), resolve})
}

// NormalizeHost canonicalises a Host header: lowercase (DNS is not case
// sensitive), no port, no trailing dot. The gateway's host lookup uses this
// same function, so two spellings share a resolver key exactly when the
// lookup treats them as one host.
func NormalizeHost(host string) string {
	host = strings.TrimSpace(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(host, ".")
	return strings.ToLower(host)
}

type targetContextKey struct{}

// WithTarget carries server-resolved configuration through a rejected cookie
// branch without exposing authenticated tenant scope to downstream handlers.
// It grants no identity. Only host/configuration resolvers may call it.
func WithTarget(ctx context.Context, target Target) context.Context {
	return context.WithValue(ctx, targetContextKey{}, target)
}

// FromContext reads either shared-gateway configuration or the direct
// gateway's host-resolved scope. Neither comes from client routing headers.
func FromContext(ctx context.Context) Target {
	if target, ok := ctx.Value(targetContextKey{}).(Target); ok {
		return target
	}
	if tc := tenant.ConfigFromContext(ctx); tc != nil {
		return Target{OrganizationID: tc.OrganizationID, OrganizationSlug: tc.OrgSlug, InstanceID: tc.InstanceID}
	}
	if scope, ok := contextkeys.RequestInstanceScopeFromContext(ctx); ok {
		return Target{OrganizationID: scope.OrganizationID, InstanceID: scope.InstanceID}
	}
	return Target{}
}

type snapshot struct {
	membershipID                      string
	organizationID, workspaceID, role string
	member, legacy                    bool
	bindings                          []access.Binding
	exclusions                        []access.Exclusion
	roles                             map[string]access.Role
}
type result struct {
	membershipID                        string
	readStarted                         time.Time
	allowed                             bool
	organizationID, workspaceID, reason string
	expires                             time.Time
	// role and perms are what decide computed; perms is shared by every
	// reader of a cached result and is never written after decide returns.
	role  string
	perms access.Set
	// userID is the platform user the policy was evaluated for, instanceID
	// the instance it was evaluated on. Both come from server rows.
	userID, instanceID string
	// loaded: a complete, error-free read stands behind this result.
	// unavailable: it failed for a reason that says nothing about the person
	// (store error, timeout), as opposed to a definitive refusal.
	loaded, unavailable bool
}

// outcome is one request's view of a result under its effective mode.
type outcome struct {
	result
	mode    Mode
	scope   scope
	pending *pendingLoad
	// admit is what Allowed* returns. known says result is a real policy
	// answer. unavailable says a refusal is an outage, not a verdict.
	admit, known, unavailable bool
}
type cacheKey struct {
	membership  bool
	db          *sqlx.DB
	target      Target
	userID      string
	path        string
	external    bool
	localDB     *sqlx.DB
	resolverKey string
	storedUser  bool
}

const maxDetachedLoads = 128
const maxWarnings = 4096

// One broadcast channel per load, with no retained per-request waiters.
type pendingLoad struct {
	userID string
	done   chan struct{}
	value  result
}

type warningKey struct {
	db                                               *sqlx.DB
	userID, path, reason, organizationID, instanceID string
}

type checker struct {
	mu              sync.Mutex
	entries         map[cacheKey]result
	flights         map[cacheKey]*pendingLoad
	capacityChanged chan struct{}
	now             func() time.Time
	load            func(context.Context, *sqlx.DB, Target, string) (snapshot, error)
	warn            func(string, ...any)
	legacyOnce      sync.Once
	modeOnce        sync.Once
	warnings        map[warningKey]time.Time

	// Per-organization mode, resolved from the target before the load. Only
	// server-resolved targets are keys here; a host is first turned into its
	// target through hosts, a separate map with its own bound.
	modes                map[modeKey]modeEntry
	modeFlights          map[modeKey]*modeFlight
	modeLoads, hostLoads int
	hosts                map[hostKey]hostEntry
	hostFlights          map[hostKey]*hostFlight
	// hostMisses remembers, briefly, hosts that name no instance. It is a
	// separate map so that Host headers can only ever push out each other.
	hostMisses            map[hostKey]time.Time
	resolverModeSlowUntil map[*sqlx.DB]time.Time
	modeNotes             map[modeNoteKey]time.Time
	loadMode              func(context.Context, *sqlx.DB, Target) (string, Mode, error)
	note, alarm           func(string, ...any)
	// The organizations that enforce, per platform pool, refreshed in the
	// background once WatchEnforcingOrganizations is called for the pool.
	enforcing     map[*sqlx.DB]*enforcingState
	watching      map[*sqlx.DB]bool
	loadEnforcing func(context.Context, *sqlx.DB) (enforcingSet, error)
	// modeBudget is how long one request waits for the organization read;
	// modeReadBudget is how long that read may run for a server-resolved
	// target, so a slow store still fills the cache for the next request.
	modeBudget, modeReadBudget, enforceBudget time.Duration
}

// Under an enforcing mode a request waits this long for a slot plus the
// snapshot, on its own clock: a caller's shorter lookup deadline does not
// shorten it, and running out reads as an outage rather than a refusal.
const defaultEnforceBudget = 2 * time.Second

func newChecker() *checker {
	return &checker{entries: make(map[cacheKey]result), warnings: make(map[warningKey]time.Time), flights: make(map[cacheKey]*pendingLoad), capacityChanged: make(chan struct{}), now: time.Now, load: loadSnapshot,
		warn:  func(message string, fields ...any) { logger.WithFields(fields...).Warn(message) },
		modes: make(map[modeKey]modeEntry), modeFlights: make(map[modeKey]*modeFlight), resolverModeSlowUntil: make(map[*sqlx.DB]time.Time), modeNotes: make(map[modeNoteKey]time.Time),
		hosts: make(map[hostKey]hostEntry), hostFlights: make(map[hostKey]*hostFlight), hostMisses: make(map[hostKey]time.Time),
		enforcing: make(map[*sqlx.DB]*enforcingState), watching: make(map[*sqlx.DB]bool), loadEnforcing: loadEnforcingOrganizations,
		loadMode: loadOrgMode, note: func(message string, fields ...any) { logger.WithFields(fields...).Warn(message) },
		alarm:      func(message string, fields ...any) { logger.WithFields(fields...).Error(message) },
		modeBudget: defaultModeBudget, modeReadBudget: defaultModeReadBudget, enforceBudget: defaultEnforceBudget}
}

var process = newChecker()

// LogMode records the global floor once during server startup. An organization
// may raise it for its own instances; see EffectiveMode.
func LogMode() { process.logMode(modeFromEnv()) }
func (c *checker) logMode(mode Mode) {
	c.modeOnce.Do(func() {
		logger.WithFields("mode", string(mode)).Info("access entry: floor mode (an organization may raise it)")
	})
}

var managedGateway atomic.Bool

// SetManagedGateway receives the same server configuration flag as enterprise
// entitlements. Keeping the flag here avoids an enterprise-build import cycle:
// enterprise's HTTP context adapters themselves depend on entryaccess.
func SetManagedGateway(managed bool) { managedGateway.Store(managed) }

// Managed is determined only by server configuration: a configured platform
// pool (recorded by ManagedGateway), platform DSN, or tenant configuration.
// A pure standalone gateway has none of these, even when its local DB is open.
func Managed(ctx context.Context) bool {
	_, platformConfigured := AuthorizationDBFromContext(ctx)
	return platformConfigured || managedGateway.Load() || strings.TrimSpace(os.Getenv("EVS_PLATFORM_DSN")) != "" || tenant.ConfigFromContext(ctx) != nil
}

// HumanPrincipal excludes API-key identities, including historical hash aliases.
func HumanPrincipal(id string) bool {
	return !strings.HasPrefix(id, "apikey:") && !strings.HasPrefix(id, "user_")
}

// Allowed applies the effective mode after the caller's existing membership
// check. Off does no work. Shadow logs refusals without changing the response.
// Enforce returns false on refusals and store errors; callers reuse their exact
// non-member response. No error details or credential material are logged.
// The effective mode is the stronger of EVS_ACCESS_ENTRY_MODE and the target
// organization's own setting; see Decide for the full answer.
func Allowed(ctx context.Context, db *sqlx.DB, userID string, target Target, path string) bool {
	return process.allowed(ctx, db, userID, target, path, modeFromEnv())
}

// AllowedCloudIdentity accepts only a verified cloud subject/external ID, or
// the external_id persisted on a verified local session's user. Never substitute
// a gateway-local UUID or an unverified email. Resolution is part of the shared
// detached load so shadow does not spend the request's deadline on it either.
func AllowedCloudIdentity(ctx context.Context, db *sqlx.DB, identity string, target Target, path string) bool {
	return process.check(ctx, db, identity, target, path, modeFromEnv(), true, nil)
}

// AllowedLocalUser maps a gateway-local session user through its persisted
// cloud identity when policy and session data live in different databases.
func AllowedLocalUser(ctx context.Context, platformDB, localDB *sqlx.DB, userID string, target Target, path string) bool {
	if platformDB == localDB {
		return Allowed(ctx, platformDB, userID, target, path)
	}
	return process.check(ctx, platformDB, userID, target, path, modeFromEnv(), true, localDB)
}

func (c *checker) allowed(ctx context.Context, db *sqlx.DB, userID string, target Target, path string, mode Mode) bool {
	return c.check(ctx, db, userID, target, path, mode, false, nil)
}

func (c *checker) check(ctx context.Context, db *sqlx.DB, userID string, target Target, path string, mode Mode, external bool, localDB *sqlx.DB) bool {
	return c.checkIdentity(ctx, db, userID, target, path, mode, external, localDB, false)
}

// AllowedStoredUser handles human IDs persisted by SSH key and token creation.
// Those IDs are platform UUIDs for cloud sessions and gateway-local UUIDs for
// local sessions. Resolve a local row's external identity when present; only
// an absent local row permits interpreting the ID directly on the platform.
func AllowedStoredUser(ctx context.Context, platformDB, localDB *sqlx.DB, userID string, target Target, path string) bool {
	if platformDB == localDB {
		return Allowed(ctx, platformDB, userID, target, path)
	}
	return process.checkIdentity(ctx, platformDB, userID, target, path, modeFromEnv(), false, localDB, true)
}

// checkIdentity is the Allowed* answer: the decision's admission and nothing
// else. mode is the global floor; the organization may raise it.
func (c *checker) checkIdentity(ctx context.Context, db *sqlx.DB, userID string, target Target, path string, mode Mode, external bool, localDB *sqlx.DB, storedUser bool) bool {
	return c.evaluate(ctx, db, userID, target, path, mode, external, localDB, storedUser).admit
}

// callerGone reports an explicit cancellation (the client went away), as
// opposed to a caller deadline, which the enforce budget deliberately outlives.
func callerGone(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }

func (c *checker) evaluate(ctx context.Context, db *sqlx.DB, userID string, target Target, path string, floor Mode, external bool, localDB *sqlx.DB, storedUser bool) outcome {
	unchecked := outcome{mode: Off, admit: true, scope: scope{mode: Off, organizationID: target.OrganizationID, instanceID: target.InstanceID}}
	if floor == Off {
		return unchecked
	}
	c.logMode(floor)
	resolver, hasResolver := ctx.Value(targetResolverKey{}).(targetResolver)
	if standalone(ctx, target, hasResolver) {
		// Nothing to check on a standalone gateway, whatever the floor says.
		return unchecked
	}
	resolverKey := ""
	if target.InstanceID == "" {
		resolverKey = resolver.key
	}
	// The organization, and so the mode, comes from the target before any
	// policy is read. Nothing below can change which mode applies.
	sc := c.resolveMode(ctx, db, target, resolver, hasResolver && target.InstanceID == "", floor)
	if sc.undetermined {
		// The host could not be turned into an instance in time, and some
		// organization enforces. It may be one of that organization's
		// instances, so this is an outage, never an admission at the floor.
		return outcome{mode: sc.mode, scope: sc, unavailable: true}
	}
	mode := sc.mode
	// Shadow always admits. Enforce admits a positive answer, and marks a
	// refusal that came from a failed read as an outage, not a verdict.
	settled := func(r result) outcome {
		o := outcome{result: r, mode: mode, scope: sc, known: r.loaded}
		if mode != Enforce {
			o.admit = true
			return o
		}
		o.admit, o.unavailable = r.allowed, r.unavailable
		return o
	}
	unavailable := outcome{mode: mode, scope: sc, unavailable: true}
	key := cacheKey{db: db, target: target, userID: userID, path: path, external: external, localDB: localDB, resolverKey: resolverKey, storedUser: storedUser}
	key.membership = ctx.Value(membershipLookup{}) == true
	// One budget covers the wait for a slot and the wait for the load. It is
	// this request's own: a caller's shorter lookup deadline does not end it,
	// only an explicit cancellation does.
	var budget <-chan time.Time
	if mode == Enforce {
		timer := time.NewTimer(c.enforceBudget)
		defer timer.Stop()
		budget = timer.C
	}
	done := ctx.Done()
	// Admission and coalescing are atomic. Shadow never waits for capacity;
	// enforce waits for a slot within its budget. A caller that runs out of
	// budget before a slot is available is refused as unavailable, even if
	// the occupying loads are still within their independent deadlines.
	var flight *pendingLoad
	for {
		c.mu.Lock()
		if existing := c.flights[key]; existing != nil {
			flight = existing
			c.mu.Unlock()
			break
		}
		r, ok := c.entries[key]
		if ok && c.now().Before(r.expires) && ctx.Value(recheckKey{}) != true {
			c.mu.Unlock()
			o := settled(r)
			if mode == Enforce && o.admit && ctx.Err() != nil {
				// A caller that arrived already expired gets no admission.
				o.admit, o.unavailable = false, true
			}
			return o
		}
		if len(c.flights) < maxDetachedLoads {
			flight = &pendingLoad{userID: userID, done: make(chan struct{})}
			c.flights[key] = flight
			c.mu.Unlock()
			go func() {
				value := c.loadDecision(ctx, key, resolver, hasResolver, mode)
				c.mu.Lock()
				flight.value = value
				delete(c.flights, key)
				close(flight.done)
				close(c.capacityChanged)
				c.capacityChanged = make(chan struct{})
				c.mu.Unlock()
			}()
			break
		}
		changed := c.capacityChanged
		c.mu.Unlock()
		if mode == Shadow {
			return outcome{mode: mode, scope: sc, admit: true}
		}
		select {
		case <-changed:
		case <-budget:
			return unavailable
		case <-done:
			if callerGone(ctx) {
				return unavailable
			}
			done = nil // A caller deadline: keep waiting on this request's budget.
		}
	}
	if mode == Shadow {
		// Normal shadow admission is still immediate. Operations requiring a
		// verified grant can join this exact load, including its identity mapping.
		return outcome{mode: mode, scope: sc, admit: true, pending: flight}
	}
	for {
		select {
		case <-flight.done:
			r := flight.value
			if !c.now().Before(r.expires) {
				return unavailable
			}
			o := settled(r)
			if o.admit && callerGone(ctx) {
				o.admit, o.unavailable = false, true
			}
			return o
		case <-budget:
			return unavailable
		case <-done:
			if callerGone(ctx) {
				return unavailable
			}
			done = nil
		}
	}
}

func (c *checker) loadDecision(ctx context.Context, key cacheKey, resolver targetResolver, hasResolver bool, mode Mode) result {
	target, userID, db, path := key.target, key.userID, key.db, key.path
	external, localDB, storedUser := key.external, key.localDB, key.storedUser

	started := c.now()
	loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	value := result{organizationID: target.OrganizationID, reason: "target_missing"}
	resolvedID := userID
	var err error
	loadTarget := target
	if loadTarget.InstanceID == "" && hasResolver {
		loadTarget, err = resolver.resolve(loadCtx)
		if err != nil {
			value.reason = "target_unresolved"
			// An unknown host is a definitive answer; anything else may be
			// the store, and says nothing about the person.
			value.unavailable = !errors.Is(err, sql.ErrNoRows)
		}
	}
	if err == nil && loadTarget.InstanceID != "" {
		if localDB != nil {
			// external_id is null for a purely local account. That is a
			// person with no platform identity, not a failed lookup.
			var identity sql.NullString
			err = localDB.GetContext(loadCtx, &identity, `SELECT external_id FROM everstack.users WHERE id::text=$1`, userID)
			if errors.Is(err, sql.ErrNoRows) && storedUser {
				err = nil
			} else if err == nil {
				resolvedID, err = resolveCloudIdentity(loadCtx, db, identity.String)
			}
		} else if external {
			resolvedID, err = resolveCloudIdentity(loadCtx, db, userID)
		}
		if err != nil {
			value.reason = "identity_unresolved"
			// "No such person" (or no local row) is definitive. A failed
			// lookup is not.
			value.unavailable = !errors.Is(err, errIdentityUnresolved) && !errors.Is(err, sql.ErrNoRows)
		} else {
			var s snapshot
			s, err = c.load(loadCtx, db, loadTarget, resolvedID)
			value = decide(resolvedID, s)
			value.userID, value.instanceID = resolvedID, loadTarget.InstanceID
			if value.organizationID == "" {
				value.organizationID = loadTarget.OrganizationID
			}
			if err != nil {
				value.allowed = false
				value.reason = "store_unavailable"
				value.unavailable = true
			}
			if s.legacy && err == nil {
				c.legacyOnce.Do(func() { c.warn("access entry: bindings table absent; using organization membership") })
			}
		}
	}
	// A misbehaving store cannot publish a positive result past the load bound.
	if loadCtx.Err() != nil || !c.now().Before(started.Add(sessionlive.MaxCacheTTL)) {
		err = context.DeadlineExceeded
		value.allowed = false
		value.reason = "store_unavailable"
		value.unavailable = true
	}
	if value.unavailable || !value.allowed {
		// A refusal or a failed read carries no permissions, whatever a
		// partial snapshot computed.
		value.perms = nil
	}
	value.loaded = !value.unavailable
	if key.membership {
		value.readStarted = started
	}
	value.expires = started.Add(sessionlive.MaxCacheTTL)
	c.mu.Lock()
	// Never cache store/resolution errors. A separate expiring warning ledger
	// suppresses repeated failures without serving them as policy decisions.
	if err == nil {
		prune(c.entries, started)
		c.entries[key] = value
	}
	logDenial := false
	warning := warningKey{db: db, userID: userID, path: path, reason: value.reason}
	if err == nil {
		// Identity aliases and local/relay authentication for one platform
		// user share the same log budget, including host-resolver aliases.
		warning = warningKey{db: db, organizationID: value.organizationID, instanceID: loadTarget.InstanceID, userID: resolvedID, path: path}
	}
	if !value.allowed && !started.Before(c.warnings[warning]) {
		if len(c.warnings) >= maxWarnings {
			for k, expires := range c.warnings {
				if !started.Before(expires) {
					delete(c.warnings, k)
				}
			}
		}
		// Live warning records cannot be evicted early: that would allow
		// repeated warnings inside the mandatory 30-second window.
		if len(c.warnings) < maxWarnings {
			c.warnings[warning] = c.now().Add(sessionlive.MaxCacheTTL)
			logDenial = true
		}
	}
	c.mu.Unlock()
	if logDenial {
		// Do not log external subjects or credential material as a platform ID.
		c.warn("access entry: user would be denied", "organization_id", value.organizationID,
			"workspace_id", value.workspaceID, "user_id", resolvedIDIfKnown(resolvedID, external, err),
			"entry_path", path, "reason", value.reason, "mode", string(mode))
	}
	return value
}

func resolvedIDIfKnown(id string, external bool, err error) string {
	if external && err != nil {
		return ""
	}
	return id
}

// Bound decision memory. Eviction can only cause earlier revalidation.
func prune(entries map[cacheKey]result, now time.Time) {
	if len(entries) < 4096 {
		return
	}
	for k, v := range entries {
		if !now.Before(v.expires) {
			delete(entries, k)
		}
	}
	if len(entries) >= 4096 {
		for k := range entries {
			delete(entries, k)
			break
		}
	}
}

// decide keeps the permission set it computes; entry is "the set is not
// empty". Owners and admins hold the full built-in set. Without the bindings
// table (legacy) a member holds the built-in set of their organization role.
// An unknown organization role is the viewer set in both cases (logged by the
// snapshot read). The set is fresh here and never written afterwards.
func decide(userID string, s snapshot) result {
	r := result{organizationID: s.organizationID, workspaceID: s.workspaceID, membershipID: s.membershipID}
	if !s.member {
		r.reason = "not_org_member"
		return r
	}
	r.role = s.role
	switch {
	case s.role == "owner" || s.role == "admin":
		r.perms = access.Effective(userID, s.role, s.bindings, s.exclusions, s.roles, s.workspaceID)
		r.allowed = !r.perms.Empty()
	case s.legacy:
		r.perms = access.Effective(userID, s.role, []access.Binding{{BuiltinRole: "org_role"}}, nil, nil, "")
		r.allowed = true
	case s.workspaceID == "":
		r.reason = "workspace_missing"
	default:
		r.perms = access.Effective(userID, s.role, s.bindings, s.exclusions, s.roles, s.workspaceID)
		r.allowed = !r.perms.Empty()
		if !r.allowed {
			r.reason = "no_instance_permissions"
			r.perms = nil
		}
	}
	return r
}
