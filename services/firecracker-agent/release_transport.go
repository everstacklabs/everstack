package main

import (
	"context"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

// These two RPCs carry secrets. A bearer token on a plaintext connection
// can authorize legacy operations, but never a release transport.
func verifiedReleasePeer(ctx context.Context) bool {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return false
	}
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	return ok && info.State.HandshakeComplete && len(info.State.VerifiedChains) > 0
}

func runnerReleaseTarget(t *fcpb.ReleaseTarget) sandbox.ReleaseTarget {
	return sandbox.ReleaseTarget{SandboxID: t.GetSandboxId(), TenantID: t.GetTenantId(), OwnerRunID: t.GetOwnerRunId(), ReleaseID: t.GetReleaseId()}
}

func (s *AgentServer) InstallReleaseEnvironment(ctx context.Context, req *fcpb.InstallReleaseEnvironmentRequest) (*fcpb.Empty, error) {
	if !verifiedReleasePeer(ctx) {
		return nil, status.Error(codes.PermissionDenied, "release transport requires mutual TLS")
	}
	if err := s.backend.InstallReleaseEnvironment(ctx, runnerReleaseTarget(req.GetTarget()), req.GetEnvironment()); err != nil {
		return nil, status.Error(codes.FailedPrecondition, "release environment unavailable")
	}
	return &fcpb.Empty{}, nil
}

func (s *AgentServer) ReleaseLink(stream fcpb.FirecrackerAgent_ReleaseLinkServer) error {
	ctx := stream.Context()
	if !verifiedReleasePeer(ctx) {
		return status.Error(codes.PermissionDenied, "release transport requires mutual TLS")
	}
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	init := first.GetRelease()
	target := runnerReleaseTarget(init.GetTarget())
	conn, err := s.backend.DialReleaseLink(ctx, target, init.GetGuestConfig())
	if err != nil {
		return status.Error(codes.FailedPrecondition, "release link unavailable")
	}
	return relayForwardStream(stream, conn, target.SandboxID, 0)
}
