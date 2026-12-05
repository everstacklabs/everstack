package fcagent

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type qualificationRunner struct {
	fcpb.UnimplementedFirecrackerAgentServer
	node                     string
	full, offline, allocated atomic.Bool
	calls                    atomic.Int32
}

func (s *qualificationRunner) NodeInfo(context.Context, *fcpb.Empty) (*fcpb.NodeInfoResponse, error) {
	if s.offline.Load() {
		return nil, status.Error(codes.Unavailable, "offline")
	}
	return &fcpb.NodeInfoResponse{NodeName: s.node, AssignedCreate: true}, nil
}
func (s *qualificationRunner) GetNodeHealth(context.Context, *fcpb.Empty) (*fcpb.NodeHealth, error) {
	return &fcpb.NodeHealth{Healthy: !s.full.Load(), VmMax: 4}, nil
}
func (s *qualificationRunner) CreateAssignedSandbox(_ context.Context, r *fcpb.CreateAssignedSandboxRequest) (*fcpb.SandboxInstance, error) {
	if r.ExpectedNode != s.node || r.AllocationId != "a" {
		return nil, status.Error(codes.FailedPrecondition, "wrong assignment")
	}
	s.calls.Add(1)
	if !s.allocated.Swap(true) {
		return nil, status.Error(codes.Unavailable, "response lost after VM boot")
	}
	return &fcpb.SandboxInstance{Id: r.Id, NodeName: s.node, ContainerId: "fc-vm"}, nil
}
func (s *qualificationRunner) Status(_ context.Context, r *fcpb.StatusRequest) (*fcpb.SandboxInstance, error) {
	if s.offline.Load() {
		return nil, status.Error(codes.Unavailable, "VM not found in local route cache")
	}
	if s.allocated.Load() {
		return &fcpb.SandboxInstance{Id: r.Id}, nil
	}
	return nil, status.Error(codes.NotFound, "VM missing")
}

func TestTwoRunnerPlacementAndReconnect(t *testing.T) {
	ctx := context.Background()
	a, b := &qualificationRunner{node: "a"}, &qualificationRunner{node: "b"}
	a.full.Store(true)
	left, right := startFakeAgent(t, a), startFakeAgent(t, b)
	first := left.discovery.Targets()[0]
	const second = "runner-b:9090"
	left.discovery.targets = append(left.discovery.targets, second)
	left.discovery.conns[second] = right.discovery.conns[first]
	left.lb = NewLoadBalancer(left.discovery)
	node, err := left.SelectCreateRunner(ctx)
	if err != nil || node != "b" {
		t.Fatalf("placement on full/available nodes: %s %v", node, err)
	}
	cfg := sandbox.InstanceConfig{TenantID: "t", SessionID: "s", CreateRunner: node, AllocationID: "a"}
	if _, err := left.Create(ctx, "sbx", cfg); !errors.Is(err, sandbox.ErrCreateOutcomeUnknown) {
		t.Fatalf("lost response: %v", err)
	}
	a.full.Store(false)
	b.offline.Store(true)
	if _, err := left.Create(ctx, "sbx", cfg); !errors.Is(err, sandbox.ErrCreateOutcomeUnknown) {
		t.Fatalf("lost owner: %v", err)
	}
	if left.RemoteSandboxMissing(ctx, "sbx", second, "b") || left.RemoteSandboxMissing(ctx, "sbx", first, "a") {
		t.Fatal("mixed not-found and transport evidence closed the VM")
	}
	b.offline.Store(false)
	got, err := left.Create(ctx, "sbx", cfg)
	if err != nil || got.AgentTarget != second || a.calls.Load() != 0 || b.calls.Load() != 2 {
		t.Fatalf("reconnect: %v %v, calls %d/%d", got, err, a.calls.Load(), b.calls.Load())
	}
	if left.RemoteSandboxMissing(ctx, "sbx", first, "a") {
		t.Fatal("stale route hid live VM")
	}
	b.allocated.Store(false)
	if !left.RemoteSandboxMissing(ctx, "sbx", second, "b") || left.RemoteSandboxMissing(ctx, "sbx", "retired:9090", "b") || left.RemoteSandboxMissing(ctx, "sbx", second, "old-b") {
		t.Fatal("incorrect owner evidence for missing VM")
	}
}
