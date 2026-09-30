// Package tenantstatus answers "may this managed instance run work right
// now?" for the gateway process, which serves every managed tenant from one
// pool and has no controlplane in-process (docs/design/instance-over-limit.md).
//
// The source of truth is everstack.tenant_config.status on the platform
// database. A tenant whose row says anything but "active" (an over-limit
// pause, a user stop) must not serve requests, fire triggers, run schedules,
// consume channel messages or hold sandboxes. Lookups are cached for a short
// TTL so hot paths cost one primary-key read per tenant per interval.
//
// Unknown tenants are active: gateway tenant ids also include self-hosted
// tenants and organization-id aliases that have no tenant_config row. A
// lookup error is also treated as active (and logged) so a platform DB blip
// cannot take every tenant down; the next lookup after the TTL retries.
package tenantstatus

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jmoiron/sqlx"
)

// DefaultTTL is how stale a cached status may be. It bounds how long a
// paused instance keeps running work on a replica after the pause.
const DefaultTTL = 30 * time.Second

// Over-limit pause reasons, mirrored from internal/controlplane (which the
// gateway cannot import).
const (
	ReasonOverLimitChoice    = "over_limit_choice"
	ReasonOverLimitAuto      = "over_limit_auto"
	ReasonExtraBillingUnpaid = "extra_billing_unpaid"
)

// IsOverLimitReason reports whether a pause came from the instance-limit flow.
func IsOverLimitReason(reason string) bool {
	switch reason {
	case ReasonOverLimitChoice, ReasonOverLimitAuto, ReasonExtraBillingUnpaid:
		return true
	}
	return false
}

// Tenant is one tenant_config row as far as pausing is concerned.
type Tenant struct {
	InstanceID   string `db:"instance_id"`
	OrgSlug      string `db:"org_slug"`
	Status       string `db:"status"`
	PausedReason string `db:"paused_reason"`
}

// Active reports whether the tenant may serve and run work. Only a paused
// row (an over-limit pause or a user stop, which the controlplane records
// as paused) stops it; provisioning and other transitional states are left
// to the paths that already handle them.
func (t Tenant) Active() bool { return t.Status != "paused" }

type entry struct {
	tenant Tenant
	found  bool
	at     time.Time
}

// Checker caches tenant status by instance id and by request host. A nil
// *Checker reports every tenant active, so callers can install it
// unconditionally.
type Checker struct {
	db  *sqlx.DB
	ttl time.Duration
	now func() time.Time

	mu     sync.Mutex
	byID   map[string]entry
	byHost map[string]entry

	touchMu  sync.Mutex
	touched  map[string]time.Time
	touchGap time.Duration
}

// New builds a checker over the platform database (the one that holds
// everstack.tenant_config). ttl <= 0 uses DefaultTTL.
func New(db *sqlx.DB, ttl time.Duration) *Checker {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Checker{
		db: db, ttl: ttl, now: time.Now,
		byID: map[string]entry{}, byHost: map[string]entry{},
		touched: map[string]time.Time{}, touchGap: time.Minute,
	}
}

// SetClock overrides time for tests.
func (c *Checker) SetClock(now func() time.Time) { c.now = now }

func (c *Checker) cached(m map[string]entry, key string) (entry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := m[key]
	if !ok || c.now().Sub(e.at) >= c.ttl {
		return entry{}, false
	}
	return e, true
}

func (c *Checker) store(m map[string]entry, key string, e entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e.at = c.now()
	m[key] = e
}

// Lookup returns the tenant_config row for an instance id (found=false when
// there is none).
func (c *Checker) Lookup(ctx context.Context, instanceID string) (Tenant, bool, error) {
	instanceID = strings.TrimSpace(instanceID)
	if c == nil || c.db == nil || instanceID == "" {
		return Tenant{}, false, nil
	}
	if e, ok := c.cached(c.byID, instanceID); ok {
		return e.tenant, e.found, nil
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var t Tenant
	err := c.db.GetContext(qctx, &t, selectTenant+`WHERE tc.instance_id::text = $1`, instanceID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.store(c.byID, instanceID, entry{})
		return Tenant{}, false, nil
	case err != nil:
		return Tenant{}, false, err
	}
	c.store(c.byID, instanceID, entry{tenant: t, found: true})
	return t, true, nil
}

// Active reports whether tenantID may run work. Unknown tenants and lookup
// errors count as active (see the package comment).
func (c *Checker) Active(ctx context.Context, tenantID string) bool {
	t, found, err := c.Lookup(ctx, tenantID)
	if err != nil {
		logger.WithFields("tenant_id", tenantID).WithError(err).Warn("tenantstatus: status lookup failed; treating tenant as active")
		return true
	}
	return !found || t.Active()
}

// ActiveFn adapts Active to the func type the background loops take.
func (c *Checker) ActiveFn() func(ctx context.Context, tenantID string) bool {
	return func(ctx context.Context, tenantID string) bool { return c.Active(ctx, tenantID) }
}

func (c *Checker) ListPaused(ctx context.Context) ([]string, error) {
	if c == nil || c.db == nil {
		return nil, nil
	}
	var ids []string
	return ids, err
}

// ResolveHost maps a request host to its tenant: the managed host label
// ({slug}-{last 6 hex of the instance id}) or a verified custom domain.
func (c *Checker) ResolveHost(ctx context.Context, host string) (Tenant, bool, error) {
	host = normalizeHost(host)
	if c == nil || c.db == nil || host == "" {
		return Tenant{}, false, nil
	}
	if e, ok := c.cached(c.byHost, host); ok {
		return e.tenant, e.found, nil
	}
	label := host
	if i := strings.IndexByte(host, '.'); i >= 0 {
		label = host[:i]
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var t Tenant
	err := c.db.GetContext(qctx, &t, selectTenant+
		`WHERE tc.slug || '-' || RIGHT(REPLACE(tc.instance_id::text, '-', ''), 6) = $1
		    OR (tc.custom_domain = $2 AND tc.custom_domain_status = 'active')
		 LIMIT 1`, label, host)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.store(c.byHost, host, entry{})
		return Tenant{}, false, nil
	case err != nil:
		return Tenant{}, false, err
	}
	c.store(c.byHost, host, entry{tenant: t, found: true})
	c.store(c.byID, t.InstanceID, entry{tenant: t, found: true})
	return t, true, nil
}

// TouchLastUsed records an accepted request on managed_instances.last_used_at,
// at most once a minute per instance on this replica. The instance-limit
// engine orders by it when a grace period expires. Asynchronous: a lost
// touch only shifts the ordering by a minute.
func (c *Checker) TouchLastUsed(ctx context.Context, instanceID string) {
	if c == nil || c.db == nil || instanceID == "" {
		return
	}
	now := c.now()
	c.touchMu.Lock()
	if last, ok := c.touched[instanceID]; ok && now.Sub(last) < c.touchGap {
		c.touchMu.Unlock()
		return
	}
	c.touched[instanceID] = now
	c.touchMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := c.db.ExecContext(ctx,
			`UPDATE everstack.managed_instances SET last_used_at = $1
			 WHERE id::text = $2 AND (last_used_at IS NULL OR last_used_at < $1)`, now, instanceID); err != nil {
			logger.WithFields("instance_id", instanceID).WithError(err).Debug("tenantstatus: last_used_at touch failed")
		}
	}()
}

func normalizeHost(host string) string {
	host = strings.TrimSpace(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

// ---- the paused response ----------------------------------------------

// ErrorBody is the JSON every request to a paused instance gets. The shape
// follows the gateway's other JSON errors ({"error":{...}}) so OpenAI-style
// clients surface the message, and carries the billing page.
type ErrorBody struct {
	Error PausedError `json:"error"`
}

// PausedError is the error object inside ErrorBody.
type PausedError struct {
	Type       string `json:"type"`
	Code       string `json:"code"`
	Reason     string `json:"reason"`
	Message    string `json:"message"`
	BillingURL string `json:"billing_url,omitempty"`
}

// BillingURL is the cloud billing page for an org ("" without an app URL).
func BillingURL(cloudAppURL, orgSlug string) string {
	if strings.TrimSpace(cloudAppURL) == "" || orgSlug == "" {
		return ""
	}
	return strings.TrimRight(cloudAppURL, "/") + "/" + orgSlug + "/settings/billing"
}

func WritePaused(w http.ResponseWriter, r *http.Request, apiRequest bool, reason, billingURL string) {
	overLimit := IsOverLimitReason(reason)
	body := ErrorBody{Error: PausedError{Type: "instance_paused", Code: "instance_paused", BillingURL: billingURL}}
	status := http.StatusServiceUnavailable
	if overLimit {
		status = http.StatusForbidden
		body.Error.Reason = "over_plan_instance_limit"
		body.Error.Message = "This instance is paused because your organization is over its plan's instance limit. Resume it, pause another instance, upgrade your plan, or pay for extra instances"
		if billingURL != "" {
			body.Error.Message += " at " + billingURL
		}
		body.Error.Message += "."
	} else {
		body.Error.Reason = "stopped"
		body.Error.Message = "This instance is stopped. Start it from the Everstack cloud console"
		if billingURL != "" {
			body.Error.Message += " (" + billingURL + ")"
		}
		body.Error.Message += "."
	}
	if !apiRequest && billingURL != "" && overLimit {
		http.Redirect(w, r, billingURL, http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-EVS-Instance-Paused", body.Error.Reason)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// IsAPIRequest reports whether r is an API call rather than a browser
// navigation (Connect RPC, REST prefixes, JSON or gRPC content types).
func IsAPIRequest(r *http.Request) bool {
	p := r.URL.Path
	if strings.HasPrefix(p, "/everstack.") || strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/api/") {
		return true
	}
	ct := r.Header.Get("Content-Type")
	return strings.Contains(ct, "application/json") || strings.Contains(ct, "connect+proto") || strings.Contains(ct, "grpc")
}

// HostGuard refuses every request whose host resolves to a tenant that is
// not active, before any auth or routing, and records last use on the
// ones it lets through. Hosts that are not tenant hosts pass untouched.
// Liveness paths (/health*, /__*) always pass so probes keep working.
func HostGuard(c *Checker, cloudAppURL string, next http.Handler) http.Handler {
	if c == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := r.URL.Path; strings.HasPrefix(p, "/health") || strings.HasPrefix(p, "/__") {
			next.ServeHTTP(w, r)
			return
		}
		t, found, err := c.ResolveHost(r.Context(), r.Host)
		if err != nil {
			logger.WithFields("host", r.Host).WithError(err).Warn("tenantstatus: host lookup failed; letting the request through")
			next.ServeHTTP(w, r)
			return
		}
		if found && !t.Active() {
			return
		}
		if found {
			c.TouchLastUsed(r.Context(), t.InstanceID)
		}
		next.ServeHTTP(w, r)
	})
}
