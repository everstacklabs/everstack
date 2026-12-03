// Package entryaccess narrows an already verified user's instance admission.
// Callers MUST run their existing membership and credential checks first. This
// package never authenticates credentials and never grants membership.
package entryaccess

import (
	"context"
	"os"
	"strconv"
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
	"golang.org/x/sync/singleflight"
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

// A rejected platform cookie can still be a valid gateway-local cookie. Defer
// its host lookup into the policy load so shadow does not spend request time
// resolving a target it would only log. The lookup must read server instance
// configuration; key is only a cache discriminator, never an organization ID.
type targetResolverKey struct{}
type targetResolver struct {
	key     string
	resolve func(context.Context) (Target, error)
}

func WithTargetResolver(ctx context.Context, key string, resolve func(context.Context) (Target, error)) context.Context {
	return context.WithValue(ctx, targetResolverKey{}, targetResolver{key, resolve})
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
	organizationID, workspaceID, role string
	member, legacy                    bool
	bindings                          []access.Binding
	exclusions                        []access.Exclusion
	roles                             map[string]access.Role
}
type result struct {
	allowed                             bool
	organizationID, workspaceID, reason string
	expires                             time.Time
}
type cacheKey struct {
	db          *sqlx.DB
	target      Target
	userID      string
	path        string
	external    bool
	localDB     *sqlx.DB
	resolverKey string
}
type checker struct {
	mu         sync.Mutex
	entries    map[cacheKey]result
	flights    singleflight.Group
	now        func() time.Time
	load       func(context.Context, *sqlx.DB, Target, string) (snapshot, error)
	warn       func(string, ...any)
	legacyOnce sync.Once
	modeOnce   sync.Once
	warnings   map[cacheKey]time.Time
}

func newChecker() *checker {
	return &checker{entries: make(map[cacheKey]result), warnings: make(map[cacheKey]time.Time), now: time.Now, load: loadSnapshot,
		warn: func(message string, fields ...any) { logger.WithFields(fields...).Warn(message) }}
}

var process = newChecker()

// LogMode records the effective mode once during server startup.
func LogMode() { process.logMode(modeFromEnv()) }
func (c *checker) logMode(mode Mode) {
	c.modeOnce.Do(func() { logger.WithFields("mode", string(mode)).Info("access entry: effective mode") })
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

// Allowed applies EVS_ACCESS_ENTRY_MODE after the caller's existing membership
// check. Off does no work. Shadow logs refusals without changing the response.
// Enforce returns false on refusals and store errors; callers reuse their exact
// non-member response. No error details or credential material are logged.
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
	if mode == Off {
		return true
	}
	c.logMode(mode)
	resolver, hasResolver := ctx.Value(targetResolverKey{}).(targetResolver)
	if target.InstanceID == "" && !hasResolver && !Managed(ctx) && target.OrganizationID == "" && target.OrganizationSlug == "" {
		return true
	}
	key := cacheKey{db: db, target: target, userID: userID, path: path, external: external, localDB: localDB, resolverKey: resolver.key}
	c.mu.Lock()
	r, ok := c.entries[key]
	c.mu.Unlock()
	if ok && c.now().Before(r.expires) {
		return mode != Enforce || (r.allowed && ctx.Err() == nil)
	}
	// The first caller cannot cancel or shorten the shared load. Each enforce
	// waiter still observes its own deadline; shadow never waits on the channel.
	ch := c.flights.DoChan(flightKey(key), func() (any, error) {
		c.mu.Lock()
		cached, found := c.entries[key]
		c.mu.Unlock()
		if found && c.now().Before(cached.expires) {
			return cached, nil
		}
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
			}
		}
		if err == nil && loadTarget.InstanceID != "" {
			if localDB != nil {
				var identity string
				err = localDB.GetContext(loadCtx, &identity, `SELECT external_id FROM everstack.users WHERE id::text=$1`, userID)
				if err == nil {
					resolvedID, err = resolveCloudIdentity(loadCtx, db, identity)
				}
			} else if external {
				resolvedID, err = resolveCloudIdentity(loadCtx, db, userID)
			}
			if err != nil {
				value.reason = "identity_unresolved"
			} else {
				var s snapshot
				s, err = c.load(loadCtx, db, loadTarget, resolvedID)
				value = decide(resolvedID, s)
				if value.organizationID == "" {
					value.organizationID = loadTarget.OrganizationID
				}
				if err != nil {
					value.allowed = false
					value.reason = "store_unavailable"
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
		warningKey := key
		if err == nil {
			// Identity aliases and local/relay authentication for one platform
			// user share the same log budget, including host-resolver aliases.
			warningKey = cacheKey{db: db, target: Target{OrganizationID: value.organizationID, InstanceID: loadTarget.InstanceID}, userID: resolvedID, path: path}
		}
		if !value.allowed && !started.Before(c.warnings[warningKey]) {
			if len(c.warnings) >= 4096 {
				for k, expires := range c.warnings {
					if !started.Before(expires) {
						delete(c.warnings, k)
					}
				}
			}
			// Live warning records cannot be evicted early: that would allow
			// repeated warnings inside the mandatory 30-second window.
			c.warnings[warningKey] = c.now().Add(sessionlive.MaxCacheTTL)
			logDenial = true
		}
		c.mu.Unlock()
		if logDenial {
			// Do not log external subjects or credential material as a platform ID.
			c.warn("access entry: user would be denied", "organization_id", value.organizationID,
				"workspace_id", value.workspaceID, "user_id", resolvedIDIfKnown(resolvedID, external, err),
				"entry_path", path, "reason", value.reason, "mode", string(mode))
		}
		return value, nil
	})
	if mode == Shadow {
		return true
	}
	select {
	case value := <-ch:
		r = value.Val.(result)
		return r.allowed && c.now().Before(r.expires) && ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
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

func decide(userID string, s snapshot) result {
	r := result{organizationID: s.organizationID, workspaceID: s.workspaceID}
	switch {
	case !s.member:
		r.reason = "not_org_member"
	case s.role == "owner" || s.role == "admin":
		r.allowed = !access.Effective(userID, s.role, s.bindings, s.exclusions, s.roles, s.workspaceID).Empty()
	case s.legacy:
		r.allowed = true
	case s.workspaceID == "":
		r.reason = "workspace_missing"
	default:
		r.allowed = !access.Effective(userID, s.role, s.bindings, s.exclusions, s.roles, s.workspaceID).Empty()
		if !r.allowed {
			r.reason = "no_instance_permissions"
		}
	}
	return r
}

// Length delimiters avoid collisions without placing credentials in keys.
func flightKey(k cacheKey) string {
	return fmtKey(k.db, []string{k.target.OrganizationID, k.target.OrganizationSlug, k.target.InstanceID, k.userID, k.path, strconv.FormatBool(k.external), fmtKey(k.localDB, nil), k.resolverKey})
}
