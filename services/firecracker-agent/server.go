package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/firecracker"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/grpc"
)

// AgentServer implements the generated FirecrackerAgentServer gRPC interface.
// It wraps the in-process FirecrackerBackend and exposes it over gRPC.
type AgentServer struct {
	fcpb.UnimplementedFirecrackerAgentServer
	backend  *firecracker.FirecrackerBackend
	nodeName string
}

// NewAgentServer creates a new agent server wrapping the Firecracker backend.
//
// backend may be nil at registration time — main.go registers the
// gRPC service up front so the listener is open for kubelet probes,
// then attaches the backend via SetBackend once preflight passes.
// Until then the notReadyUnaryInterceptor / notReadyStreamInterceptor
// reject FirecrackerAgent calls with Unavailable, so handler code
// never sees a nil backend.
func NewAgentServer(backend *firecracker.FirecrackerBackend, nodeName string) *AgentServer {
	return &AgentServer{
		backend:  backend,
		nodeName: nodeName,
	}
}

// SetBackend installs the real backend after preflight succeeds.
// Safe under the readiness gate: the atomic.Bool flip in readiness
// happens-after this assignment, and handlers only run when that
// flag is true, so the field write is observed.
func (s *AgentServer) SetBackend(b *firecracker.FirecrackerBackend) {
	s.backend = b
}

func (s *AgentServer) CreateSandbox(ctx context.Context, req *fcpb.CreateSandboxRequest) (*fcpb.SandboxInstance, error) {
	if req == nil || req.Config == nil {
		return nil, fmt.Errorf("create sandbox: request or config is nil")
	}
	inst, err := s.backend.Create(ctx, req.Id, configFromProto(req.Config))
	if err != nil {
		log.Printf("firecracker-agent: create failed id=%s: %v", req.Id, err)
		return nil, fmt.Errorf("node %s: create failed: %w", s.nodeName, err)
	}
	return s.instanceToProto(inst), nil
}

func (s *AgentServer) Exec(ctx context.Context, req *fcpb.ExecRequest) (*fcpb.ExecResult, error) {
	if req == nil {
		return nil, fmt.Errorf("exec: request is nil")
	}
	result, err := s.backend.Exec(ctx, req.SandboxId, sandbox.ExecRequest{
		Command: req.Command,
		WorkDir: req.WorkDir,
		Env:     req.Env,
		Timeout: time.Duration(req.TimeoutMs) * time.Millisecond,
	})
	if err != nil {
		return nil, err
	}
	return &fcpb.ExecResult{
		ExitCode:   int32(result.ExitCode),
		Stdout:     result.Stdout,
		Stderr:     result.Stderr,
		DurationMs: result.DurationMs,
		TimedOut:   result.TimedOut,
	}, nil
}

func (s *AgentServer) WriteFile(ctx context.Context, req *fcpb.WriteFileRequest) (*fcpb.Empty, error) {
	if req == nil {
		return nil, fmt.Errorf("write file: request is nil")
	}
	if err := s.backend.WriteFile(ctx, req.SandboxId, req.Path, req.Content); err != nil {
		return nil, err
	}
	return &fcpb.Empty{}, nil
}

func (s *AgentServer) ReadFile(ctx context.Context, req *fcpb.ReadFileRequest) (*fcpb.ReadFileResponse, error) {
	if req == nil {
		return nil, fmt.Errorf("read file: request is nil")
	}
	data, err := s.backend.ReadFile(ctx, req.SandboxId, req.Path)
	if err != nil {
		return nil, err
	}
	return &fcpb.ReadFileResponse{Content: data, Size: int64(len(data))}, nil
}

func (s *AgentServer) ListFiles(ctx context.Context, req *fcpb.ListFilesRequest) (*fcpb.ListFilesResponse, error) {
	if req == nil {
		return nil, fmt.Errorf("list files: request is nil")
	}
	files, err := s.backend.ListFiles(ctx, req.SandboxId, req.Path)
	if err != nil {
		return nil, err
	}
	out := make([]*fcpb.FileInfo, 0, len(files))
	for _, f := range files {
		out = append(out, &fcpb.FileInfo{
			Name:  f.Name,
			Path:  f.Path,
			Size:  f.Size,
			IsDir: f.IsDir,
		})
	}
	return &fcpb.ListFilesResponse{Files: out}, nil
}

func (s *AgentServer) DestroySandbox(ctx context.Context, req *fcpb.DestroySandboxRequest) (*fcpb.Empty, error) {
	if req == nil {
		return nil, fmt.Errorf("destroy sandbox: request is nil")
	}
	if err := s.backend.Destroy(ctx, req.Id); err != nil {
		return nil, err
	}
	return &fcpb.Empty{}, nil
}

func (s *AgentServer) Status(ctx context.Context, req *fcpb.StatusRequest) (*fcpb.SandboxInstance, error) {
	if req == nil {
		return nil, fmt.Errorf("status: request is nil")
	}
	inst, err := s.backend.Status(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return s.instanceToProto(inst), nil
}

func (s *AgentServer) Stats(ctx context.Context, req *fcpb.StatsRequest) (*fcpb.SandboxStats, error) {
	if req == nil {
		return nil, fmt.Errorf("stats: request is nil")
	}
	st, err := s.backend.Stats(ctx, req.SandboxId)
	if err != nil {
		return nil, err
	}
	return &fcpb.SandboxStats{
		CpuPercent:     st.CPUPercent,
		MemoryUsage:    st.MemoryUsage,
		MemoryLimit:    st.MemoryLimit,
		MemoryPercent: st.MemoryPercent,
		NetworkRxBytes: st.NetworkRxBytes,
		NetworkTxBytes: st.NetworkTxBytes,
		BlockRead:      st.BlockRead,
		BlockWrite:     st.BlockWrite,
		Pids:           int32(st.PIDs),
		TimestampUnix:  st.Timestamp.Unix(),
	}, nil
}

func (s *AgentServer) ListSandboxes(ctx context.Context, _ *fcpb.Empty) (*fcpb.ListSandboxesResponse, error) {
	instances, err := s.backend.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*fcpb.SandboxInstance, 0, len(instances))
	for _, inst := range instances {
		out = append(out, s.instanceToProto(inst))
	}
	return &fcpb.ListSandboxesResponse{Instances: out}, nil
}

func (s *AgentServer) NodeInfo(_ context.Context, _ *fcpb.Empty) (*fcpb.NodeInfoResponse, error) {
	return &fcpb.NodeInfoResponse{
		NodeName:      s.nodeName,
		Backend:       s.backend.Name(),
		TimestampUnix: time.Now().Unix(),
	}, nil
}

// Logs streams sandbox log bytes to the caller.
func (s *AgentServer) Logs(req *fcpb.LogsRequest, stream grpc.ServerStreamingServer[fcpb.LogChunk]) error {
	if req == nil {
		return fmt.Errorf("logs: request is nil")
	}
	opts := sandbox.LogsOptions{
		Follow:     req.Follow,
		Tail:       int(req.Tail),
		Timestamps: req.Timestamps,
	}
	if req.SinceUnix > 0 {
		opts.Since = time.Unix(req.SinceUnix, 0)
	}
	rc, err := s.backend.Logs(stream.Context(), req.SandboxId, opts)
	if err != nil {
		return err
	}
	defer rc.Close()
	buf := make([]byte, 32*1024)
	for {
		n, readErr := rc.Read(buf)
		if n > 0 {
			if sendErr := stream.Send(&fcpb.LogChunk{Data: append([]byte(nil), buf[:n]...)}); sendErr != nil {
				return sendErr
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

// Shell proxies a bidirectional interactive shell session.
func (s *AgentServer) Shell(stream grpc.BidiStreamingServer[fcpb.ShellClientMessage, fcpb.ShellServerMessage]) error {
	first, err := stream.Recv()
	if err != nil {
		return fmt.Errorf("shell: recv init: %w", err)
	}
	init := first.GetInit()
	if init == nil {
		return fmt.Errorf("shell: first message must be init")
	}

	sess, err := s.backend.Shell(stream.Context(), init.SandboxId, init.Command)
	if err != nil {
		return err
	}
	defer sess.Conn.Close()

	// server → client: forward stdout bytes
	errCh := make(chan error, 2)
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, readErr := sess.Conn.Read(buf)
			if n > 0 {
				if sendErr := stream.Send(&fcpb.ShellServerMessage{
					Msg: &fcpb.ShellServerMessage_Stdout{
						Stdout: &fcpb.ShellStdout{Data: append([]byte(nil), buf[:n]...)},
					},
				}); sendErr != nil {
					errCh <- sendErr
					return
				}
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					errCh <- readErr
					return
				}
				errCh <- nil
				return
			}
		}
	}()

	// client → server: stdin, resize, close
	go func() {
		for {
			msg, recvErr := stream.Recv()
			if recvErr != nil {
				if errors.Is(recvErr, io.EOF) {
					errCh <- nil
					return
				}
				errCh <- recvErr
				return
			}
			switch m := msg.Msg.(type) {
			case *fcpb.ShellClientMessage_Stdin:
				if _, writeErr := sess.Conn.Write(m.Stdin.Data); writeErr != nil {
					errCh <- writeErr
					return
				}
			case *fcpb.ShellClientMessage_Resize:
				if sess.Resize != nil {
					_ = sess.Resize(uint16(m.Resize.Rows), uint16(m.Resize.Cols))
				}
			case *fcpb.ShellClientMessage_Close:
				errCh <- nil
				return
			}
		}
	}()

	// wait for either side to finish
	firstErr := <-errCh
	_ = sess.Conn.Close()
	<-errCh
	if firstErr != nil {
		_ = stream.Send(&fcpb.ShellServerMessage{
			Msg: &fcpb.ShellServerMessage_Exit{
				Exit: &fcpb.ShellExit{Code: 1, Error: firstErr.Error()},
			},
		})
		return firstErr
	}
	return stream.Send(&fcpb.ShellServerMessage{
		Msg: &fcpb.ShellServerMessage_Exit{Exit: &fcpb.ShellExit{Code: 0}},
	})
}

// --- converters ---

func configFromProto(c *fcpb.SandboxConfig) sandbox.InstanceConfig {
	if c == nil {
		return sandbox.InstanceConfig{}
	}
	return sandbox.InstanceConfig{
		Image:          c.Image,
		CPULimit:       c.CpuLimit,
		MemoryMB:       c.MemoryMb,
		DiskMB:         c.DiskMb,
		TimeoutSeconds: int(c.TimeoutSeconds),
		NetworkMode:    sandbox.NetworkMode(c.NetworkMode),
		AllowedHosts:   c.AllowedHosts,
		EnvVars:        c.EnvVars,
		WorkDir:        c.WorkDir,
		TenantID:       c.TenantId,
		SessionID:      c.SessionId,
		DNSServers:     c.DnsServers,
		Name:           c.Name,
		AgentID:        c.AgentId,
		SSHEnabled:     c.SshEnabled,
	}
}

func (s *AgentServer) instanceToProto(inst *sandbox.Instance) *fcpb.SandboxInstance {
	if inst == nil {
		return nil
	}
	return &fcpb.SandboxInstance{
		Id:            inst.ID,
		ContainerId:   inst.ContainerID,
		Status:        string(inst.Status),
		Backend:       inst.Backend,
		CreatedAtUnix: inst.CreatedAt.Unix(),
		ExpiresAtUnix: inst.ExpiresAt.Unix(),
		NodeName:      s.nodeName,
		Name:          inst.Name,
	}
}
