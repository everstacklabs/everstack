package api

import (
	gatewayv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	healthv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/health/v1"
	"google.golang.org/grpc"
)

// RegisterServices registers all gRPC services
func RegisterServices(s *grpc.Server, healthService healthv1.HealthServiceServer, gatewayService gatewayv1.GatewayServiceServer) {
	healthv1.RegisterHealthServiceServer(s, healthService)
	gatewayv1.RegisterGatewayServiceServer(s, gatewayService)
}

// Available methods for HealthService:
// - Health
// - GetSystemInfo
