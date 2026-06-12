package contextkeys

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/pkg/ctxkeys"
	"google.golang.org/grpc/metadata"
)

// Context key types for user identification
const (
	// UserIDKey stores the extracted user ID in context
	UserIDKey key = iota + 100 // Start at 100 to avoid conflicts with existing keys
	// APIKeyHashKey stores the hashed API key in context
	APIKeyHashKey
	// TenantIDKey stores the tenant/organization ID in context
	TenantIDKey
)

// User ID header names (in order of priority)
var userIDHeaders = []string{
	common.XUserID,
	common.EverstackUserID,
}

// Tenant ID header names (in order of priority)
var tenantIDHeaders = []string{
	common.XOrgID,
	"x-org-id",
	"x-everstack-org-id",
}

// ExtractUserID extracts user ID from context/headers with fallback generation.
// Priority order:
// 1. Check x-user-id, x-everstack-user-id headers
// 2. Check JWT claims (sub, user_id) if present
// 3. Generate deterministic ID from API key hash
func ExtractUserID(ctx context.Context, apiKeyHash string) string {
	// 1. Try to get from context (if already extracted)
	if userID, ok := ctx.Value(UserIDKey).(string); ok && userID != "" {
		return userID
	}

	// 2. Try to get from gRPC metadata headers
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		for _, header := range userIDHeaders {
			if values := md.Get(header); len(values) > 0 && values[0] != "" {
				return strings.TrimSpace(values[0])
			}
		}
	}

	// 3. Fallback: generate deterministic ID from API key hash
	if apiKeyHash != "" {
		// Use first 12 chars of hash for readability
		prefix := apiKeyHash
		if len(prefix) > 12 {
			prefix = prefix[:12]
		}
		return "user_" + prefix
	}

	// 4. Ultimate fallback
	return "anonymous"
}

// ExtractTenantID extracts tenant/organization ID from context/headers.
func ExtractTenantID(ctx context.Context) string {
	if tenantID := GetTenantID(ctx); tenantID != "" {
		return tenantID
	}

	// 1. Try to get from context (if already extracted)
	if tenantID, ok := ctx.Value(TenantIDKey).(string); ok && tenantID != "" {
		return tenantID
	}

	// 2. Try to get from gRPC metadata headers
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		for _, header := range tenantIDHeaders {
			if values := md.Get(header); len(values) > 0 && values[0] != "" {
				return strings.TrimSpace(values[0])
			}
		}
	}

	return ""
}

// ExtractAPIKeyHash extracts or computes the API key hash from context/headers.
func ExtractAPIKeyHash(ctx context.Context) string {
	// 1. Try to get from context (if already stored)
	if hash, ok := ctx.Value(APIKeyHashKey).(string); ok && hash != "" {
		return hash
	}

	// 2. Try to get API key from headers and hash it
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		apiKeyHeaders := []string{"x-mf-api-key", "x-everstack-api-key"}
		for _, header := range apiKeyHeaders {
			if values := md.Get(header); len(values) > 0 && values[0] != "" {
				return hashString(values[0])
			}
		}
	}

	return ""
}

// WithUserID returns a new context with the user ID stored.
func WithUserID(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, UserIDKey, userID)
}

// WithAPIKeyHash returns a new context with the API key hash stored.
func WithAPIKeyHash(ctx context.Context, hash string) context.Context {
	return context.WithValue(ctx, APIKeyHashKey, hash)
}

// WithTenantID returns a new context with the tenant ID stored.
// Delegates to pkg/ctxkeys for cross-module compatibility.
func WithTenantID(ctx context.Context, tenantID string) context.Context {
	return ctxkeys.WithTenantID(ctx, tenantID)
}

// GetUserID retrieves the user ID from context.
func GetUserID(ctx context.Context) string {
	if userID, ok := ctx.Value(UserIDKey).(string); ok {
		return userID
	}
	return ""
}

// GetAPIKeyHash retrieves the API key hash from context.
func GetAPIKeyHash(ctx context.Context) string {
	if hash, ok := ctx.Value(APIKeyHashKey).(string); ok {
		return hash
	}
	return ""
}

// GetTenantID retrieves the tenant ID from context.
// Delegates to pkg/ctxkeys for cross-module compatibility.
func GetTenantID(ctx context.Context) string {
	return ctxkeys.TenantIDFromContext(ctx)
}

// hashString creates a SHA256 hash of the input string.
func hashString(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// ExtractRequestContext extracts all user/tenant context from the request.
// This is a convenience function that extracts userID, apiKeyHash, and tenantID.
func ExtractRequestContext(ctx context.Context) (userID, apiKeyHash, tenantID string) {
	apiKeyHash = ExtractAPIKeyHash(ctx)
	userID = ExtractUserID(ctx, apiKeyHash)
	tenantID = ExtractTenantID(ctx)
	return
}

// WithRequestContext enriches context with user, API key hash, and tenant ID.
func WithRequestContext(ctx context.Context, userID, apiKeyHash, tenantID string) context.Context {
	if userID != "" {
		ctx = WithUserID(ctx, userID)
	}
	if apiKeyHash != "" {
		ctx = WithAPIKeyHash(ctx, apiKeyHash)
	}
	if tenantID != "" {
		ctx = WithTenantID(ctx, tenantID)
	}
	return ctx
}

// WithAPIKeyHashSecret stores a per-tenant HMAC secret in the context.
// Delegates to pkg/ctxkeys for cross-module compatibility.
func WithAPIKeyHashSecret(ctx context.Context, secret string) context.Context {
	return ctxkeys.WithAPIKeyHashSecret(ctx, secret)
}

// APIKeyHashSecretFromContext retrieves the per-tenant HMAC secret, or "".
// Delegates to pkg/ctxkeys for cross-module compatibility.
func APIKeyHashSecretFromContext(ctx context.Context) string {
	return ctxkeys.APIKeyHashSecretFromContext(ctx)
}

// WithInternalCall marks a context as an internal call.
// Internal calls (like embedding generation for semantic cache) should not be
// tracked in health metrics or counted as user requests.
func WithInternalCall(ctx context.Context) context.Context {
	return context.WithValue(ctx, InternalCall, true)
}

// IsInternalCall checks if the context is marked as an internal call.
func IsInternalCall(ctx context.Context) bool {
	if v, ok := ctx.Value(InternalCall).(bool); ok {
		return v
	}
	return false
}
