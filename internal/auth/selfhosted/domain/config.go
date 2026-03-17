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
	Domain     string        `yaml:"domain"`
}

// InternalConfig holds the internal auth service configuration (self-hosted only)
type InternalConfig struct {
	Session SessionConfig `yaml:"session"`
}
