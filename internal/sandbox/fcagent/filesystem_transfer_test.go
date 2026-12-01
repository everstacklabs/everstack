package fcagent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type recoveryAgent struct {
	fcpb.UnimplementedFirecrackerAgentServer
	frames                 [][]byte
	forkCalls, importCalls int
	importMetadata         *fcpb.ImportFilesystemChunk
	importBytes            []byte
}

func (f *recoveryAgent) ExportFilesystem(_ *fcpb.ExportFilesystemRequest, stream grpc.ServerStreamingServer[fcpb.SnapshotChunk]) error {
	if _, ok := stream.Context().Deadline(); !ok {
		return errors.New("missing transfer deadline")
	}
	for _, data := range f.frames {
		if err := stream.Send(&fcpb.SnapshotChunk{Data: data}); err != nil {
			return err
		}
	}
	return nil
}
func (f *recoveryAgent) ForkFilesystem(ctx context.Context, req *fcpb.ForkFilesystemRequest) (*fcpb.SandboxInstance, error) {
	if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > 5*time.Minute {
		return nil, errors.New("unbounded fork")
	}
	f.forkCalls++
	if f.forkCalls == 1 {
		return nil, status.Error(codes.Unavailable, "response lost after create")
	}
	return &fcpb.SandboxInstance{Id: req.ChildSandboxId, OwnerRunId: req.Config.OwnerRunId}, nil
}
func (f *recoveryAgent) ImportFilesystem(stream grpc.ClientStreamingServer[fcpb.ImportFilesystemChunk, fcpb.SandboxInstance]) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	f.importMetadata = first
	var data bytes.Buffer
	for {
		frame, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if frame.Config != nil || len(frame.Data) > 64<<10 || len(frame.Data) == 0 {
			return errors.New("invalid frame")
		}
		data.Write(frame.Data)
	}
	f.importBytes = data.Bytes()
	f.importCalls++
	if f.importCalls == 1 {
		return status.Error(codes.Unavailable, "response lost after create")
	}
	return stream.SendAndClose(&fcpb.SandboxInstance{Id: first.SandboxId, OwnerRunId: first.Config.OwnerRunId})
}

type testCheckpointPlacement struct {
	mu     sync.Mutex
	target string
	err    error
}

func (p *testCheckpointPlacement) UpdateAgentTarget(context.Context, string, string) error {
	return nil
}
func (p *testCheckpointPlacement) CheckpointPlacement(_ context.Context, _, _, _, proposed string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return "", p.err
	}
	if p.target == "" {
		p.target = proposed
	}
	return p.target, nil
}

func TestFilesystemRemoteRetryPinsHostBeforeRPC(t *testing.T) {
	for _, kind := range []string{"fork", "restore"} {
		t.Run(kind, func(t *testing.T) {
			fake := &recoveryAgent{}
			b := startFakeAgent(t, fake)
			b.lb = NewLoadBalancer(b.discovery)
			placement := &testCheckpointPlacement{}
			b.SetRouteUpdater(placement)
			cfg := sandbox.InstanceConfig{TenantID: "tenant", OwnerRunID: "child-run", ProvisioningOperationID: "operation", NetworkMode: sandbox.NetworkDeny}
			payload := bytes.Repeat([]byte("disk"), 40000)
			call := func() (*sandbox.Instance, error) {
				if kind == "fork" {
					return b.ForkFilesystem(context.Background(), "sbx-test", "parent-run", "child", cfg, false)
				}
				return b.ImportFilesystem(context.Background(), "child", cfg, int64(len(payload)), "sha256", bytes.NewReader(payload))
			}
			if _, err := call(); status.Code(err) != codes.Unavailable {
				t.Fatalf("expected ambiguous response, got %v", err)
			}
			if placement.target != "buf-fakeagent:9090" {
				t.Fatal("RPC preceded durable placement")
			}
			// Simulate a gateway restart, a deleted source and changed discovery.
			b.mu.Lock()
			b.routes = map[string]string{}
			b.mu.Unlock()
			b.discovery.mu.Lock()
			b.discovery.targets = nil
			b.discovery.mu.Unlock()
			inst, err := call()
			if err != nil || inst == nil || inst.AgentTarget != placement.target {
				t.Fatalf("retry moved or lost child: %+v %v", inst, err)
			}
			if kind == "restore" && (!bytes.Equal(fake.importBytes, payload) || fake.importMetadata.Config.OwnerRunId != "child-run") {
				t.Fatal("stream or identity changed")
			}
		})
	}
}

func TestFilesystemRemotePlacementFailurePreventsRPC(t *testing.T) {
	fake := &recoveryAgent{}
	b := startFakeAgent(t, fake)
	b.SetRouteUpdater(&testCheckpointPlacement{err: errors.New("database unavailable")})
	cfg := sandbox.InstanceConfig{TenantID: "tenant", OwnerRunID: "run", ProvisioningOperationID: "op"}
	if _, err := b.ForkFilesystem(context.Background(), "sbx-test", "parent-run", "child", cfg, false); err == nil {
		t.Fatal("fork ignored placement failure")
	}
	if _, err := b.ImportFilesystem(context.Background(), "child", cfg, 1, "sum", bytes.NewBufferString("x")); err == nil {
		t.Fatal("restore ignored placement failure")
	}
	if fake.forkCalls != 0 || fake.importCalls != 0 {
		t.Fatal("created without durable placement")
	}
}

func TestFilesystemRemoteExportRejectsFramesAndReservationOverflow(t *testing.T) {
	for _, frames := range [][][]byte{{nil}, {make([]byte, (64<<10)+1)}, {[]byte("over budget")}} {
		b := startFakeAgent(t, &recoveryAgent{frames: frames})
		var out bytes.Buffer
		if err := b.ExportFilesystem(context.Background(), "sbx-test", "tenant", "run", 3, &out); err == nil {
			t.Fatal("accepted invalid export")
		}
		if out.Len() != 0 {
			t.Fatal("wrote unreserved bytes")
		}
	}
}
