package fcagent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Node names identify hosts across endpoint changes. Only a runner implementing
// the fenced create RPC may receive an explicit Linux CPU placement.
func (b *FCAgentBackend) SelectCreateRunner(ctx context.Context) (string, error) {
	return b.selectRunner(ctx, false)
}

func (b *FCAgentBackend) SelectReviveRunner(ctx context.Context) (string, error) {
	return b.selectRunner(ctx, true)
}

func (b *FCAgentBackend) selectRunner(ctx context.Context, revive bool) (string, error) {
	node, _, err := TryEach(b.lb, ctx, func(ctx context.Context, target string, cli fcpb.FirecrackerAgentClient) (string, bool, error) {
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		info, err := cli.NodeInfo(probe, &fcpb.Empty{})
		if err != nil {
			return "", true, err
		}
		if (revive && !info.GetAssignedRevive()) || !info.GetAssignedCreate() || info.GetNodeName() == "" {
			return "", true, errors.New("runner does not support assigned creates")
		}
		health, err := cli.GetNodeHealth(probe, &fcpb.Empty{})
		if err != nil {
			return "", true, err
		}
		if !health.GetHealthy() || (health.GetVmMax() > 0 && health.GetVmCount() >= health.GetVmMax()) {
			return "", true, errors.New("runner has no available capacity")
		}
		return info.NodeName, false, nil
	})
	return node, err
}

func (b *FCAgentBackend) createAssigned(ctx context.Context, id string, cfg sandbox.InstanceConfig) (*sandbox.Instance, error) {
	cli, target, err := b.assignedClient(ctx, cfg.CreateRunner, false)
	if err != nil {
		return nil, err
	}
	out, err := cli.CreateAssignedSandbox(ctx, &fcpb.CreateAssignedSandboxRequest{Id: id, Config: configToProto(cfg), ExpectedNode: cfg.CreateRunner, AllocationId: cfg.AllocationID})
	if err != nil {
		return nil, fmt.Errorf("%w on %s: %w", sandbox.ErrCreateOutcomeUnknown, cfg.CreateRunner, err)
	}
	if out.GetId() != id || out.GetNodeName() != cfg.CreateRunner {
		return nil, fmt.Errorf("%w: runner returned a different allocation", sandbox.ErrCreateOutcomeUnknown)
	}
	b.setRoute(id, target)
	inst := instanceFromProto(out, cfg)
	inst.AgentTarget = target
	return inst, nil
}

func (b *FCAgentBackend) assignedClient(ctx context.Context, node string, revive bool) (fcpb.FirecrackerAgentClient, string, error) {
	for _, target := range b.discovery.Targets() {
		cli, err := b.discovery.Client(target)
		if err != nil {
			continue
		}
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		info, err := cli.NodeInfo(probe, &fcpb.Empty{})
		cancel()
		if err != nil || info.GetNodeName() != node || !info.GetAssignedCreate() || (revive && !info.GetAssignedRevive()) {
			continue
		}
		return cli, target, nil
	}
	return nil, "", fmt.Errorf("%w: runner %q is unavailable", sandbox.ErrCreateOutcomeUnknown, node)
}

// RemoteSandboxMissing requires the recorded owner and all discovered peers to
// answer definitively. DNS loss, a disconnected owner or an ambiguous error
// leaves the run eligible for a later probe.
func (b *FCAgentBackend) RemoteSandboxMissing(ctx context.Context, id, owner, node string) bool {
	targets := b.discovery.Targets()
	conclusive := owner != "" && slices.Contains(targets, owner)
	var ordered []string
	if conclusive {
		ordered = append(ordered, owner)
	}
	for _, t := range targets {
		if t != owner {
			ordered = append(ordered, t)
		}
	}
	for _, target := range ordered {
		cli, err := b.discovery.Client(target)
		if err != nil {
			conclusive = false
			continue
		}
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		out, err := cli.Status(probe, &fcpb.StatusRequest{Id: id})
		cancel()
		if err == nil {
			if out.GetId() == id {
				b.setRoute(id, target)
			}
			return false
		}
		// An endpoint can be reassigned while its old host is partitioned.
		if target == owner && node != "" {
			identityCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			info, identityErr := cli.NodeInfo(identityCtx, &fcpb.Empty{})
			cancel()
			if identityErr != nil || info.GetNodeName() != node {
				conclusive = false
			}
		}
		s := status.Convert(err)
		if s.Code() != codes.NotFound && !(s.Code() == codes.Unknown && s.Message() == "VM not found for sandbox "+id) {
			conclusive = false
		}
	}
	return conclusive
}
