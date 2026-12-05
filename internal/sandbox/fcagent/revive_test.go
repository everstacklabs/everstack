package fcagent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type wakeRunner struct {
	qualificationRunner
	supported bool
	archive   []byte
	ready     atomic.Int64
}

func (s *wakeRunner) NodeInfo(ctx context.Context, req *fcpb.Empty) (*fcpb.NodeInfoResponse, error) {
	info, err := s.qualificationRunner.NodeInfo(ctx, req)
	if err == nil {
		info.AssignedRevive = s.supported
	}
	return info, err
}
func (s *wakeRunner) CheckAssignedRevive(_ context.Context, req *fcpb.CreateAssignedSandboxRequest) (*fcpb.ReviveResult, error) {
	if req.AllocationId != "wake-id" || req.ExpectedNode != s.node {
		return nil, status.Error(codes.FailedPrecondition, "assignment mismatch")
	}
	result := &fcpb.ReviveResult{ProbeToken: "permit", ReadyUnixNano: s.ready.Load()}
	if result.ReadyUnixNano > 0 {
		result.Instance = &fcpb.SandboxInstance{Id: req.Id, NodeName: s.node, ContainerId: "fc-vm"}
		result.CpuLimit = 2
		result.MemoryMb = 2048
	}
	return result, nil
}

func (s *wakeRunner) ReviveAssignedSandbox(stream grpc.ClientStreamingServer[fcpb.ReviveChunk, fcpb.ReviveResult]) error {
	s.calls.Add(1)
	header, err := stream.Recv()
	if err != nil {
		return err
	}
	if header.Assignment.GetExpectedNode() != s.node || header.Assignment.GetAllocationId() != "wake-id" || header.ProbeToken != "permit" {
		return status.Error(codes.FailedPrecondition, "assignment mismatch")
	}
	var archive []byte
	for {
		frame, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		archive = append(archive, frame.Data...)
	}
	if !bytes.Equal(s.archive, archive) {
		return status.Error(codes.DataLoss, "archive changed in transit")
	}
	s.ready.Store(time.Now().UnixNano())
	return status.Error(codes.Unavailable, "response lost after restore")
}

func TestTwoRunnerReviveRecoversLostWorkspaceReply(t *testing.T) {
	ctx := context.Background()
	legacy := &wakeRunner{qualificationRunner: qualificationRunner{node: "old"}}
	owner := &wakeRunner{qualificationRunner: qualificationRunner{node: "new"}, supported: true, archive: bytes.Repeat([]byte("saved workspace"), 100000)}
	b, peer := startFakeAgent(t, legacy), startFakeAgent(t, owner)
	first := b.discovery.Targets()[0]
	const target = "eligible:9090"
	b.discovery.targets = append(b.discovery.targets, target)
	b.discovery.conns[target] = peer.discovery.conns[first]
	b.lb = NewLoadBalancer(b.discovery)
	node, err := b.SelectReviveRunner(ctx)
	if err != nil || node != "new" {
		t.Fatalf("placement %q %v", node, err)
	}
	cfg := sandbox.InstanceConfig{TenantID: "t", SessionID: "s", CreateRunner: node, AllocationID: "wake-id"}
	path := filepath.Join(t.TempDir(), "archive")
	if err := os.WriteFile(path, owner.archive, 0600); err != nil {
		t.Fatal(err)
	}
	inst, token, err := b.CheckAssignedRevive(ctx, "sbx", cfg)
	if err != nil || inst != nil || token == "" {
		t.Fatalf("preflight %+v %v", inst, err)
	}
	if _, err := b.ReviveAssigned(ctx, "sbx", cfg, token, path); status.Code(err) != codes.Unavailable || owner.ready.Load() == 0 {
		t.Fatalf("lost reply: %v", err)
	}
	owner.offline.Store(true)
	if _, _, err := b.CheckAssignedRevive(ctx, "sbx", cfg); !errors.Is(err, sandbox.ErrCreateOutcomeUnknown) {
		t.Fatalf("offline owner: %v", err)
	}
	owner.offline.Store(false)
	inst, _, err = b.CheckAssignedRevive(ctx, "sbx", cfg)
	if err != nil || inst == nil || inst.AgentTarget != target || inst.Config.MemoryMB != 2048 || inst.BillingStartedAt.UnixNano() != owner.ready.Load() || legacy.calls.Load() != 0 || owner.calls.Load() != 1 {
		t.Fatalf("recovered wake: %+v %v", inst, err)
	}
}
