package fcagent

import (
	"context"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
)

func (b *FCAgentBackend) ForkFilesystem(ctx context.Context, sourceID, sourceRunID, id string, cfg sandbox.InstanceConfig, requireReflink bool) (*sandbox.Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	b.mu.RLock()
	placements, ok := b.routeUpdater.(sandbox.CheckpointPlacementStore)
	b.mu.RUnlock()
	if !ok {
		return nil, errors.New("durable fork placement is unavailable")
	}
	target, err := placements.CheckpointPlacement(ctx, id, cfg.TenantID, cfg.ProvisioningOperationID, "")
	if err != nil {
		return nil, err
	}
	if target == "" {
		_, sourceTarget, err := b.routeFor(ctx, sourceID)
		if err != nil {
			return nil, err
		}
		target, err = placements.CheckpointPlacement(ctx, id, cfg.TenantID, cfg.ProvisioningOperationID, sourceTarget)
		if err != nil {
			return nil, err
		}
	}
	cli, err := b.discovery.Client(target)
	if err != nil {
		return nil, err
	}
	b.setRoute(id, target)
	resp, err := cli.ForkFilesystem(ctx, &fcpb.ForkFilesystemRequest{SourceSandboxId: sourceID, SourceRunId: sourceRunID, ChildSandboxId: id, Config: configToProto(cfg), RequireReflink: requireReflink})
	if err != nil {
		return nil, err
	}
	b.setRoute(id, target)
	inst := instanceFromProto(resp, cfg)
	inst.AgentTarget = target
	return inst, nil
}
