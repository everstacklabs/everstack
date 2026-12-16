package entryaccess

import (
	"context"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/sessionlive"
	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jmoiron/sqlx"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Decision is the entry check's full answer for one person on one instance.
// Everything in it except UserID comes from the server-resolved target and
// the platform's own rows, never from the request.
//
// A Decision is a value: copy it freely, but never write to Perms. Each
// Decide* call hands out its own copy of the set, so one request cannot
// change what another is allowed.
type Decision struct {
	// UserID is the identifier the entry site presented (the one its request
	// context carries). DecisionFrom binds the decision to it.
	UserID string
	// PlatformUserID is the platform users.id the policy was evaluated for.
	// Empty until Known. It differs from UserID for gateway-local sessions
	// and cloud subjects.
	PlatformUserID string
	// MembershipID is read only for a fresh standing approval check.
	MembershipID string `json:"-"`
	readStarted  time.Time
	// OrgID and InstanceID are the target's. WorkspaceID is the instance's
	// workspace from the snapshot, empty until Known.
	OrgID, InstanceID, WorkspaceID string
	// Role is the organization role, empty until Known or for a non-member.
	Role string
	// Perms is the effective permission set on this instance. Nil until
	// Known, and nil for a person the entry check refuses.
	Perms access.Set
	// Mode is the effective mode for this request: the stronger of the
	// global floor and the organization's setting. Off means no entry or
	// permission check applies (kill switch, or a standalone gateway).
	Mode Mode
	// Known: Role and Perms are a real policy answer. False on a shadow
	// cache miss (the load is still running) and when the load failed.
	Known bool
	// Allowed is exactly what the matching Allowed* call returns.
	Allowed bool
	// Unavailable: Allowed is false because the policy could not be read in
	// time, not because the person was refused. Map it to Connect
	// Unavailable / HTTP 503, never PermissionDenied. Only set under enforce.
	Unavailable bool
	pending     *pendingLoad
}

// Enforcing reports whether refusals are applied to this request. Under
// shadow they are only recorded.
func (d Decision) Enforcing() bool { return d.Mode == Enforce }

// VerifiedFor requires a real decision for this instance. Sensitive resources
// must also check the required permission, including in shadow mode.
func (d Decision) VerifiedFor(instance string) bool {
	return instance != "" && d.InstanceID == instance && d.Known && d.Allowed && !d.Unavailable &&
		(d.Mode == Enforce || d.Mode == Shadow)
}

// AwaitVerified joins an in-flight shadow lookup only where an affirmative
// decision is mandatory. It never changes ordinary admission or starts a new
// lookup. Callers must still check the required permission on the returned copy.
func (d Decision) AwaitVerified(ctx context.Context, instance string) (Decision, bool) {
	verified, err := d.RequireVerified(ctx, instance)
	return verified, err == nil
}

// RequireVerified distinguishes an unavailable policy from a refusal so an
// established connection can tolerate a short outage during reauthorization.
func (d Decision) RequireVerified(ctx context.Context, instance string) (Decision, error) {
	if ctx.Err() != nil || d.Unavailable {
		return Decision{}, ErrPolicyUnavailable
	}
	if instance == "" || d.InstanceID != instance || !d.Allowed {
		return Decision{}, ErrPermissionDenied
	}
	if d.Known {
		if !d.VerifiedFor(instance) {
			return d, ErrPermissionDenied
		}
		return d, nil
	}
	p := d.pending
	if d.Mode != Shadow || d.UserID == "" || (p != nil && p.userID != d.UserID) {
		return Decision{}, ErrPermissionDenied
	}
	if p == nil {
		// Shadow admission does not wait for capacity to start a lookup.
		return Decision{}, ErrPolicyUnavailable
	}
	wait, cancel := context.WithTimeout(ctx, defaultEnforceBudget)
	defer cancel()
	select {
	case <-wait.Done():
		return Decision{}, ErrPolicyUnavailable
	case <-p.done:
		r := p.value
		if wait.Err() != nil || !r.loaded || !time.Now().Before(r.expires) {
			return Decision{}, ErrPolicyUnavailable
		}
		if !r.allowed || r.instanceID != instance || (d.OrgID != "" && !strings.EqualFold(r.organizationID, d.OrgID)) {
			return Decision{}, ErrPermissionDenied
		}
		return (outcome{result: r, mode: Shadow, known: true, admit: true}).decision(d.UserID), nil
	}
}

func (o outcome) decision(userID string) Decision {
	d := Decision{UserID: userID, OrgID: o.scope.organizationID, InstanceID: o.scope.instanceID,
		Mode: o.mode, Known: o.known, Allowed: o.admit, Unavailable: o.unavailable, pending: o.pending}
	if !o.known {
		return d
	}
	if o.organizationID != "" {
		d.OrgID = o.organizationID
	}
	if o.instanceID != "" {
		d.InstanceID = o.instanceID
	}
	d.PlatformUserID, d.WorkspaceID, d.Role = o.userID, o.workspaceID, o.role
	d.MembershipID, d.readStarted = o.membershipID, o.readStarted
	d.Perms = maps.Clone(o.perms)
	return d
}

// Decide is Allowed with the full answer. Decision.Allowed is exactly what
// Allowed returns for the same arguments; the two share one cached load.
func Decide(ctx context.Context, db *sqlx.DB, userID string, target Target, path string) Decision {
	return process.evaluate(ctx, db, userID, target, path, modeFromEnv(), false, nil, false).decision(userID)
}

// DecideCloudIdentity is AllowedCloudIdentity with the full answer.
func DecideCloudIdentity(ctx context.Context, db *sqlx.DB, identity string, target Target, path string) Decision {
	return process.evaluate(ctx, db, identity, target, path, modeFromEnv(), true, nil, false).decision(identity)
}

// DecideLocalUser is AllowedLocalUser with the full answer.
func DecideLocalUser(ctx context.Context, platformDB, localDB *sqlx.DB, userID string, target Target, path string) Decision {
	if platformDB == localDB {
		return Decide(ctx, platformDB, userID, target, path)
	}
	return process.evaluate(ctx, platformDB, userID, target, path, modeFromEnv(), true, localDB, false).decision(userID)
}

// DecideStoredUser is AllowedStoredUser with the full answer.
func DecideStoredUser(ctx context.Context, platformDB, localDB *sqlx.DB, userID string, target Target, path string) Decision {
	if platformDB == localDB {
		return Decide(ctx, platformDB, userID, target, path)
	}
	return process.evaluate(ctx, platformDB, userID, target, path, modeFromEnv(), false, localDB, true).decision(userID)
}

type decisionKey struct{}

// WithDecision attaches the entry decision to the context a request continues
// on. Call it where that context is built, with the decision the entry site
// just obtained for this request's own user and target.
func WithDecision(ctx context.Context, d Decision) context.Context {
	return context.WithValue(ctx, decisionKey{}, d)
}

// DecisionFrom returns the attached decision only if it was made for this
// user on this instance. userID and instanceID are the request context's own
// (what the handler is about to act as and on). A missing decision, an empty
// user, or any mismatch is "no decision": a decision made for someone else,
// or for another instance, must never authorize this request.
//
// Two empty instance ids are not a match. A decision with no instance was
// made for no instance, so it can speak only where nothing is checked (mode
// off: the kill switch, or a standalone gateway). Under shadow or enforce a
// request with no instance in its context has no decision.
func DecisionFrom(ctx context.Context, userID, instanceID string) (Decision, bool) {
	d, ok := ctx.Value(decisionKey{}).(Decision)
	if !ok || userID == "" || d.UserID != userID || d.InstanceID != instanceID {
		return Decision{}, false
	}
	if instanceID == "" && d.Mode != Off {
		return Decision{}, false
	}
	return d, true
}

// State is which of the three cases a permission check found.
type State string

const (
	// StateMissing: no decision on a managed human request. A wiring bug.
	StateMissing State = "missing"
	// StateUnknown: a decision without a policy answer (shadow cache miss,
	// or the policy could not be read).
	StateUnknown State = "unknown"
	// StateKnown: the decision carries the person's permission set.
	StateKnown State = "known"
)

// accessChecks counts permission checks by identifier and state. Known versus
// unknown per identifier is what makes "no would-denies in 48 hours" mean
// something: a procedure that was only ever checked with an unknown decision
// has not been observed at all.
//
//	sum by (identifier, state) (increase(everstack_gateway_access_checks_total[48h]))
//
// No organization, user or instance appears in a label; those are in the
// structured log lines below.
var accessChecks = promauto.NewCounterVec(prometheus.CounterOpts{
	Namespace: "everstack",
	Subsystem: "gateway",
	Name:      "access_checks_total",
	Help:      "Permission checks on managed human requests. Labels: identifier (procedure or route template), state (missing, unknown, known), outcome (allow, would_deny, deny, unavailable, none), mode.",
}, []string{"identifier", "state", "outcome", "mode"})

// Identifiers are procedure names and route templates, a fixed set known at
// build time. The cap only contains a caller that passes a raw path by
// mistake; it is far above the real count.
const maxCheckIdentifiers = 4096

type checkLogKey struct {
	identifier, permission, state, organizationID, instanceID, userID string
}

type recorder struct {
	mu          sync.Mutex
	now         func() time.Time
	identifiers map[string]struct{}
	logged      map[checkLogKey]time.Time
	count       func(identifier, state, outcome, mode string)
	warn, fail  func(string, ...any)
}

func newRecorder() *recorder {
	return &recorder{now: time.Now, identifiers: make(map[string]struct{}), logged: make(map[checkLogKey]time.Time),
		count: func(identifier, state, outcome, mode string) {
			accessChecks.WithLabelValues(identifier, state, outcome, mode).Inc()
		},
		warn: func(message string, fields ...any) { logger.WithFields(fields...).Warn(message) },
		fail: func(message string, fields ...any) { logger.WithFields(fields...).Error(message) }}
}

var checks = newRecorder()

// Record notes one permission check on a managed human request and returns
// what it found. Call it once per checked request, after DecisionFrom:
//
//	d, ok := entryaccess.DecisionFrom(ctx, userID, instanceID)
//	state, permitted := entryaccess.Record(d, ok, procedure, permission)
//
// identifier is the Connect procedure or "METHOD /route/{template}", never a
// raw path. permission is what the request needs, or "" when it needs none
// beyond entry.
//
// The three states are kept apart:
//   - missing (ok is false): logged as an ERROR. The caller denies under an
//     enforcing mode; it has no decision to read the mode from, so it asks
//     EffectiveMode for the target.
//   - unknown: counted only. Under shadow this is a cache miss and the
//     request proceeds; under enforce the decision is already a refusal.
//   - known: permitted reports whether the person was admitted and the set
//     holds the permission. A miss is logged with the identifier as "would
//     be denied" under shadow and "denied" under enforce.
//
// permitted is true only for a known decision that admitted the person and
// holds the permission. A known refusal (Allowed false) is never permitted,
// whatever is asked, including nothing. Record never decides the response;
// the caller applies d.Mode.
func Record(d Decision, ok bool, identifier, permission string) (state State, permitted bool) {
	return checks.record(d, ok, identifier, permission)
}

func (r *recorder) record(d Decision, ok bool, identifier, permission string) (State, bool) {
	label := r.identifierLabel(identifier)
	if !ok {
		r.count(label, string(StateMissing), "none", "unknown")
		if r.once(checkLogKey{identifier: label, state: string(StateMissing)}) {
			r.fail("access check: no decision on a managed human request", "identifier", identifier, "permission", permission)
		}
		return StateMissing, false
	}
	mode := string(d.Mode)
	if !d.Known {
		outcome := "none"
		if d.Unavailable {
			outcome = "unavailable"
		}
		r.count(label, string(StateUnknown), outcome, mode)
		return StateUnknown, false
	}
	if d.Allowed && (permission == "" || d.Perms.Has(permission)) {
		r.count(label, string(StateKnown), "allow", mode)
		return StateKnown, true
	}
	outcome, message := "would_deny", "access check: user would be denied"
	if d.Enforcing() {
		outcome, message = "deny", "access check: user denied"
	}
	r.count(label, string(StateKnown), outcome, mode)
	// PlatformUserID only: UserID may be an external subject.
	if r.once(checkLogKey{identifier: label, permission: permission, state: outcome, organizationID: d.OrgID, instanceID: d.InstanceID, userID: d.PlatformUserID}) {
		r.warn(message, "identifier", identifier, "permission", permission, "organization_id", d.OrgID,
			"instance_id", d.InstanceID, "workspace_id", d.WorkspaceID, "user_id", d.PlatformUserID, "role", d.Role, "mode", mode)
	}
	return StateKnown, false
}

func (r *recorder) identifierLabel(identifier string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, seen := r.identifiers[identifier]; seen {
		return identifier
	}
	if len(r.identifiers) >= maxCheckIdentifiers {
		return "other"
	}
	r.identifiers[identifier] = struct{}{}
	return identifier
}

// once allows one log line per key per cache period, with bounded memory.
// When the ledger is full of live records the line is dropped, not the bound.
func (r *recorder) once(key checkLogKey) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	if now.Before(r.logged[key]) {
		return false
	}
	if len(r.logged) >= maxWarnings {
		for k, expires := range r.logged {
			if !now.Before(expires) {
				delete(r.logged, k)
			}
		}
		if len(r.logged) >= maxWarnings {
			return false
		}
	}
	r.logged[key] = now.Add(sessionlive.MaxCacheTTL)
	return true
}
