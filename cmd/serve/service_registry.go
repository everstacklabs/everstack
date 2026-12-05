package serve

import (
	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/api/service/registry"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/jmoiron/sqlx"
)

func newGatewayServiceRegistry(config *validator.Config, defaults *EmbeddedDefaults, cliAuthDB *sqlx.DB) (*registry.Registry, *deviceauth.TokenManager) {
	r := registry.New()
	r.SetCLIAuthorizationDB(cliAuthDB)
	tokens := newCLIDeviceTokenManager(config, defaults != nil && defaults.AuthProvider != nil)
	// Each service captures its interceptor configuration at registration.
	// Install the verifier before even the first service can be registered.
	r.SetCLIDeviceTokenManager(tokens)
	return r, tokens
}
