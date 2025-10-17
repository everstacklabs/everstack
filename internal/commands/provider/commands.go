package provider

import "time"

// ConfigureProviderCommand represents a command to configure a provider
type ConfigureProviderCommand struct {
	ProviderName   string
	APIKey         string
	EnabledModels  []string
	CustomBaseURL  *string
	CustomSettings map[string]string
	UserID         string
	TraceID        string
	Timestamp      time.Time
}

// AddProviderAPIKeyCommand represents a command to add an API key to a provider
type AddProviderAPIKeyCommand struct {
	ProviderConfigID string
	KeyName          string
	APIKey           string
	Weight           int
	UserID           string
	TraceID          string
	Timestamp        time.Time
}

// UpdateAPIKeyWeightCommand represents a command to update an API key's weight
type UpdateAPIKeyWeightCommand struct {
	KeyID     string
	Weight    int
	UserID    string
	TraceID   string
	Timestamp time.Time
}

// ToggleAPIKeyCommand represents a command to activate/deactivate an API key
type ToggleAPIKeyCommand struct {
	KeyID     string
	IsActive  bool
	UserID    string
	TraceID   string
	Timestamp time.Time
}

// DeleteProviderAPIKeyCommand represents a command to delete an API key
type DeleteProviderAPIKeyCommand struct {
	KeyID     string
	UserID    string
	TraceID   string
	Timestamp time.Time
}

// ToggleProviderCommand represents a command to activate/deactivate a provider
type ToggleProviderCommand struct {
	ProviderName string
	IsActive     bool
	UserID       string
	TraceID      string
	Timestamp    time.Time
}

// DeleteProviderCommand represents a command to delete a provider configuration
type DeleteProviderCommand struct {
	ProviderName string
	UserID       string
	TraceID      string
	Timestamp    time.Time
}
