package serve

import (
	"errors"

	"github.com/everstacklabs/everstack/internal/edition"
)

// errManagedGatewayNeedsEnterprise: a managed gateway (shared DB or
// EVS_PLATFORM_DSN) serves other people's tenants, and the pieces that make
// that safe and observable live behind the enterprise build tag: the tenant
// readiness probe the control plane health-checks every instance against,
// the licence enforcer, and the instance manager. A Community Edition binary
// silently swaps all of them for no-ops, so it starts and serves traffic
// while /__ready answers 404 and the control plane marks every instance
// unhealthy. That happened three times from hand-built images, so it is a
// startup error now: a rolling deploy of such an image never becomes ready
// and the previous pod keeps serving.
var errManagedGatewayNeedsEnterprise = errors.New(
	"this gateway is configured as a managed gateway (shared database or EVS_PLATFORM_DSN) " +
		"but the binary is the Community Edition; rebuild it with -tags enterprise " +
		"(build/Dockerfile.full does this) or remove the managed configuration",
)

// managedEditionStartupError reports why this binary cannot run as a managed
// gateway, or nil when it can. Development builds (-tags dev) are allowed so
// a local managed setup still starts; only the plain CE build is refused.
func managedEditionStartupError(managed bool) error {
	return managedEditionError(managed, edition.Current())
}

func managedEditionError(managed bool, current string) error {
	if managed && current == "ce" {
		return errManagedGatewayNeedsEnterprise
	}
	return nil
}
