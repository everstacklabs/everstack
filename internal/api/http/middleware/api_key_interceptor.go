package middleware

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/commands/handlers/gateway/chat"
	"github.com/everstacklabs/everstack/internal/cqrs"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	apikey "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
)

const (
	// Error response structure
	ErrorResponseType = "error"
)

// APIKeyInterceptor validates API keys and adds correlation IDs
type APIKeyInterceptor struct {
	allowMissing bool
}

// NewAPIKeyInterceptor creates a new API key interceptor
func NewAPIKeyInterceptor(allowMissing bool) *APIKeyInterceptor {
	return &APIKeyInterceptor{
		allowMissing: allowMissing,
	}
}

// WithAPIKeyValidation wraps an http.Handler with API key validation
func (i *APIKeyInterceptor) WithAPIKeyValidation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Generate correlation ID for this request
		ctx, correlationID := correlation.EnsureCorrelationID(r.Context())
		r = r.WithContext(ctx)

		// Add correlation ID to response headers
		w.Header().Set(correlation.CorrelationIDHeader, correlationID)

		// Allow CreateApiKey without API key header: require Authorization Bearer and bypass DB validation
		path := r.URL.Path
		if strings.HasSuffix(path, "/everstack.api_key.v1.ApiKeyService/CreateApiKey") || strings.HasSuffix(path, "/api-key/create") {
			if !hasAuthBearer(r.Header) {
				i.writeErrorResponse(w, http.StatusUnauthorized, "Authorization header required", correlationID)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		// Validate API key
		if !i.validateAPIKey(r) {
			i.writeErrorResponse(w, http.StatusUnauthorized, "API key is required", correlationID)
			return
		}

		// If a CQRS system is in context, validate API key exists (by hash) and not revoked. Mandatory.
		sys, err := cqrs.GetSystemFromContext(ctx)
		if err != nil || sys == nil {
			i.writeErrorResponse(w, http.StatusUnauthorized, "API key validation unavailable", correlationID)
			return
		}
		apiKey := extractAPIKeyFromHeaders(r.Header)
		// Prefer HMAC hash when configured; else fallback to legacy
		hash := ""
		if hv, ok := apikeylib.Hash(apiKey); ok {
			hash = hv
		} else {
			hash = chat.HashAPIKey(apiKey)
		}
		q := apikey.NewGetApiKeyByHashQuery(hash, "", "")
		resp, qerr := sys.QueryBus.Execute(ctx, q)
		if qerr != nil || resp == nil {
			i.writeErrorResponse(w, http.StatusUnauthorized, "Invalid API key", correlationID)
			return
		}
		if qr, ok := resp.(*query.Response); ok {
			if qr.Data == nil {
				i.writeErrorResponse(w, http.StatusUnauthorized, "Invalid API key", correlationID)
				return
			}
		} else {
			i.writeErrorResponse(w, http.StatusUnauthorized, "Invalid API key", correlationID)
			return
		}

		// Call the next handler
		next.ServeHTTP(w, r)
	})
}

func extractAPIKeyFromHeaders(h http.Header) string {
	if authHeader := h.Get(common.Authorization); authHeader != "" {
		if strings.HasPrefix(authHeader, "Bearer ") {
			key := strings.TrimPrefix(authHeader, "Bearer ")
			if key != "" {
				return key
			}
		}
	}
	if v := h.Get(common.EverstackApiKey); v != "" {
		return v
	}
	return ""
}

func hasAuthBearer(hdr http.Header) bool {
	authHeader := hdr.Get(common.Authorization)
	if authHeader != "" && strings.HasPrefix(authHeader, "Bearer ") {
		key := strings.TrimPrefix(authHeader, "Bearer ")
		if key != "" {
			return true
		}
	}
	return false
}

// validateAPIKey checks if the request has an API key
func (i *APIKeyInterceptor) validateAPIKey(r *http.Request) bool {
	// If missing API keys are allowed, skip validation
	if i.allowMissing {
		return true
	}

	// Check for API key in Authorization header (Bearer token)
	authHeader := r.Header.Get(common.Authorization)
	if authHeader != "" {
		if strings.HasPrefix(authHeader, "Bearer ") {
			apiKey := strings.TrimPrefix(authHeader, "Bearer ")
			if apiKey != "" {
				return true
			}
		}
	}

	// Check for API key in x-everstack-apikey header
	apiKey := r.Header.Get(common.EverstackApiKey)
	return apiKey != ""
}

// writeErrorResponse writes an error response with correlation ID
func (i *APIKeyInterceptor) writeErrorResponse(w http.ResponseWriter, statusCode int, message string, correlationID string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(correlation.CorrelationIDHeader, correlationID)
	w.WriteHeader(statusCode)

	errorResponse := map[string]interface{}{
		"error": map[string]interface{}{
			"type":    ErrorResponseType,
			"message": message,
			"code":    statusCode,
		},
	}

	responseJSON, err := json.Marshal(errorResponse)
	if err != nil {
		logger.WithError(err).Error("Failed to marshal error response")
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	w.Write(responseJSON)
}

// WithAPIKeyValidation is a convenience function that creates an interceptor and wraps a handler
func WithAPIKeyValidation(next http.Handler, allowMissing bool) http.Handler {
	interceptor := NewAPIKeyInterceptor(allowMissing)
	return interceptor.WithAPIKeyValidation(next)
}
