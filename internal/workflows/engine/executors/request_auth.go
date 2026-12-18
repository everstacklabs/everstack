package executors

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/everstacklabs/everstack/internal/workflows/contract"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
	"golang.org/x/net/http/httpguts"
)

// A definition stores an incoming metadata key, never the credential value.
// The caller controls its own runtime metadata, so connected tools and
// authenticated requests must name a fixed origin in the saved definition.
type requestCredential struct {
	kind, key, header string
}

func fixedEndpoint(raw string, secure bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || strings.ContainsAny(u.Host, "{}") {
		return nil, fmt.Errorf("use a fixed HTTP or HTTPS origin without credentials")
	}
	if secure && u.Scheme != "https" {
		return nil, fmt.Errorf("request authentication requires an HTTPS URL")
	}
	return u, nil
}

func readCredential(n *engine.GraphNode) (*requestCredential, error) {
	if n.Config["authentication"] == nil {
		return nil, nil
	}
	config, ok := n.Config["authentication"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid request authentication settings")
	}
	auth := engine.GraphNode{Config: config}
	result := &requestCredential{kind: auth.GetConfigString("type"), key: auth.GetConfigString("metadataKey"), header: "Authorization"}
	for k := range config {
		if k != "metadataKey" && k != "type" && k != "header" {
			return nil, fmt.Errorf("only a metadata key and header name may be stored in authentication settings")
		}
	}
	switch result.kind {
	case "bearer", "basic":
	case "header":
		result.header = auth.GetConfigString("header")
		if !httpguts.ValidHeaderFieldName(result.header) || len(result.header) > 128 {
			return nil, fmt.Errorf("enter a valid authentication header name")
		}
		switch strings.ToLower(result.header) {
		case "host", "content-length", "transfer-encoding", "connection", "proxy-authorization", "proxy-connection", "upgrade", "te", "trailer", "keep-alive":
			return nil, fmt.Errorf("this HTTP header cannot be used for authentication")
		}
	default:
		return nil, fmt.Errorf("choose bearer, basic or header authentication")
	}
	if len(result.key) > 128 || !httpguts.ValidHeaderFieldName(result.key) {
		return nil, fmt.Errorf("enter a metadata key for request authentication")
	}
	if _, err := fixedEndpoint(n.GetConfigString("url"), true); err != nil {
		return nil, err
	}
	headers, _ := n.Config["headers"].(map[string]any)
	for k := range headers {
		if strings.EqualFold(k, result.header) {
			return nil, fmt.Errorf("the authentication header already has a fixed value")
		}
	}
	return result, nil
}

func (a *requestCredential) apply(p *requestPlan, metadata map[string]string) error {
	value := metadata[a.key]
	if strings.TrimSpace(value) == "" || !httpguts.ValidHeaderFieldValue(value) {
		return fmt.Errorf("provide a valid %q value in request metadata", a.key)
	}
	p.credentialRedactor = contract.Redactor(contract.CredentialForms(a.kind, value))
	switch a.kind {
	case "bearer":
		if strings.ContainsAny(value, " \t") {
			return fmt.Errorf("provide just the bearer token without its prefix")
		}
		value = "Bearer " + value
	case "basic":
		if user, _, ok := strings.Cut(value, ":"); !ok || user == "" {
			return fmt.Errorf("provide user:password in request metadata")
		}
		value = "Basic " + base64.StdEncoding.EncodeToString([]byte(value))
	}
	p.header.Set(a.header, value)
	return nil
}

// Preserve the configured egress policy, including its redirect checks. Go
// forwards custom headers on cross-origin redirects by default. Authenticated
// workflows must never send a credential to a different origin.
func sameOriginRedirect(previous func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) == 0 || len(via) >= 10 {
			return fmt.Errorf("too many HTTP redirects")
		}
		first := via[0].URL
		if req.URL.Scheme != first.Scheme || !strings.EqualFold(req.URL.Host, first.Host) || req.URL.User != nil {
			return fmt.Errorf("cross-origin credential redirect refused")
		}
		if previous != nil {
			return previous(req, via)
		}
		return nil
	}
}
