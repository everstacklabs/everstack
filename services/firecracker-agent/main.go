// Package main implements the Firecracker Agent — a standalone gRPC service
// that manages Firecracker microVMs on a single host.
//
// This service decouples VM management from the gateway process (Option B),
// allowing the gateway to scale independently from Firecracker capacity.
//
// The agent runs as a DaemonSet on KVM-labeled K8s worker nodes. The gateway
// discovers agent pods via the headless Service and routes sandbox requests
// to the appropriate agent.
//
// Architecture:
//
//	Gateway Pod (any node) → gRPC → Firecracker Agent (KVM node)
//	                                  └── FirecrackerBackend (in-process)
//	                                        └── VM Pool
//	                                              └── MicroVMs
//
// Environment variables:
//
//	FC_LISTEN_ADDR       gRPC listen address (default: :9090)
//	FC_BINARY            Firecracker binary path (default: /usr/bin/firecracker)
//	FC_KERNEL            Kernel image path (default: /var/lib/everstack/vmlinux.bin)
//	FC_ROOTFS_DIR        Rootfs directory (default: /var/lib/everstack/rootfs)
//	FC_WORK_DIR          VM work directory (default: /var/lib/everstack/vms)
//	FC_POOL_MIN_SIZE     Minimum warm VMs (default: 2)
//	FC_POOL_MAX_SIZE     Maximum warm VMs (default: 10)
//	FC_POOL_MAX_TOTAL    Hard cap on total VMs (default: 50)
//	NODE_NAME            K8s node name (set by downward API)
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/firecracker"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"
)

func main() {
	addr := envOr("FC_LISTEN_ADDR", ":9090")
	nodeName := envOr("NODE_NAME", "unknown")

	cfg := firecracker.FirecrackerConfig{
		BinaryPath: envOr("FC_BINARY", "/usr/bin/firecracker"),
		KernelPath: envOr("FC_KERNEL", "/var/lib/everstack/vmlinux.bin"),
		RootfsDir:  envOr("FC_ROOTFS_DIR", "/var/lib/everstack/rootfs"),
		WorkDir:    envOr("FC_WORK_DIR", "/var/lib/everstack/vms"),
		Pool: firecracker.VMPoolConfig{
			MinSize:           envInt("FC_POOL_MIN_SIZE", 2),
			MaxSize:           envInt("FC_POOL_MAX_SIZE", 10),
			MaxTotal:          envInt("FC_POOL_MAX_TOTAL", 50),
			IdleTimeout:       5 * time.Minute,
			WarmupOnStart:     envBool("FC_POOL_WARMUP", false),
			ReplenishInterval: 1 * time.Second,
			ReplenishBatch:    3,
		},
		VM: firecracker.VMDefaults{
			MemoryMB:  512,
			VCPUs:     1,
			TimeoutMs: 30000,
		},
	}

	backend, err := firecracker.New(cfg)
	if err != nil {
		log.Fatalf("failed to initialize firecracker backend: %v", err)
	}

	lis, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("failed to listen on %s: %v", addr, err)
	}

	srv := grpc.NewServer()

	// Register the Firecracker agent gRPC service
	agentServer := NewAgentServer(backend, nodeName)
	RegisterFirecrackerAgentServer(srv, agentServer)

	// Register health check
	healthSrv := health.NewServer()
	healthpb.RegisterHealthServer(srv, healthSrv)
	healthSrv.SetServingStatus("firecracker-agent", healthpb.HealthCheckResponse_SERVING)

	// Register reflection for debugging
	reflection.Register(srv)

	log.Printf("firecracker-agent: listening on %s (node=%s)", addr, nodeName)

	// Graceful shutdown
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigCh
		log.Println("firecracker-agent: shutting down gracefully...")
		healthSrv.SetServingStatus("firecracker-agent", healthpb.HealthCheckResponse_NOT_SERVING)
		srv.GracefulStop()
		cancel()
	}()

	if err := srv.Serve(lis); err != nil {
		log.Fatalf("gRPC server failed: %v", err)
	}

	_ = ctx
	log.Println("firecracker-agent: stopped")
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func envBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

// RegisterFirecrackerAgentServer is a placeholder for the generated gRPC
// registration function. When the proto is compiled, replace this with the
// generated version.
func RegisterFirecrackerAgentServer(s *grpc.Server, srv *AgentServer) {
	// TODO: Replace with generated code from proto/firecracker_agent.proto
	// pb.RegisterFirecrackerAgentServer(s, srv)
	_ = s
	_ = srv
	fmt.Println("firecracker-agent: gRPC service registered (stub — compile proto to enable)")
}
