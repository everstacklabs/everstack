package fcagent

import (
	"context"
	"net"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
)

var _ sandbox.ReleaseTransport = (*FCAgentBackend)(nil)

func (b *FCAgentBackend) ReleaseTransportEnabled() bool {
	tls := b.cfg.TLS
	return tls.ClientCert != "" && tls.ClientKey != "" && tls.ServerCA != ""
}

func releaseTarget(t sandbox.ReleaseTarget) *fcpb.ReleaseTarget {
	return &fcpb.ReleaseTarget{SandboxId: t.SandboxID, TenantId: t.TenantID, OwnerRunId: t.OwnerRunID, ReleaseId: t.ReleaseID}
}

func (b *FCAgentBackend) InstallReleaseEnvironment(ctx context.Context, t sandbox.ReleaseTarget, env []byte) error {
	if !b.ReleaseTransportEnabled() || !t.Valid() || len(env) > toolbox.MaxEnvironmentFile {
		return sandbox.ErrReleaseTarget
	}
	_, err := withRoute(b, ctx, t.SandboxID, func(cli fcpb.FirecrackerAgentClient) (*fcpb.Empty, error) {
		return cli.InstallReleaseEnvironment(ctx, &fcpb.InstallReleaseEnvironmentRequest{Target: releaseTarget(t), Environment: env})
	})
	if err != nil {
		return sandbox.ErrReleaseTarget
	}
	return nil
}

func (b *FCAgentBackend) DialReleaseLink(ctx context.Context, t sandbox.ReleaseTarget, config []byte) (net.Conn, error) {
	if !b.ReleaseTransportEnabled() || !t.Valid() || len(config) == 0 || len(config) > toolbox.MaxLinkConfig {
		return nil, sandbox.ErrReleaseTarget
	}
	return b.dialForwardStream(ctx, t.SandboxID, t.SandboxID+"/release", func(attempt context.Context, cli fcpb.FirecrackerAgentClient) (fcpb.FirecrackerAgent_ReleaseLinkClient, error) {
		stream, err := cli.ReleaseLink(attempt)
		if err != nil {
			return nil, err
		}
		if err = stream.Send(&fcpb.PortForwardClientMessage{Msg: &fcpb.PortForwardClientMessage_Release{Release: &fcpb.ReleaseLinkInit{Target: releaseTarget(t), GuestConfig: config}}}); err != nil {
			return nil, err
		}
		first, err := stream.Recv()
		if err != nil {
			return nil, err
		}
		if first.GetReady() == nil {
			return nil, sandbox.ErrReleaseTarget
		}
		return stream, nil
	})
}
