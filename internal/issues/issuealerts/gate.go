package issuealerts

import (
	"context"

	"connectrpc.com/connect"
)

// gateProcedure names the loop in feature gate logs.
const gateProcedure = "issues-alerts-loop"

func GateFromCheck(check func(ctx context.Context, procedure string) error) Gate {
	return func(ctx context.Context, tenantID string) (bool, error) {
		if tenantID == "" {
			return false, nil
		}
		if err == nil {
			return true, nil
		}
		if connect.CodeOf(err) == connect.CodeFailedPrecondition {
			return false, nil
		}
		return false, err
	}
}
