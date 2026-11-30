package main

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
)

type importFrames struct {
	grpc.ServerStream
	frames []*fcpb.ImportFilesystemChunk
}

func (s *importFrames) Recv() (*fcpb.ImportFilesystemChunk, error) {
	if len(s.frames) == 0 {
		return nil, io.EOF
	}
	f := s.frames[0]
	s.frames = s.frames[1:]
	return f, nil
}
func (s *importFrames) SendAndClose(*fcpb.SandboxInstance) error { return nil }

func TestFilesystemImportFramesBoundedAndMetadataOnlyOnce(t *testing.T) {
	for _, f := range []*fcpb.ImportFilesystemChunk{{}, {Data: make([]byte, filesystemFrameBytes+1)}, {Data: []byte("x"), SandboxId: "other"}, {Data: []byte("x"), Config: &fcpb.SandboxConfig{}}, {Data: []byte("x"), SizeBytes: 1}, {Data: []byte("x"), Sha256: "changed"}} {
		r := &filesystemStreamReader{stream: &importFrames{frames: []*fcpb.ImportFilesystemChunk{f}}}
		if _, err := io.ReadAll(r); err == nil {
			t.Fatal("accepted invalid data frame")
		}
	}
	payload := bytes.Repeat([]byte("x"), filesystemFrameBytes)
	r := &filesystemStreamReader{stream: &importFrames{frames: []*fcpb.ImportFilesystemChunk{{Data: payload}, {Data: []byte("tail")}}}}
	var result bytes.Buffer
	if _, err := io.CopyBuffer(&result, r, make([]byte, 13)); err != nil || !bytes.Equal(result.Bytes(), append(payload, []byte("tail")...)) {
		t.Fatalf("fragmented reads lost data: %v", err)
	}
}

func TestFilesystemDeadlineIsRequiredAndBounded(t *testing.T) {
	if filesystemDeadline(context.Background()) == nil {
		t.Fatal("accepted unbounded transfer")
	}
	long, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	if filesystemDeadline(long) == nil {
		t.Fatal("accepted excessive deadline")
	}
	short, stop := context.WithTimeout(context.Background(), time.Minute)
	defer stop()
	if err := filesystemDeadline(short); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryRPCsRequireRunnerBearer(t *testing.T) {
	client, _ := startAuthTestServer(t, authConfig{token: testToken})
	for _, authorized := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		want := codes.Unauthenticated
		if authorized {
			ctx = withBearer(ctx, testToken)
			want = codes.Unavailable
		}
		_, err := client.ForkFilesystem(ctx, &fcpb.ForkFilesystemRequest{})
		wantCode(t, err, want)
		export, err := client.ExportFilesystem(ctx, &fcpb.ExportFilesystemRequest{})
		if err == nil {
			_, err = export.Recv()
		}
		wantCode(t, err, want)
		importer, err := client.ImportFilesystem(ctx)
		if err == nil {
			_, err = importer.CloseAndRecv()
		}
		wantCode(t, err, want)
		cancel()
	}
}

func TestInstanceReportsRecoverySourceIdentity(t *testing.T) {
	server := &AgentServer{}
	result := server.instanceToProto(&sandbox.Instance{Config: sandbox.InstanceConfig{TenantID: "tenant", OwnerRunID: "run"}})
	if result.TenantId != "tenant" || result.OwnerRunId != "run" {
		t.Fatal("runner status omitted recovery source identity")
	}
}
