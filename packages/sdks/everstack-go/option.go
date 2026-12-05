package everstack

import (
	"net/http"
	"time"
)

type config struct {
	baseURL    string
	apiKey     string
	provider   string
	orgID      string
	userID     string
	headers    map[string]string
	httpClient *http.Client
	timeout    time.Duration
}

// Option configures the Client.
type Option func(*config)

// WithBaseURL sets a custom API base URL.
func WithBaseURL(url string) Option {
	return func(c *config) { c.baseURL = url }
}

// WithProvider sets the default provider header (e.g. "@openai").
func WithProvider(provider string) Option {
	return func(c *config) { c.provider = provider }
}

// WithOrgID sets the organization ID header.
func WithOrgID(orgID string) Option {
	return func(c *config) { c.orgID = orgID }
}

// WithUserID sets the user ID header.
func WithUserID(userID string) Option {
	return func(c *config) { c.userID = userID }
}

// WithHeaders merges additional HTTP headers sent with every request. Later options win per key.
func WithHeaders(headers map[string]string) Option {
	return func(c *config) {
		if c.headers == nil {
			c.headers = make(map[string]string)
		}
		for key, value := range headers {
			c.headers[http.CanonicalHeaderKey(key)] = value
		}
	}
}

// WithHTTPClient sets a custom *http.Client for all requests.
func WithHTTPClient(client *http.Client) Option {
	return func(c *config) { c.httpClient = client }
}

// WithTimeout bounds non-streaming requests and the wait for streaming response headers.
// Zero disables the SDK timeout. A custom HTTP client may impose its own timeout.
func WithTimeout(d time.Duration) Option {
	return func(c *config) { c.timeout = d }
}
