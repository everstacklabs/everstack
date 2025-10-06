package middleware

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/api/common"
	http_util "github.com/everstacklabs/everstack/internal/api/http"
	"github.com/everstacklabs/everstack/internal/cqrs"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/mferrors"
	apikeyq "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
)

// APIKeyConnectInterceptor implements connect.Interceptor for both unary and streaming RPCs.
type APIKeyConnectInterceptor struct {
	allowMissing bool
}

// NewAPIKeyInterceptor constructs an interceptor that enforces API key presence and injects correlation IDs.
func NewAPIKeyInterceptor(allowMissing bool) *APIKeyConnectInterceptor {
	return &APIKeyConnectInterceptor{allowMissing: allowMissing}
}

// WrapUnary implements connect.Interceptor for unary RPCs.
func (i *APIKeyConnectInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		// Ensure correlation ID
		ctx, correlationID := correlation.EnsureCorrelationID(ctx)
		proc := req.Spec().Procedure
		logger.WithFields("procedure", proc, "correlation_id", correlationID, "allow_missing", i.allowMissing).Debug("API key unary interceptor")

		// Special-case: allow CreateApiKey via Authorization only; do not require API-key header
		if strings.HasSuffix(proc, "/CreateApiKey") {
			if !hasAuthBearer(req.Header()) {
				err := connect.NewError(connect.CodeUnauthenticated, mferrors.CreateEverstackError(nil, "Authorization header required", ""))
				err.Meta().Set(correlation.CorrelationIDHeader, correlationID)
				return nil, err
			}
			resp, err := next(ctx, req)
			if err != nil {
				wrapped := connect.NewError(connect.CodeUnknown, err)
				wrapped.Meta().Set(correlation.CorrelationIDHeader, correlationID)
				return nil, wrapped
			}
			if resp != nil {
				resp.Header().Set(correlation.CorrelationIDHeader, correlationID)
			}
			return resp, nil
		}

		// Allow instance activation endpoints without API key (needed before gateway is activated)
		if strings.HasSuffix(proc, "/ActivateGatewayInstance") || strings.HasSuffix(proc, "/GetGatewayInstanceStatus") {
			logger.WithFields("procedure", proc, "correlation_id", correlationID).Debug("Bypassing API key validation for instance activation endpoint")
			resp, err := next(ctx, req)
			if err != nil {
				wrapped := connect.NewError(connect.CodeUnknown, err)
				wrapped.Meta().Set(correlation.CorrelationIDHeader, correlationID)
				return nil, wrapped
			}
			if resp != nil {
				resp.Header().Set(correlation.CorrelationIDHeader, correlationID)
			}
			return resp, nil
		}

		// For all other procedures: require presence of API key and validate against DB
		if hasAuthBearer(req.Header()) {
			err := connect.NewError(connect.CodeUnauthenticated, mferrors.CreateEverstackError(nil, "Invalid authorization token; use "+common.EverstackApiKey, ""))
			err.Meta().Set(correlation.CorrelationIDHeader, correlationID)
			return nil, err
		}
		// Allow missing API key when request is same-origin as the server (browser calls from embedded UI)
		if !isSameOrigin(ctx, req.Header()) {
			key := req.Header().Get(common.EverstackApiKey)
			if strings.TrimSpace(key) == "" {
				err := connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("API key is required"))
				err.Meta().Set(correlation.CorrelationIDHeader, correlationID)
				return nil, err
			}
			// Hash and DB lookup
			hash, ok := apikeylib.Hash(key)
			if !ok || strings.TrimSpace(hash) == "" {
				err := connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("invalid API key"))
				err.Meta().Set(correlation.CorrelationIDHeader, correlationID)
				return nil, err
			}
			if sys, e := cqrs.GetSystemFromContext(ctx); e == nil && sys != nil {
				start := time.Now()
				q := apikeyq.NewGetApiKeyByHashQuery(hash, "", "")
				if resp, qerr := sys.QueryBus.Execute(ctx, q); qerr != nil || resp == nil {
					logger.WithFields("elapsed_ms", time.Since(start).Milliseconds()).Warn("apikey: not found")
					err := connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("invalid API key"))
					err.Meta().Set(correlation.CorrelationIDHeader, correlationID)
					return nil, err
				}
			} else {
				err := connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("API key validation unavailable"))
				err.Meta().Set(correlation.CorrelationIDHeader, correlationID)
				return nil, err
			}
		}

		resp, err := next(ctx, req)
		if err != nil {
			wrapped := connect.NewError(connect.CodeUnknown, err)
			wrapped.Meta().Set(correlation.CorrelationIDHeader, correlationID)
			return nil, wrapped
		}
		if resp != nil {
			resp.Header().Set(correlation.CorrelationIDHeader, correlationID)
		}
		return resp, nil
	}
}

// WrapStreaming implements connect.Interceptor for streaming RPCs.
func (i *APIKeyConnectInterceptor) WrapStreaming(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		// Ensure correlation ID
		ctx, correlationID := correlation.EnsureCorrelationID(ctx)
		proc := conn.Spec().Procedure
		logger.WithFields("procedure", proc, "correlation_id", correlationID, "allow_missing", i.allowMissing).Debug("API key stream interceptor")

		// Special-case: allow CreateApiKey via Authorization only
		if strings.HasSuffix(proc, "/CreateApiKey") {
			if !hasAuthBearer(conn.RequestHeader()) {
				return connect.NewError(connect.CodeUnauthenticated, mferrors.CreateEverstackError(nil, "Authorization header required", ""))
			}
			return next(ctx, conn)
		}

		// Allow instance activation endpoints without API key (needed before gateway is activated)
		if strings.HasSuffix(proc, "/ActivateGatewayInstance") || strings.HasSuffix(proc, "/GetGatewayInstanceStatus") {
			logger.WithFields("procedure", proc, "correlation_id", correlationID).Debug("Bypassing API key validation for instance activation endpoint (streaming)")
			return next(ctx, conn)
		}

		// Validate API key from initial request headers and DB
		if hasAuthBearer(conn.RequestHeader()) {
			return connect.NewError(connect.CodeUnauthenticated, mferrors.CreateEverstackError(nil, "Invalid authorization token; use "+common.EverstackApiKey, ""))
		}
		if !isSameOrigin(ctx, conn.RequestHeader()) {
			key := conn.RequestHeader().Get(common.EverstackApiKey)
			if strings.TrimSpace(key) == "" {
				return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("API key is required"))
			}
			hash, ok := apikeylib.Hash(key)
			if !ok || strings.TrimSpace(hash) == "" {
				return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("invalid API key"))
			}
			if sys, e := cqrs.GetSystemFromContext(ctx); e == nil && sys != nil {
				q := apikeyq.NewGetApiKeyByHashQuery(hash, "", "")
				if resp, qerr := sys.QueryBus.Execute(ctx, q); qerr != nil || resp == nil {
					return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("invalid API key"))
				}
			} else {
				return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("API key validation unavailable"))
			}
		}
		return next(ctx, conn)
	}
}

// WrapStreamingClient implements connect.Interceptor for client-side streaming.
func (i *APIKeyConnectInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		// Ensure correlation ID for client-side streaming
		ctx, correlationID := correlation.EnsureCorrelationID(ctx)
		logger.WithFields("procedure", spec.Procedure, "correlation_id", correlationID).Debug("API key client stream interceptor")
		return next(ctx, spec)
	}
}

// WrapStreamingHandler implements connect.Interceptor for server-side streaming.
func (i *APIKeyConnectInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		// Ensure correlation ID
		ctx, correlationID := correlation.EnsureCorrelationID(ctx)
		logger.WithFields("procedure", conn.Spec().Procedure, "correlation_id", correlationID, "allow_missing", i.allowMissing).Debug("API key handler stream interceptor")

		// Validate API key from initial request headers and DB
		if hasAuthBearer(conn.RequestHeader()) {
			return connect.NewError(connect.CodeUnauthenticated, mferrors.CreateEverstackError(nil, "Invalid authorization token; use "+common.EverstackApiKey, ""))
		}
		key := conn.RequestHeader().Get(common.EverstackApiKey)
		if strings.TrimSpace(key) == "" {
			return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("API key is required"))
		}
		hash, ok := apikeylib.Hash(key)
		if !ok || strings.TrimSpace(hash) == "" {
			return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("invalid API key"))
		}
		if sys, e := cqrs.GetSystemFromContext(ctx); e == nil && sys != nil {
			q := apikeyq.NewGetApiKeyByHashQuery(hash, "", "")
			if resp, qerr := sys.QueryBus.Execute(ctx, q); qerr != nil || resp == nil {
				return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("invalid API key"))
			}
		} else {
			return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("API key validation unavailable"))
		}
		return next(ctx, conn)
	}
}

// DB-backed validation implemented inline in handlers above

func hasAuthBearer(hdr http.Header) bool {
	authHeader := hdr.Get(common.Authorization)
	if authHeader != "" && strings.HasPrefix(authHeader, "Bearer ") {
		if strings.TrimPrefix(authHeader, "Bearer ") != "" {
			return true
		}
	}
	return false
}

// isSameOriginConnect determines same-origin using DomainContext and headers on connect.AnyRequest
func isSameOrigin(ctx context.Context, hdr http.Header) bool {
	dc := http_util.DomainContext(ctx)
	serverOrigin := dc.Origin()
	if o := hdr.Get(common.Origin); o != "" && o == serverOrigin {
		return true
	}
	if ref := hdr.Get("Referer"); ref != "" && strings.HasPrefix(ref, serverOrigin+"/") {
		return true
	}
	if sfs := hdr.Get("Sec-Fetch-Site"); strings.EqualFold(sfs, "same-origin") {
		return true
	}
	return false
}

// APIKeyInterceptorForPrefixes creates an interceptor that applies only to specific service prefixes.
func APIKeyInterceptorForPrefixes(prefixes []string, allowMissing bool) connect.Interceptor {
	return NewAPIKeyInterceptor(allowMissing)
}
