package enterprise

import (
	"context"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

var ()

func LicenseEnforcerFromContext(ctx context.Context) LicenseEnforcer {
	if v, ok := ctx.Value(contextkeys.LicenseEnforcer).(LicenseEnforcer); ok && v != nil {
		return v
	}
}

func LicenseMonitorFromContext(ctx context.Context) LicenseMonitor {
	if v, ok := ctx.Value(contextkeys.LicenseMonitor).(LicenseMonitor); ok && v != nil {
		return v
	}
}

func InstanceManagerFromContext(ctx context.Context) InstanceManager {
	if v, ok := ctx.Value(contextkeys.InstanceManager).(InstanceManager); ok && v != nil {
		return v
	}
}
