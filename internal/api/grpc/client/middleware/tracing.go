package middleware

import (
	"strings"

	"github.com/everstacklabs/everstack/internal/api/grpc"
	grpc_trace "go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/stats"
)

type GRPCMethod string

func DefaultTracingClient() stats.Handler {
	return TracingClient(grpc.Healthz, grpc.Readiness, grpc.Validation)
}

func TracingClient(ignoredMethods ...GRPCMethod) stats.Handler {
	return grpc_trace.NewClientHandler(
		grpc_trace.WithFilter(
			func(info *stats.RPCTagInfo) bool {
				for _, ignoredMethod := range ignoredMethods {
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
