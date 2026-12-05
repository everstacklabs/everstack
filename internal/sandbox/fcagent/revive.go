package fcagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
)

func reviveAssignment(id string, cfg sandbox.InstanceConfig) *fcpb.CreateAssignedSandboxRequest {
	return &fcpb.CreateAssignedSandboxRequest{Id: id, Config: configToProto(cfg), ExpectedNode: cfg.CreateRunner, AllocationId: cfg.AllocationID}
}

func (b *FCAgentBackend) reviveInstance(id, target string, cfg sandbox.InstanceConfig, result *fcpb.ReviveResult) (*sandbox.Instance, error) {
	out := result.GetInstance()
	if out.GetId() != id || out.GetNodeName() != cfg.CreateRunner {
		return nil, errors.New("runner returned a different revive assignment")
	}
	cfg.CPULimit, cfg.MemoryMB = result.CpuLimit, result.MemoryMb
	inst := instanceFromProto(out, cfg)
	inst.AgentTarget = target
	if result.GetReadyUnixNano() > 0 {
		inst.BillingStartedAt = time.Unix(0, result.ReadyUnixNano).UTC()
		b.setRoute(id, target)
	}
	return inst, nil
}

func (b *FCAgentBackend) CheckAssignedRevive(ctx context.Context, id string, cfg sandbox.InstanceConfig) (*sandbox.Instance, string, error) {
	cli, target, err := b.assignedClient(ctx, cfg.CreateRunner, true)
	if err != nil {
		return nil, "", err
	}
	result, err := cli.CheckAssignedRevive(ctx, reviveAssignment(id, cfg))
	if err != nil {
		return nil, "", err
	}
	if result.GetProbeToken() == "" {
		return nil, "", errors.New("runner returned no revive probe token")
	}
	if result.Instance == nil {
		return nil, result.ProbeToken, nil
	}
	inst, err := b.reviveInstance(id, target, cfg, result)
	return inst, result.ProbeToken, err
}

func (b *FCAgentBackend) ReviveAssigned(ctx context.Context, id string, cfg sandbox.InstanceConfig, token, archive string) (*sandbox.Instance, error) {
	cli, target, err := b.assignedClient(ctx, cfg.CreateRunner, true)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := cli.ReviveAssignedSandbox(ctx)
	if err != nil {
		return nil, err
	}
	header := &fcpb.ReviveChunk{Assignment: reviveAssignment(id, cfg), ProbeToken: token}
	var f *os.File
	if archive != "" {
		f, err = os.Open(archive)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if info.Size() <= 0 || info.Size() > snapshotMaxBytes {
			return nil, fmt.Errorf("invalid workspace archive size %d", info.Size())
		}
		header.ArchiveSize = info.Size()
	}
	if err := stream.Send(header); err != nil {
		return nil, err
	}
	if f != nil {
		buf := make([]byte, snapshotChunkBytes)
		var sent int64
		for {
			n, readErr := f.Read(buf)
			if n > 0 {
				sent += int64(n)
				if sent > header.ArchiveSize {
					return nil, errors.New("workspace grew during revive")
				}
				if err := stream.Send(&fcpb.ReviveChunk{Data: append([]byte(nil), buf[:n]...)}); err != nil {
					return nil, err
				}
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			if readErr != nil {
				return nil, readErr
			}
		}
		if sent != header.ArchiveSize {
			return nil, errors.New("workspace truncated during revive")
		}
	}
	result, err := stream.CloseAndRecv()
	if err != nil {
		return nil, err
	}
	if result.GetReadyUnixNano() <= 0 {
		return nil, errors.New("runner has not confirmed workspace readiness")
	}
	return b.reviveInstance(id, target, cfg, result)
}
