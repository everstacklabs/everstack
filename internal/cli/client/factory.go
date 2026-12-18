package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1/alertsconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1/api_keyconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1/authconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1/channelsconnect"
	cliv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1/cliconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/controlplane/v1/controlplaneconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1/datasetsconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1/functionsconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1/hostingconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1/issuesconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/logs/v1/logsconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/mcp/v1/mcpconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/memory/v1/memorypbconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/org/v1/orgconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/prompts/v1/promptsconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/model_discovery/v1/model_discoveryconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1/providersconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1/storageconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1/tracesconnect"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1/workflowsconnect"
)

const defaultTimeout = 30 * time.Second

// Options configure the client factory.
type Options struct {
	// UnaryInterceptor optionally wraps individual calls for CLI feedback.
	UnaryInterceptor connect.UnaryInterceptorFunc
	// APIURL is the base URL of the Everstack API (e.g. https://auth.everstack.ai).
	APIURL string
	// AccessToken is a Bearer JWT from device-auth.
	AccessToken string
	// AccessTokenSource returns a current bearer token before each request.
	// It is used by OAuth logins to refresh and persist short-lived tokens.
	AccessTokenSource AccessTokenSource
	// APIKey is a raw API key sent as x-evs-api-key.
	// One of AccessToken or APIKey must be set (unless used for unauthenticated calls like device-auth).
	APIKey string
	// OrgID is the organization ID injected as x-evs-org-id (optional, for multi-org users).
	OrgID string
	// TenantID is the tenant ID injected as x-evs-tenant-id (optional).
	TenantID string
	// Timeout is the default per-call timeout. Defaults to 30s.
	Timeout time.Duration
	// Debug enables verbose request logging to stderr.
	Debug bool
}

// AccessTokenSource provides a current bearer token for an API request.
type AccessTokenSource interface {
	AccessToken(context.Context) (string, error)
}

// WhoamiResult is a simple identity summary returned by Whoami.
type WhoamiResult struct {
	Email   string
	UserID  string
	OrgSlug string
	OrgID   string
	OrgName string
}

// Factory creates typed Connect clients pre-wired with auth.
type Factory struct {
	opts       Options
	httpClient *http.Client
}

// New creates a Factory from the given options.
func New(opts Options) *Factory {
	if opts.Timeout <= 0 {
		opts.Timeout = defaultTimeout
	}
	return &Factory{
		opts: opts,
		httpClient: &http.Client{
			CheckRedirect: refuseCrossHostRedirect, Timeout: opts.Timeout},
	}
}

// APIURL returns the base URL this factory talks to, for REST endpoints that
// have no generated Connect client.
func (f *Factory) APIURL() string {
	return f.opts.APIURL
}

// Auth returns a Connect client for the AuthService.
func (f *Factory) Auth() authconnect.AuthServiceClient {
	return authconnect.NewAuthServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// CLI returns a Connect client for the CLIService.
func (f *Factory) CLI() cliconnect.CLIServiceClient {
	return cliconnect.NewCLIServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// ControlPlane returns a Connect client for the ControlPlaneService.
func (f *Factory) ControlPlane() controlplaneconnect.ControlPlaneServiceClient {
	return controlplaneconnect.NewControlPlaneServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// HTTPClient returns an authenticated client for REST, streaming, and
// WebSocket-adjacent endpoints that do not use generated Connect clients.
func (f *Factory) HTTPClient() *http.Client {
	return &http.Client{
		CheckRedirect: refuseCrossHostRedirect,
		Timeout:       f.httpClient.Timeout,
		Transport: &authTransport{
			base: http.DefaultTransport,
			opts: f.opts,
		},
	}
}

type authTransport struct {
	base http.RoundTripper
	opts Options
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.Header = req.Header.Clone()

	accessToken := t.opts.AccessToken
	if t.opts.AccessTokenSource != nil {
		var err error
		accessToken, err = t.opts.AccessTokenSource.AccessToken(req.Context())
		if err != nil {
			return nil, err
		}
	}
	if accessToken != "" {
		cloned.Header.Set("Authorization", "Bearer "+accessToken)
	} else if t.opts.APIKey != "" {
		cloned.Header.Set("x-evs-api-key", t.opts.APIKey)
	}
	if t.opts.OrgID != "" {
		cloned.Header.Set("x-evs-org-id", t.opts.OrgID)
	}
	if t.opts.TenantID != "" {
		cloned.Header.Set("x-evs-tenant-id", t.opts.TenantID)
	}
	return t.base.RoundTrip(cloned)
}

// connectOptions returns the standard set of Connect client options for this factory.
func (f *Factory) connectOptions() []connect.ClientOption {
	interceptors := []connect.Interceptor{f.authInterceptor()}
	if f.opts.UnaryInterceptor != nil {
		interceptors = append(interceptors, f.opts.UnaryInterceptor)
	}
	return []connect.ClientOption{connect.WithInterceptors(interceptors...)}
}

// authInterceptor injects authentication headers on every outbound call,
// unary and streaming. Bearer JWT (device-auth) goes into the Authorization
// header. A raw API key goes into the canonical x-evs-api-key header (the
// server also accepts the legacy x-mf-api-key from older CLIs).
//
// It used to be a unary-only interceptor. Connect skips those for streaming
// calls, so a server-streaming RPC made through the shared client went out
// with no credential at all.
func (f *Factory) authInterceptor() connect.Interceptor {
	return &authHeaderInterceptor{factory: f}
}

type authHeaderInterceptor struct{ factory *Factory }

func (i *authHeaderInterceptor) setHeaders(ctx context.Context, h http.Header) error {
	f := i.factory
	accessToken := f.opts.AccessToken
	if f.opts.AccessTokenSource != nil {
		var err error
		accessToken, err = f.opts.AccessTokenSource.AccessToken(ctx)
		if err != nil {
			return err
		}
	}
	if accessToken != "" {
		h.Set("Authorization", "Bearer "+accessToken)
	} else if f.opts.APIKey != "" {
		h.Set("x-evs-api-key", f.opts.APIKey)
	}
	if f.opts.OrgID != "" {
		h.Set("x-evs-org-id", f.opts.OrgID)
	}
	if f.opts.TenantID != "" {
		h.Set("x-evs-tenant-id", f.opts.TenantID)
	}
	return nil
}

func (i *authHeaderInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if err := i.setHeaders(ctx, req.Header()); err != nil {
			return nil, err
		}
		return next(ctx, req)
	}
}

func (i *authHeaderInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		conn := next(ctx, spec)
		if err := i.setHeaders(ctx, conn.RequestHeader()); err != nil {
			return &failedStreamingClientConn{StreamingClientConn: conn, err: err}
		}
		return conn
	}
}

type failedStreamingClientConn struct {
	connect.StreamingClientConn
	err error
}

func (c *failedStreamingClientConn) Send(any) error    { return c.err }
func (c *failedStreamingClientConn) Receive(any) error { return c.err }
func (c *failedStreamingClientConn) CloseRequest() error {
	return c.err
}
func (c *failedStreamingClientConn) CloseResponse() error {
	return c.err
}

func (i *authHeaderInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

// Agents returns a Connect client for the AgentsService.
func (f *Factory) Agents() agentsconnect.AgentsServiceClient {
	return agentsconnect.NewAgentsServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// Sandbox returns the AgentsService client that owns sandbox RPCs.
func (f *Factory) Sandbox() agentsconnect.AgentsServiceClient {
	return agentsconnect.NewAgentsServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// AgentsStreaming returns an authenticated AgentsService client without a
// request timeout so RunTurnStream can remain open for long-running turns.
func (f *Factory) AgentsStreaming() agentsconnect.AgentsServiceClient {
	return agentsconnect.NewAgentsServiceClient(&http.Client{
		CheckRedirect: refuseCrossHostRedirect,
		Transport: &authTransport{
			base: http.DefaultTransport,
			opts: f.opts,
		},
	}, f.opts.APIURL, f.connectOptions()...)
}

// Functions returns a Connect client for the FunctionsService.
func (f *Factory) Functions() functionsconnect.FunctionsServiceClient {
	return functionsconnect.NewFunctionsServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// Memory returns a Connect client for the MemoryService.
func (f *Factory) Memory() memorypbconnect.MemoryServiceClient {
	return memorypbconnect.NewMemoryServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// ErrNoUserSession means the credential is valid but is not tied to a person,
// which is what an API key looks like to the identity endpoint.
var ErrNoUserSession = errors.New("this credential is an API key, not a signed-in person")

// Whoami calls the CLI identity endpoint, which supports both API keys and
// device-auth Bearer tokens.
func (f *Factory) Whoami(ctx context.Context) (*WhoamiResult, error) {
	resp, err := f.CLI().Whoami(ctx, connect.NewRequest(&cliv1.WhoamiRequest{}))
	if err != nil {
		return nil, MapError(err)
	}
	identity := resp.Msg
	if identity.GetUserId() == "" {
		return nil, ErrNoUserSession
	}
	return &WhoamiResult{
		UserID:  identity.GetUserId(),
		Email:   identity.GetEmail(),
		OrgID:   identity.GetOrgId(),
		OrgSlug: identity.GetOrgSlug(),
	}, nil
}

// MapError converts a Connect/gRPC error into a human-readable CLI error.
func MapError(err error) error {
	if err == nil {
		return nil
	}
	var connectErr *connect.Error
	if errors.As(err, &connectErr) {
		code := connectErr.Code()
		msg := stripCodePrefixes(connectErr.Message())
		switch code {
		case connect.CodeUnauthenticated:
			return unauthenticatedError(msg)
		case connect.CodePermissionDenied:
			return fmt.Errorf("permission denied: %s", msg)
		case connect.CodeNotFound:
			return fmt.Errorf("not found: %s", msg)
		case connect.CodeAlreadyExists:
			return fmt.Errorf("already exists: %s", msg)
		case connect.CodeInvalidArgument:
			return fmt.Errorf("invalid argument: %s", msg)
		case connect.CodeResourceExhausted:
			return fmt.Errorf("rate limited: %s", msg)
		case connect.CodeUnavailable:
			return fmt.Errorf("server unavailable - check your API URL or try again")
		default:
			if msg != "" {
				return fmt.Errorf("%s", msg)
			}
			return fmt.Errorf("API error (%s)", strings.ToLower(code.String()))
		}
	}
	return err
}

// stripCodePrefixes removes error-code prefixes such as "not_found: " that a
// server adds when it wraps one RPC error inside another, so the user reads
// "not found: object not found" rather than "not found: not_found: object
// not found".
func stripCodePrefixes(msg string) string {
	for {
		trimmed := false
		for code := connect.CodeCanceled; code <= connect.CodeUnauthenticated; code++ {
			prefix := code.String() + ": "
			if strings.HasPrefix(msg, prefix) {
				msg = strings.TrimPrefix(msg, prefix)
				trimmed = true
			}
		}
		if !trimmed {
			return msg
		}
	}
}

// unauthenticatedError turns the server's refusal into the next step for the
// user. The server gives three different answers that all arrive as
// Unauthenticated, and "run evs login" is only right for one of them.
func unauthenticatedError(serverMessage string) error {
	lower := strings.ToLower(serverMessage)
	switch {
	case strings.Contains(lower, "invalid authorization token"):
		// Logged in, but the login token does not cover this call.
		return fmt.Errorf("this command needs an API key; `evs login` does not cover it yet.\n" +
			"Create a key in the dashboard (Settings > Vault > API Keys),\n" +
			"then pass --api-key or set EVS_API_KEY")
	case strings.Contains(lower, "cli access token"):
		return fmt.Errorf("your login has expired or is no longer valid - run `evs login` again")
	case strings.Contains(lower, "api key"):
		return fmt.Errorf("the API key was not accepted - check --api-key / EVS_API_KEY, or run `evs login`")
	}
	return fmt.Errorf("not authenticated - run `evs login` first")
}

// Providers returns a Connect client for the ProvidersService.
func (f *Factory) Providers() providersconnect.ProvidersServiceClient {
	return providersconnect.NewProvidersServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// ModelDiscovery returns a Connect client for the ModelDiscoveryService.
func (f *Factory) ModelDiscovery() model_discoveryconnect.ModelDiscoveryServiceClient {
	return model_discoveryconnect.NewModelDiscoveryServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// Gateway returns a Connect client for the GatewayService.
func (f *Factory) Gateway() gatewayconnect.GatewayServiceClient {
	return gatewayconnect.NewGatewayServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// GatewayStreaming returns an authenticated GatewayService client without a
// request timeout so streamed completions can run until the caller cancels.
func (f *Factory) GatewayStreaming() gatewayconnect.GatewayServiceClient {
	return gatewayconnect.NewGatewayServiceClient(&http.Client{
		CheckRedirect: refuseCrossHostRedirect,
		Transport: &authTransport{
			base: http.DefaultTransport,
			opts: f.opts,
		},
	}, f.opts.APIURL, f.connectOptions()...)
}

// APIKeys returns a Connect client for the ApiKeyService.
func (f *Factory) APIKeys() api_keyconnect.ApiKeyServiceClient {
	return api_keyconnect.NewApiKeyServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// Organizations returns a Connect client for the OrganizationService.
func (f *Factory) Organizations() orgconnect.OrganizationServiceClient {
	return orgconnect.NewOrganizationServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// refuseCrossHostRedirect stops the client from following a redirect to a
// different host. Every request carries the caller's credential (the API key
// travels in a custom header that Go does not strip on redirect, and the auth
// transport re-adds the bearer on every hop), so following a redirect would
// hand that credential to whatever host the response named.
func refuseCrossHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		return fmt.Errorf("refusing to follow a redirect from %s to another host (%s)", via[0].URL.Host, req.URL.Host)
	}
	return nil
}

// RefuseCrossHostRedirect exposes the CLI's redirect policy to direct upload
// clients. Keeping this wrapper here ensures credentials and presigned upload
// URLs are protected by the same cross-host rule.
func RefuseCrossHostRedirect(req *http.Request, via []*http.Request) error {
	return refuseCrossHostRedirect(req, via)
}

// Channels returns a Connect client for the ChannelsService.
func (f *Factory) Channels() channelsconnect.ChannelsServiceClient {
	return channelsconnect.NewChannelsServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// Sites returns a Connect client for the SitesService.
func (f *Factory) Sites() hostingconnect.SitesServiceClient {
	return hostingconnect.NewSitesServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// Storage returns a Connect client for the ObjectStorageService.
func (f *Factory) Storage() storageconnect.ObjectStorageServiceClient {
	return storageconnect.NewObjectStorageServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// Traces returns a Connect client for the TracesService.
func (f *Factory) Traces() tracesconnect.TracesServiceClient {
	return tracesconnect.NewTracesServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// TracesStreaming returns an authenticated TracesService client without a
// request timeout so live trace streams can remain open until cancellation.
func (f *Factory) TracesStreaming() tracesconnect.TracesServiceClient {
	return tracesconnect.NewTracesServiceClient(&http.Client{
		CheckRedirect: refuseCrossHostRedirect,
		Transport: &authTransport{
			base: http.DefaultTransport,
			opts: f.opts,
		},
	}, f.opts.APIURL, f.connectOptions()...)
}

// Logs returns a Connect client for the LogsService.
func (f *Factory) Logs() logsconnect.LogsServiceClient {
	return logsconnect.NewLogsServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// LogsStreaming returns an authenticated LogsService client without a request
// timeout so live log streams can remain open until cancellation.
func (f *Factory) LogsStreaming() logsconnect.LogsServiceClient {
	return logsconnect.NewLogsServiceClient(&http.Client{
		CheckRedirect: refuseCrossHostRedirect,
		Transport: &authTransport{
			base: http.DefaultTransport,
			opts: f.opts,
		},
	}, f.opts.APIURL, f.connectOptions()...)
}

// Issues returns a Connect client for the IssuesService.
func (f *Factory) Issues() issuesconnect.IssuesServiceClient {
	return issuesconnect.NewIssuesServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// Alerts returns a Connect client for the AlertsService.
func (f *Factory) Alerts() alertsconnect.AlertsServiceClient {
	return alertsconnect.NewAlertsServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// Datasets returns a Connect client for the DatasetService.
func (f *Factory) Datasets() datasetsconnect.DatasetServiceClient {
	return datasetsconnect.NewDatasetServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// Evals returns a Connect client for the EvalService.
func (f *Factory) Evals() datasetsconnect.EvalServiceClient {
	return datasetsconnect.NewEvalServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// MCP returns a Connect client for the McpService.
func (f *Factory) MCP() mcpconnect.McpServiceClient {
	return mcpconnect.NewMcpServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// Workflows returns a Connect client for the WorkflowsService.
func (f *Factory) Workflows() workflowsconnect.WorkflowsServiceClient {
	return workflowsconnect.NewWorkflowsServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}

// WorkflowsStreaming returns an authenticated WorkflowsService client without
// a request timeout so workflow execution streams can run until completion.
func (f *Factory) WorkflowsStreaming() workflowsconnect.WorkflowsServiceClient {
	return workflowsconnect.NewWorkflowsServiceClient(&http.Client{
		CheckRedirect: refuseCrossHostRedirect,
		Transport: &authTransport{
			base: http.DefaultTransport,
			opts: f.opts,
		},
	}, f.opts.APIURL, f.connectOptions()...)
}

// Prompts returns a Connect client for the PromptService.
func (f *Factory) Prompts() promptsconnect.PromptServiceClient {
	return promptsconnect.NewPromptServiceClient(f.httpClient, f.opts.APIURL, f.connectOptions()...)
}
