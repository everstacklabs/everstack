package main

import (
	"context"
	"io"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type testWakeUpload struct {
	grpc.ClientStreamingServer[fcpb.ReviveChunk, fcpb.ReviveResult]
	frames []*fcpb.ReviveChunk
}

func (s *testWakeUpload) Context() context.Context { return context.Background() }
func (s *testWakeUpload) Recv() (*fcpb.ReviveChunk, error) {
	if len(s.frames) == 0 {
		return nil, io.EOF
	}
	frame := s.frames[0]
	s.frames = s.frames[1:]
	return frame, nil
}

func TestReviveRejectsIncompleteUploadBeforeAllocation(t *testing.T) {
	s := NewAgentServer(nil, "owner")
	for _, tc := range []struct {
		name, node string
		size       int64
		data       []byte
		code       codes.Code
	}{
		{"wrong runner", "peer", 0, nil, codes.FailedPrecondition},
		{"truncated", "owner", 2, []byte{1}, codes.InvalidArgument},
		{"unexpected data on fresh workspace", "owner", 0, []byte{1}, codes.InvalidArgument},
		{"oversize", "owner", sandbox.WorkspaceSnapshotTransportMaxBytes + 1, nil, codes.InvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assignment := &fcpb.CreateAssignedSandboxRequest{Id: "sbx", AllocationId: "run", ExpectedNode: tc.node, Config: &fcpb.SandboxConfig{TenantId: "t", SessionId: "s"}}
			stream := &testWakeUpload{frames: []*fcpb.ReviveChunk{{Assignment: assignment, ProbeToken: "permit", ArchiveSize: tc.size}, {Data: tc.data}}}
			if err := s.ReviveAssignedSandbox(stream); status.Code(err) != tc.code {
				t.Fatalf("unexpected result: %v", err)
			}
			if !s.reviveBytes.TryAcquire(sandbox.WorkspaceSnapshotTransportMaxBytes) {
				t.Fatal("failed stream leaked upload capacity")
			}
			s.reviveBytes.Release(sandbox.WorkspaceSnapshotTransportMaxBytes)
		})
	}
}
