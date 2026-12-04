// Package endpoint decides whether a provider is configured to call its own
// official API or a base URL the tenant chose. Public model metrics count only
// official calls: traffic a tenant points at httpbin, a webhook catcher or an
// aggregator says nothing about the provider's speed or uptime.
package endpoint

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/everstacklabs/everstack/internal/providers/tracing"
)

// Rule reports whether a host (lower case, no port) is one of a provider's
// official API hosts.
type Rule func(host string) bool

// Under accepts the given domains and their subdomains. Use it only for
// domains the provider alone controls: never a shared cloud domain such as
// amazonaws.com or googleapis.com, where any tenant can host an endpoint.
func Under(domains ...string) Rule {
	return func(host string) bool {
		for _, domain := range domains {
			domain = strings.ToLower(strings.TrimSpace(domain))
			if domain != "" && (host == domain || strings.HasSuffix(host, "."+domain)) {
				return true
			}
		}
		return false
	}
}

// Matching accepts hosts that match pattern in full.
func Matching(pattern *regexp.Regexp) Rule {
	return func(host string) bool { return pattern.MatchString(host) }
}

// DefaultRule derives a rule from a provider's default base URL: its
// registrable domain (last two labels), so regional and versioned hosts of the
// same provider count as official. It is only right for providers that own
// that domain outright; shared cloud domains need an explicit Matching rule.
func DefaultRule(defaultBaseURL string) Rule {
	host := hostOf(defaultBaseURL)
	if host == "" || strings.Contains(host, "{") {
		return nil
	}
	return Under(registrable(host))
}

// Origin classifies a configured base URL against rule. An empty base URL
// means the provider's default, which is official. A nil rule (a generic
// OpenAI-compatible endpoint, a self-hosted server) makes every call custom.
func Origin(configured string, rule Rule) string {
	if rule == nil {
		return tracing.EndpointCustom
	}
	if strings.TrimSpace(configured) == "" {
		return tracing.EndpointOfficial
	}
	if host := hostOf(configured); host != "" && rule(host) {
		return tracing.EndpointOfficial
	}
	return tracing.EndpointCustom
}

// Mark stamps the decision on a provider wrapped by the tracing middleware.
// Anything else is left alone.
func Mark(provider any, origin string) {
	if traced, ok := provider.(*tracing.TracingMiddleware); ok {
		traced.SetEndpoint(origin)
	}
}

// Shared-domain providers.
var (
	// Azure OpenAI and Azure AI resources: every resource host is the
	// tenant's own, but it is still Microsoft's service.
	Azure = Under("openai.azure.com", "cognitiveservices.azure.com", "services.ai.azure.com")
	// Bedrock runtime hosts only; amazonaws.com also serves S3 buckets and
	// API Gateway endpoints anyone can create.
	Bedrock = Matching(regexp.MustCompile(`^bedrock-runtime(-fips)?\.[a-z]{2}(-gov)?-[a-z]+-[0-9]\.amazonaws\.com$`))
	// Gemini API and Vertex AI hosts only; googleapis.com also serves
	// storage buckets.
	Google = Matching(regexp.MustCompile(`^(generativelanguage|aiplatform|[a-z0-9-]+-aiplatform)\.googleapis\.com$`))
	// DashScope hosts only; aliyuncs.com also serves OSS buckets.
	DashScope = Matching(regexp.MustCompile(`^dashscope(-[a-z]+)?\.aliyuncs\.com$`))
)

func hostOf(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	if strings.Contains(raw, "{") {
		// Template URLs ("https://{resource}.openai.azure.com") do not parse.
		rest := raw[strings.Index(raw, "://")+3:]
		if i := strings.IndexAny(rest, "/?#"); i >= 0 {
			rest = rest[:i]
		}
		return strings.ToLower(rest)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
}

func registrable(host string) string {
	labels := strings.Split(host, ".")
	if len(labels) <= 2 {
		return host
	}
	return strings.Join(labels[len(labels)-2:], ".")
}
