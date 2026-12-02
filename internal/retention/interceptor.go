package retention

import (
	"context"
	"net/http"

	"connectrpc.com/connect"
)

// Interceptor runs after authentication because Connect authenticates some
// callers later than the HTTP router (notably API keys and CLI sessions).
type Interceptor struct{}

func (Interceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		enabled := Enabled(ctx)
		if enabled && !AllowedPath(http.MethodPost, req.Spec().Procedure) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, ErrContentPersistence)
		}
		return next(WithPolicy(ctx, enabled), req)
	}
}

func (Interceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		enabled := Enabled(ctx)
		if enabled && !AllowedPath(http.MethodPost, conn.Spec().Procedure) {
			return connect.NewError(connect.CodeFailedPrecondition, ErrContentPersistence)
		}
		return next(WithPolicy(ctx, enabled), conn)
	}
}

func (Interceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}
