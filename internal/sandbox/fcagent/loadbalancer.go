package fcagent

import (
	"context"
	"errors"
	"sync/atomic"

	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
)

// LoadBalancer picks an agent target for new sandbox creation.
// The default strategy is round-robin across the discovered targets.
type LoadBalancer struct {
	disc *Discovery
	idx  uint64
}

// NewLoadBalancer creates a round-robin selector over the discovery's targets.
func NewLoadBalancer(d *Discovery) *LoadBalancer {
	return &LoadBalancer{disc: d}
}

// Pick returns the target and connected client for the next selected agent.
func (lb *LoadBalancer) Pick(ctx context.Context) (string, fcpb.FirecrackerAgentClient, error) {
	targets := lb.disc.Targets()
	if len(targets) == 0 {
		return "", nil, errors.New("fcagent: no agents available")
	}
	n := atomic.AddUint64(&lb.idx, 1) - 1
	target := targets[int(n%uint64(len(targets)))]
	cli, err := lb.disc.Client(target)
	if err != nil {
		return target, nil, err
	}
	return target, cli, nil
}
