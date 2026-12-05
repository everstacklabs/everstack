package retention

import (
	"net/http"
	"strings"

	"connectrpc.com/connect"
)

// AllowedPath is intentionally closed to new APIs. Stateful APIs, including
// reads of pre-existing content, must not become reachable by adding a route.
// Authentication, authorization and license checks still run downstream.
func AllowedPath(method, path string) bool {
	if strings.HasPrefix(path, "/openai/v1/") {
		path = strings.TrimPrefix(path, "/openai")
	}
	if method == http.MethodPost {
		switch path {
		case "/v1/chat/completions", "/v1/embeddings", "/v1/moderations", "/v1/rerank":
			return true
		}
	}
	if method == http.MethodGet || method == http.MethodHead {
		switch path {
		case "/", "/index.html", "/login", "/settings/gateway", "/favicon.ico", "/manifest.json", "/v1/models", "/v1/gateway/models", "/healthz", "/readyz",
			"/debug/healthz", "/debug/ready", "/debug/version", "/metrics/fastpath":
			return true
		}
		if strings.HasPrefix(path, "/assets/") {
			return true
		}
	}
	if method != http.MethodPost {
		return false
	}
	const gateway = "/everstack.gateway.v1.GatewayService/"
	if strings.HasPrefix(path, gateway) {
		switch strings.TrimPrefix(path, gateway) {
		case "ChatCompletion", "Embeddings", "Moderation", "Rerank", "ListModels",
			"GetGateway", "ActivateGatewayInstance", "GetGatewayInstanceStatus",
			"GetTrialStatus", "GetLicenseMonitorStatus", "RefreshLicenseMonitor", "GetPlans",
			"StoreUpgradeCallbackSecret", "GetUpgradeCallbackSecret", "ActivationCallback",
			"SubscriptionStatusCallback":
			return true
		}
	}
	// Enumerate methods as well as services so a future content-bearing method
	// cannot inherit access. Whole-config file APIs are intentionally excluded.
	service, operation, ok := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if !ok {
		return false
	}
	switch service {
	case "everstack.config.v1.ConfigService":
		return operation == "GetDataRetention" || operation == "UpdateDataRetention"
	case "everstack.health.v1.HealthService":
		return operation == "Health" || operation == "GetSystemInfo"
	case "everstack.modelmetrics.v1.PublicModelMetricsService":
		// Public, unauthenticated, read-only catalog aggregates for everstack.ai.
		// They carry no caller identity, so policy resolution always fails closed
		// for them, and they return k-anonymous counts across tenants, never any
		// one organization's content.
		switch operation {
		case "GetReport", "Compare", "GetProviderModelBreakdown":
			return true
		}
	case "everstack.auth.v1.AuthService":
		switch operation {
		case "GetSession", "GetAuthURL", "Authenticate", "SignOut", "RefreshSession",
			"CreateInstanceConnectSession", "GetInstanceConnectSession", "CompleteInstanceConnect",
			"CreateDeviceAuthorization", "ExchangeDeviceCode", "ApproveDeviceAuthorization",
			"GetDeviceAuthorizationStatus", "GetAuthMode", "Register", "Login",
			"RequestMagicLink", "VerifyMagicLink", "RequestPasswordReset", "CompletePasswordReset",
			"CompleteEmailVerification", "InviteTeamMember", "AcceptInvitation", "ListTeamMembers",
			"RemoveTeamMember", "RevokeInvitation":
			return true
		}
	case "everstack.api_key.v1.ApiKeyService":
		switch operation {
		case "CreateApiKey", "RegenerateApiKey", "UpdateApiKey", "DeleteApiKey", "GetApiKey", "ListApiKeys":
			return true
		}
	case "everstack.providers.v1.ProvidersService":
		switch operation {
		case "ListProviderCatalog", "ListConfiguredProviders", "GetProvider", "ConfigureProvider",
			"ToggleProvider", "DeleteProviderConfiguration", "AddProviderAPIKey", "UpdateAPIKeyWeight",
			"ToggleAPIKey", "DeleteProviderAPIKey", "ListProviderAPIKeys", "GetSyncStatus":
			return true
		}
	}
	return false
}

// WrapHTTP runs after authentication and before reading customer content.
func WrapHTTP(next http.Handler) http.Handler {
	errors := connect.NewErrorWriter()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Scope must already be supplied by verified tenant/auth middleware.
		// Resolve once per request, without a mutable process-wide policy.
		policy := Enabled(r.Context())
		r = r.WithContext(WithPolicy(r.Context(), policy))
		if !policy {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		method := r.Method
		if method == http.MethodOptions {
			method = r.Header.Get("Access-Control-Request-Method")
		}
		if !AllowedPath(method, r.URL.Path) {
			_ = errors.Write(w, r, connect.NewError(connect.CodeFailedPrecondition, ErrContentPersistence))
			return
		}
		next.ServeHTTP(w, r)
	})
}
