package middleware

import (
	"strings"

	"github.com/everstacklabs/everstack/internal/api/grpc"
	grpc_trace "go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/stats"
)

type GRPCMethod string

func DefaultTracingServer() stats.Handler {
	return TracingServer(grpc.Healthz, grpc.Readiness, grpc.Validation)
}

func TracingServer(methodsToIgnore ...GRPCMethod) stats.Handler {
	return grpc_trace.NewServerHandler(
		grpc_trace.WithFilter(
			func(info *stats.RPCTagInfo) bool {
				for _, ignoredMethod := range methodsToIgnore {
					if strings.HasSuffix(info.FullMethodName, string(ignoredMethod)) {
						return false
					}
				}
				return true
			},
		),
		grpc_trace.WithPropagators(
			propagation.NewCompositeTextMapPropagator(
				propagation.TraceContext{},
				propagation.Baggage{},
			),
		),
	)
}
