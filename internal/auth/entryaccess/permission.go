package entryaccess

import (
	"context"
	"errors"
	"net/http"
	"strings"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/jmoiron/sqlx"
)

var (
	ErrPermissionDenied  = errors.New("your role does not allow this operation on this instance")
	ErrPolicyUnavailable = errors.New("instance access policy unavailable, retry shortly")
)

// CheckPermission runs after authentication. The existing authenticator remains
// responsible for machine credentials. An unknown operation must supply a
// permission outside the vocabulary; the empty permission means entry alone.
func CheckPermission(ctx context.Context, db *sqlx.DB, identifier, permission string) error {
	if !contextkeys.IsDashboardUser(ctx) {
		return nil
	}
	target := FromContext(ctx)
	d, ok := RequestDecision(ctx)
	if ok {
		return d.CheckPermission(identifier, permission)
	}
	previous, attached := ctx.Value(decisionKey{}).(Decision)
	if attached && previous.Enforcing() && modeFromEnv() != Off {
		Record(Decision{}, false, identifier, permission)
		return ErrPolicyUnavailable
	}
	_, hasResolver := ctx.Value(targetResolverKey{}).(targetResolver)
	if !attached && standalone(ctx, target, hasResolver) {
		return nil
	}
	if target.InstanceID == "" {
		target.InstanceID = contextkeys.GetTenantID(ctx)
	}
	if db == nil {
		db, _ = AuthorizationDBFromContext(ctx)
	}
	mode := EffectiveMode(ctx, db, target)
	if mode == Off {
		return nil
	}
	Record(Decision{}, false, identifier, permission)
	if mode == Enforce {
		return ErrPolicyUnavailable
	}
	return nil
}

// RequestDecision returns the decision bound to the authenticated request.
func RequestDecision(ctx context.Context) (Decision, bool) {
	user := contextkeys.GetAuthenticatedUserID(ctx)
	instance := contextkeys.GetTenantID(ctx)
	target := FromContext(ctx)
	if cloud := contextkeys.CloudUserIDFromContext(ctx); cloud != "" && cloud != user {
		return Decision{}, false
	}
	if target.InstanceID != "" && target.InstanceID != instance {
		return Decision{}, false
	}
	d, ok := DecisionFrom(ctx, user, instance)
	if ok && d.OrgID != "" && target.OrganizationID != "" && !strings.EqualFold(d.OrgID, target.OrganizationID) {
		return Decision{}, false
	}
	return d, ok
}

// CheckPermission applies a decision at its own call site. The caller binds
// it to the acting principal and instance before passing it here.
func (d Decision) CheckPermission(identifier, permission string) error {
	if d.Mode == "" {
		return ErrPolicyUnavailable
	}
	if d.Mode == Off {
		return nil
	}
	_, permitted := Record(d, true, identifier, permission)
	if !d.Enforcing() || permitted {
		return nil
	}
	if d.Unavailable || !d.Known {
		return ErrPolicyUnavailable
	}
	return ErrPermissionDenied
}

// PermitHTTP writes the transport response for a refused request.
func PermitHTTP(w http.ResponseWriter, r *http.Request, db *sqlx.DB, identifier, permission string) bool {
	err := CheckPermission(r.Context(), db, identifier, permission)
	if err == nil {
		return true
	}
	status := http.StatusForbidden
	if errors.Is(err, ErrPolicyUnavailable) {
		status = http.StatusServiceUnavailable
	}
	http.Error(w, err.Error(), status)
	return false
}
