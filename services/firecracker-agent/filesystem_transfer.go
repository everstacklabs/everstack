package main

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const filesystemFrameBytes = 64 << 10

// A bounded RPC deadline also bounds flow-control stalls in Send and Recv.
func filesystemDeadline(ctx context.Context) error {
	dl, ok := ctx.Deadline()
	if !ok || time.Until(dl) > 5*time.Minute {
		return status.Error(codes.InvalidArgument, "filesystem transfers require a deadline of at most five minutes")
	}
	return nil
}

func (s *AgentServer) ExportFilesystem(req *fcpb.ExportFilesystemRequest, stream grpc.ServerStreamingServer[fcpb.SnapshotChunk]) error {
	if req == nil {
		return status.Error(codes.InvalidArgument, "export request required")
	}
	if err := filesystemDeadline(stream.Context()); err != nil {
		return err
	}
	return s.backend.ExportFilesystem(stream.Context(), req.SandboxId, req.TenantId, req.SourceRunId, req.MaxBytes, &filesystemStreamWriter{stream})
}

type filesystemStreamWriter struct {
	stream grpc.ServerStreamingServer[fcpb.SnapshotChunk]
}

func (w *filesystemStreamWriter) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		n := min(len(p), filesystemFrameBytes)
		if err := w.stream.Send(&fcpb.SnapshotChunk{Data: p[:n]}); err != nil {
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

func (s *AgentServer) ImportFilesystem(stream grpc.ClientStreamingServer[fcpb.ImportFilesystemChunk, fcpb.SandboxInstance]) error {
	if err := filesystemDeadline(stream.Context()); err != nil {
		return err
	}
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	if first.Config == nil || len(first.Data) != 0 {
		return status.Error(codes.InvalidArgument, "first frame must contain import metadata only")
	}
	cfg := configFromProto(first.Config)
	if err := sandbox.ValidateUserSandboxIdentity(cfg.SessionID, cfg.Name); err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	inst, err := s.backend.ImportFilesystem(stream.Context(), first.SandboxId, cfg, first.SizeBytes, first.Sha256, &filesystemStreamReader{stream: stream})
	if err != nil {
		return err
	}
	return stream.SendAndClose(s.instanceToProto(inst))
}

type filesystemStreamReader struct {
	stream  grpc.ClientStreamingServer[fcpb.ImportFilesystemChunk, fcpb.SandboxInstance]
	pending []byte
}

func (r *filesystemStreamReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(r.pending) == 0 {
		frame, err := r.stream.Recv()
		if err != nil {
			return 0, err
		}
		if frame.SandboxId != "" || frame.Config != nil || frame.SizeBytes != 0 || frame.Sha256 != "" || len(frame.Data) == 0 || len(frame.Data) > filesystemFrameBytes {
			return 0, errors.New("invalid filesystem data frame")
		}
		r.pending = frame.Data
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

var _ io.Reader = (*filesystemStreamReader)(nil)
