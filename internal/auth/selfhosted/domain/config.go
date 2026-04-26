package domain

import "time"

// SessionConfig holds session management settings
type SessionConfig struct {
	Secret     string        `yaml:"secret"`
	CookieName string        `yaml:"cookie_name"`
	MaxAge     time.Duration `yaml:"max_age"`
	Secure     bool          `yaml:"secure"`
	HTTPOnly   bool          `yaml:"http_only"`
	SameSite   string        `yaml:"same_site"`
	// Domain sets the cookie Domain attribute for cross-subdomain sharing.
	// For production: ".everstack.ai" shares across app.everstack.ai and *.everstack.ai
	// For local dev:  ".127.0.0.1.sslip.io" shares across *.127.0.0.1.sslip.io
	// If empty, the cookie is only sent to the exact origin that set it.
	Domain string `yaml:"domain"`
}

// InternalConfig holds the internal auth service configuration (self-hosted only)
type InternalConfig struct {
	Session SessionConfig `yaml:"session"`
}
