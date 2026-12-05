package alerts

import (
	"context"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/enterprise"
)

// TenantGate reports whether a tenant has the alerts feature. An error means
// the answer is unknown (a plan lookup failed): the caller skips the tenant
// for now.
type TenantGate func(ctx context.Context, tenantID string) (bool, error)

// gateProcedure names background alert work in feature gate logs.
const gateProcedure = "alerts-background"

// GateFromCheck turns the alerts RPC feature check (the gate interceptor's
// CheckWithPlan) into a TenantGate, so background alerting (the polling
// evaluator, eval regressions, issue alerts) applies exactly the check the
// console's alerts calls get. The tenant is bound with
// enterprise.WithServerResolvedTenant: on a managed gateway the tenant's own
// Cloud plan decides (as the eval scheduler does); self-hosted and dev
// gateways use the gateway's license. A refusal (FailedPrecondition) is
// "no"; anything else is unknown.
func GateFromCheck(check func(ctx context.Context, procedure string) error) TenantGate {
	return func(ctx context.Context, tenantID string) (bool, error) {
		if tenantID == "" {
			return false, nil
		}
		err := check(enterprise.WithServerResolvedTenant(ctx, tenantID), gateProcedure)
		if err == nil {
			return true, nil
		}
		if connect.CodeOf(err) == connect.CodeFailedPrecondition {
			return false, nil
		}
		return false, err
	}
}
