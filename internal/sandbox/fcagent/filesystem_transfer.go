package fcagent

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
)

func (b *FCAgentBackend) ExportFilesystem(ctx context.Context, id, tenantID, runID string, maxBytes int64, dest io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	cli, _, err := b.routeFor(ctx, id)
	if err != nil {
		return err
	}
	stream, err := cli.ExportFilesystem(ctx, &fcpb.ExportFilesystemRequest{SandboxId: id, TenantId: tenantID, SourceRunId: runID, MaxBytes: maxBytes})
	if err != nil {
		return err
	}
	var total int64
	for {
		chunk, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if len(chunk.Data) == 0 || len(chunk.Data) > 64<<10 {
			return errors.New("invalid filesystem export frame")
		}
		total += int64(len(chunk.Data))
		if total > maxBytes {
			return errors.New("filesystem export exceeds reservation")
		}
		n, err := dest.Write(chunk.Data)
		if err != nil {
			return err
		}
		if n != len(chunk.Data) {
			return io.ErrShortWrite
		}
	}
}

func (b *FCAgentBackend) ImportFilesystem(ctx context.Context, id string, cfg sandbox.InstanceConfig, size int64, sum string, source io.Reader) (*sandbox.Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	b.mu.RLock()
	placements, ok := b.routeUpdater.(sandbox.CheckpointPlacementStore)
	b.mu.RUnlock()
	if !ok {
		return nil, errors.New("durable checkpoint placement is unavailable")
	}
	target, err := placements.CheckpointPlacement(ctx, id, cfg.TenantID, cfg.ProvisioningOperationID, "")
	if err != nil {
		return nil, err
	}
	if target == "" {
		proposed, _, err := b.lb.Pick(ctx)
		if err != nil {
			return nil, err
		}
		target, err = placements.CheckpointPlacement(ctx, id, cfg.TenantID, cfg.ProvisioningOperationID, proposed)
		if err != nil {
			return nil, err
		}
	}
	cli, err := b.discovery.Client(target)
	if err != nil {
		return nil, err
	}
	// Placement is already durable, so cached routing is safe to update now.
	b.setRoute(id, target)
	stream, err := cli.ImportFilesystem(ctx)
	if err != nil {
		return nil, err
	}
	if err = stream.Send(&fcpb.ImportFilesystemChunk{SandboxId: id, Config: configToProto(cfg), SizeBytes: size, Sha256: sum}); err != nil {
		return nil, err
	}
	buf := make([]byte, 64<<10)
	for {
		n, readErr := source.Read(buf)
		if n > 0 {
			if err := stream.Send(&fcpb.ImportFilesystemChunk{Data: buf[:n]}); err != nil {
				return nil, err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	resp, err := stream.CloseAndRecv()
	if err != nil {
		return nil, err
	}
	inst := instanceFromProto(resp, cfg)
	if inst == nil {
		return nil, errors.New("filesystem import returned no instance")
	}
	inst.AgentTarget = target
	return inst, nil
}
