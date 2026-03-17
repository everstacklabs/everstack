package middleware

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/api/common"
	http_util "github.com/everstacklabs/everstack/internal/api/http"
	apilic "github.com/everstacklabs/everstack/internal/api/policy"
	"github.com/everstacklabs/everstack/internal/commands/handlers/gateway/chat"
	"github.com/everstacklabs/everstack/internal/cqrs"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/handlers/gateway/fastpath"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	apikey "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
	"github.com/everstacklabs/everstack/pkg/tenant"
)

const (
	// Error response structure
	ErrorResponseType = "error"
)

// APIKeyInterceptor validates API keys and adds correlation IDs
type APIKeyInterceptor struct {
	allowMissing bool
	policy       *apilic.Policy
	cache        map[string]apiKeyCacheEntry
	mu           sync.RWMutex
	cacheTTL     time.Duration
	sessionDB    *sqlx.DB // direct DB session validation for self-hosted mode
	sessionCache sync.Map // map[token]apiKeyCacheEntry
}

// NewAPIKeyInterceptor creates a new API key interceptor with policy loaded from global config
func NewAPIKeyInterceptor(allowMissing bool) *APIKeyInterceptor {
	return &APIKeyInterceptor{
		allowMissing: allowMissing,
		policy:       apilic.FromGlobal(),
		cache:        make(map[string]apiKeyCacheEntry, 1024),
		cacheTTL:     60 * time.Second,
	}
}

type apiKeyCacheEntry struct {
	valid     bool
	expiresAt time.Time
}

// WithAPIKeyValidation wraps an http.Handler with API key validation
func (i *APIKeyInterceptor) WithAPIKeyValidation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Detect endpoint type from path and generate appropriate correlation ID
		path := r.URL.Path
		endpoint := correlation.DetectEndpointFromPath(path)
		corrStart := time.Now()
		ctx, correlationID := correlation.EnsureEndpointCorrelationID(r.Context(), endpoint)
		r = r.WithContext(ctx)
		corrDuration := time.Since(corrStart)

		// Add correlation ID to response headers
		w.Header().Set(correlation.CorrelationIDHeader, correlationID)

		if i.policy != nil && i.policy.ShouldBypassPath(path) {
			logger.WithFields(map[string]interface{}{
				"path":           path,
				"correlation_id": correlationID,
			}).Debug("Bypassing API key validation per policy")
			next.ServeHTTP(w, r)
			return
		}

		// Skip API key validation for Vite dev server assets (HMR, client, etc.)
		if isViteDevServerPath(path) {
			next.ServeHTTP(w, r)
			return
		}

		// Managed/shared tenant requests are authenticated by tenant middleware.
		if tenant.ConfigFromContext(r.Context()) != nil {
			next.ServeHTTP(w, r)
			return
		}
		if contextkeys.IsTenantAuthenticated(r.Context()) {
			next.ServeHTTP(w, r)
			return
		}

		// Allow missing API key when request is same-origin as the server (frontend served by this instance)
		if isSameOriginRequest(r) || i.allowMissing {
			next.ServeHTTP(w, r)
			return
		}

		// Self-hosted session auth: validate session cookie directly against DB
		if i.sessionDB != nil {
			if cookie, err := r.Cookie("es_everstack_session"); err == nil && cookie.Value != "" {
				if i.validateSessionDB(r.Context(), cookie.Value) {
					next.ServeHTTP(w, r)
					return
				}
			}
		}

		// Validate API key presence
		validateStart := time.Now()

		// Deployment invoke endpoints use their own Bearer-token auth (deployment API keys)
		if strings.HasPrefix(path, "/v1/deploy/") {
			next.ServeHTTP(w, r)
			return
		}

		// Explicitly reject Authorization header for non-exempt routes
		if hasAuthBearer(r.Header) {
			i.writeErrorResponse(w, http.StatusUnauthorized, "Invalid authorization token; use "+common.EverstackApiKey, correlationID)
			return
		}
		if !i.validateAPIKey(r) {
			return
		}
		validateDuration := time.Since(validateStart)

		// If a CQRS system is in context, validate API key exists (by hash) and not revoked. Mandatory.
		cqrsStart := time.Now()
		sys, err := cqrs.GetSystemFromContext(ctx)
		if err != nil || sys == nil {
			i.writeErrorResponse(w, http.StatusUnauthorized, "API key validation unavailable", correlationID)
			return
		}
		cqrsDuration := time.Since(cqrsStart)

		// Extract and hash API key
		extractStart := time.Now()
		apiKey := extractAPIKeyFromHeaders(r.Header)

		// Fast-Path Auth Check (Bloom Filter + Lock-Free Cache)
		// This bypasses hashing and local mutex map if possible.
		if engine := fastpath.GetGlobalEngine(); engine != nil && engine.IsEnabled() {
			valid, definitelyInvalid := engine.ValidateAPIKey(apiKey)
			if valid {
				// Fast-path hit!
				next.ServeHTTP(w, r)
				return
			}
			if definitelyInvalid {
				// Fast-path rejection (Bloom Filter says no)
				i.writeErrorResponse(w, http.StatusUnauthorized, "Invalid API key", correlationID)
				return
			}
			// Fall through to DB validation if Bloom filter says "maybe"
		}

		// Prefer HMAC hash when configured; else fallback to legacy
		hash := ""
		if hv, ok := apikeylib.HashFromContext(r.Context(), apiKey); ok {
			hash = hv
		} else {
			hash = chat.HashAPIKey(apiKey)
		}
		extractDuration := time.Since(extractStart)

		// Cache fast-path
		cacheStart := time.Now()
		if valid, hit := i.lookupCache(hash); hit {
			if valid {
				cacheDuration := time.Since(cacheStart)
				totalDuration := time.Since(start)
				logger.WithFields(map[string]interface{}{
					"correlation_id":       correlationID,
					"corr_duration_us":     corrDuration.Microseconds(),
					"validate_duration_us": validateDuration.Microseconds(),
					"cqrs_duration_us":     cqrsDuration.Microseconds(),
					"extract_duration_us":  extractDuration.Microseconds(),
					"cache_duration_us":    cacheDuration.Microseconds(),
					"total_duration_us":    totalDuration.Microseconds(),
					"cache_hit":            true,
				}).Debug("API key validation profiling (cache hit)")
				next.ServeHTTP(w, r)
				return
			}
			i.writeErrorResponse(w, http.StatusUnauthorized, "Invalid API key", correlationID)
			return
		}
		cacheDuration := time.Since(cacheStart)

		// Database lookup
		dbStart := time.Now()
		q := apikey.NewGetApiKeyByHashQuery(hash, "", "")
		queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		resp, qerr := sys.QueryBus.Execute(queryCtx, q)
		cancel()
		if qerr != nil || resp == nil {
			i.rememberCache(hash, false)
			i.writeErrorResponse(w, http.StatusUnauthorized, "Invalid API key", correlationID)
			return
		}
		if qr, ok := resp.(*query.Response); ok {
			if qr.Data == nil {
				i.rememberCache(hash, false)
				i.writeErrorResponse(w, http.StatusUnauthorized, "Invalid API key", correlationID)
				return
			}
			i.rememberCache(hash, true)

			// Mark as valid in fast-path cache
			if engine := fastpath.GetGlobalEngine(); engine != nil && engine.IsEnabled() {
				engine.MarkAPIKeyValid(apiKey)
			}
		} else {
			i.rememberCache(hash, false)
			i.writeErrorResponse(w, http.StatusUnauthorized, "Invalid API key", correlationID)
			return
		}
		dbDuration := time.Since(dbStart)

		totalDuration := time.Since(start)
		logger.WithFields(map[string]interface{}{
			"correlation_id":       correlationID,
			"corr_duration_us":     corrDuration.Microseconds(),
			"validate_duration_us": validateDuration.Microseconds(),
			"cqrs_duration_us":     cqrsDuration.Microseconds(),
			"extract_duration_us":  extractDuration.Microseconds(),
			"cache_duration_us":    cacheDuration.Microseconds(),
			"db_duration_us":       dbDuration.Microseconds(),
			"total_duration_us":    totalDuration.Microseconds(),
			"cache_hit":            false,
		}).Debug("API key validation profiling (cache miss)")

		// Call the next handler
		next.ServeHTTP(w, r)
	})
}

// isViteDevServerPath checks if the request is for Vite dev server assets
// that should bypass API key validation during development
func isViteDevServerPath(path string) bool {
	vitePatterns := []string{
		"/@vite/",
		"/@react-refresh",
		"/@fs/",
		"/src/",
		"/node_modules/",
		"/@id/",
		"/__vite_ping",
	}
	for _, pattern := range vitePatterns {
		if strings.HasPrefix(path, pattern) || strings.Contains(path, pattern) {
			return true
		}
	}
	// Also allow common static assets
	if strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".css") ||
		strings.HasSuffix(path, ".tsx") || strings.HasSuffix(path, ".ts") ||
		strings.HasSuffix(path, ".jsx") || strings.HasSuffix(path, ".map") {
		return true
	}
	return false
}

// isSameOriginRequest returns true when the HTTP request originates from the same origin
// (scheme + host[:port]) as the server handling the request. This allows skipping API key
// validation for first-party browser calls to the embedded admin UI.
//
// IMPORTANT: This function requires explicit browser headers (Origin, Referer, or Sec-Fetch-Site)
// to prevent bypassing API key validation via curl/programmatic requests to localhost.
func isSameOriginRequest(r *http.Request) bool {
	dc := http_util.DomainContext(r.Context())
	serverOrigin := dc.Origin()

	// 1) Explicit Origin header match (sent by browsers for CORS requests)
	if o := r.Header.Get(common.Origin); o != "" && o == serverOrigin {
		return true
	}
	// 2) Referer matches server origin (sent by browsers for navigation)
	if ref := r.Header.Get("Referer"); ref != "" && strings.HasPrefix(ref, serverOrigin+"/") {
		return true
	}
	// 3) Sec-Fetch-Site hint header sent by modern browsers for same-origin navigations
	// This is a security header that cannot be spoofed by curl/scripts
	if sfs := r.Header.Get("Sec-Fetch-Site"); strings.EqualFold(sfs, "same-origin") || strings.EqualFold(sfs, "none") {
		// "same-origin" = same origin request
		// "none" = user navigation (typing URL, bookmark, etc.)
		return true
	}

	// NOTE: We do NOT check r.Host alone because curl requests to localhost
	// would bypass API key validation. Same-origin detection MUST rely on
	// browser-specific headers that cannot be easily spoofed.

	return false
}

func (i *APIKeyInterceptor) lookupCache(hash string) (bool, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	if e, ok := i.cache[hash]; ok {
		if time.Now().Before(e.expiresAt) {
			return e.valid, true
		}
	}
	return false, false
}

func (i *APIKeyInterceptor) rememberCache(hash string, valid bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.cache[hash] = apiKeyCacheEntry{valid: valid, expiresAt: time.Now().Add(i.cacheTTL)}
}

func extractAPIKeyFromHeaders(h http.Header) string {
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

	// Only accept API key in x-everstack-api-key header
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

// NewAPIKeyInterceptorWithSessionDB creates an interceptor with direct DB session validation
// for self-hosted instances.
func NewAPIKeyInterceptorWithSessionDB(allowMissing bool, db *sqlx.DB) *APIKeyInterceptor {
	return &APIKeyInterceptor{
		allowMissing: allowMissing,
		policy:       apilic.FromGlobal(),
		cache:        make(map[string]apiKeyCacheEntry, 1024),
		cacheTTL:     60 * time.Second,
		sessionDB:    db,
	}
}

// validateSessionDB validates a session token directly against the database (self-hosted mode).
// Results are cached to avoid hitting the DB on every request.
func (i *APIKeyInterceptor) validateSessionDB(ctx context.Context, token string) bool {
	// Check session cache first
	if cached, ok := i.sessionCache.Load(token); ok {
		if entry, ok := cached.(apiKeyCacheEntry); ok {
			if time.Now().Before(entry.expiresAt) {
				return entry.valid
			}
			i.sessionCache.Delete(token)
		}
	}

	// Query sessions table directly
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var expiresAt time.Time
	err := i.sessionDB.QueryRowContext(queryCtx,
		`SELECT expires_at FROM sessions WHERE token = $1`, token,
	).Scan(&expiresAt)

	valid := err == nil && !errors.Is(err, sql.ErrNoRows) && time.Now().Before(expiresAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		logger.WithFields(map[string]interface{}{
			"error": err.Error(),
		}).Warn("apikey: self-hosted session DB lookup failed")
	}

	// Cache result
	i.sessionCache.Store(token, apiKeyCacheEntry{
		valid:     valid,
		expiresAt: time.Now().Add(i.cacheTTL),
	})

	return valid
}

// WithAPIKeyValidation is a convenience function that creates an interceptor and wraps a handler
func WithAPIKeyValidation(next http.Handler, allowMissing bool) http.Handler {
	interceptor := NewAPIKeyInterceptor(allowMissing)
	return interceptor.WithAPIKeyValidation(next)
}

// WithAPIKeyValidationAndPolicy creates an interceptor with a custom policy
func WithAPIKeyValidationAndPolicy(next http.Handler, allowMissing bool, policy *apilic.Policy) http.Handler {
	interceptor := NewAPIKeyInterceptor(allowMissing)
	if policy != nil {
		interceptor.policy = policy
	}
	return interceptor.WithAPIKeyValidation(next)
}
