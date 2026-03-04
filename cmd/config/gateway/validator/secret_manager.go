package validator

// SecretManagerConfig is an empty struct that satisfies mapstructure
// unmarshalling for the top-level `secret_manager:` YAML key. The actual
// secret manager configuration is loaded as raw bytes from the server defaults
// YAML and consumed directly by the secret manager subsystem. This stub
// prevents mapstructure from failing on unknown keys.
type SecretManagerConfig struct{}
