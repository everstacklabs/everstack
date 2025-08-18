package openai

import "net/http"

// Config contains OpenAI provider configuration.
type Config struct {
	APIKey          string
	BaseURL         string
	Organization    string // optional
	Project         string // optional
	SupportedModels []string
	HTTPClient      *http.Client // optional; default http.DefaultClient
}
