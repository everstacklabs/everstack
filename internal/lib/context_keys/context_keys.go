package contextkeys

// key is an unexported type to avoid collisions with other context keys.
// Use the exported constants below to store and retrieve values from context.
type key int

const (
	// GatewayConfig stores a pointer to validator.GatewayConfig in context.
	GatewayConfig key = iota
	// FeaturesConfig stores a pointer to validator.FeaturesConfig in context.
	FeaturesConfig
	// PrimaryDB stores *sqlx.DB for convenience in HTTP layer (legacy path).
	PrimaryDB
	// LicenseEnforcer stores a shared *LicenseEnforcer for HTTP/proxy reuse.
	LicenseEnforcer
)
