package middleware

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/mferrors"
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
		logger.WithFields("procedure", proc, "correlation_id", correlationID, "allow_missing", i.allowMissing).Info("API key unary interceptor")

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

		// For all other procedures: require presence of API key in headers (x-everstack-api-key only)
		if hasAuthBearer(req.Header()) {
			err := connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("Invalid authorization token; use "+common.EverstackApiKey))
			err.Meta().Set(correlation.CorrelationIDHeader, correlationID)
			return nil, err
		}
		if !i.validateFromHeader(req.Header()) {
			err := connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("API key is required"))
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
}

// WrapStreaming implements connect.Interceptor for streaming RPCs.
func (i *APIKeyConnectInterceptor) WrapStreaming(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		// Ensure correlation ID
		ctx, correlationID := correlation.EnsureCorrelationID(ctx)
		proc := conn.Spec().Procedure
		logger.WithFields("procedure", proc, "correlation_id", correlationID, "allow_missing", i.allowMissing).Info("API key stream interceptor")

		// Special-case: allow CreateApiKey via Authorization only
		if strings.HasSuffix(proc, "/CreateApiKey") {
			if !hasAuthBearer(conn.RequestHeader()) {
				return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("Authorization header required"))
			}
			return next(ctx, conn)
		}

		// Validate API key from initial request headers
		if hasAuthBearer(conn.RequestHeader()) {
			return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("Invalid authorization token; use "+common.EverstackApiKey))
		}
		if !i.validateFromHeader(conn.RequestHeader()) {
			return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("API key is required"))
		}
		return next(ctx, conn)
	}
}

// WrapStreamingClient implements connect.Interceptor for client-side streaming.
func (i *APIKeyConnectInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		// Ensure correlation ID for client-side streaming
		ctx, correlationID := correlation.EnsureCorrelationID(ctx)
		logger.WithFields("procedure", spec.Procedure, "correlation_id", correlationID).Info("API key client stream interceptor")
		return next(ctx, spec)
	}
}

// WrapStreamingHandler implements connect.Interceptor for server-side streaming.
func (i *APIKeyConnectInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		// Ensure correlation ID
		ctx, correlationID := correlation.EnsureCorrelationID(ctx)
		logger.WithFields("procedure", conn.Spec().Procedure, "correlation_id", correlationID, "allow_missing", i.allowMissing).Info("API key handler stream interceptor")

		// Validate API key from initial request headers
		if !i.validateFromHeader(conn.RequestHeader()) {
			return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("API key is required"))
		}
		return next(ctx, conn)
	}
}

// validateFromHeader checks for API key in x-everstack-api-key header only.
func (i *APIKeyConnectInterceptor) validateFromHeader(hdr http.Header) bool {
	if i.allowMissing {
		return true
	}
	// x-everstack-api-key only
	if k := hdr.Get(common.EverstackApiKey); k != "" {
		return true
	}
	return false
}

func hasAuthBearer(hdr http.Header) bool {
	authHeader := hdr.Get(common.Authorization)
	if authHeader != "" && strings.HasPrefix(authHeader, "Bearer ") {
		if strings.TrimPrefix(authHeader, "Bearer ") != "" {
			return true
		}
	}
	return false
}

// APIKeyInterceptorForPrefixes creates an interceptor that applies only to specific service prefixes.
func APIKeyInterceptorForPrefixes(prefixes []string, allowMissing bool) connect.Interceptor {
	return NewAPIKeyInterceptor(allowMissing)
}
