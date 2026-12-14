package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/functions/isolation/envmanager"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/firecracker"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"golang.org/x/sync/semaphore"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// AgentServer implements the generated FirecrackerAgentServer gRPC interface.
// It wraps the in-process FirecrackerBackend and exposes it over gRPC.
type AgentServer struct {
	fcpb.UnimplementedFirecrackerAgentServer
	backend  *firecracker.FirecrackerBackend
	funcEnvs *envmanager.Manager
	nodeName string

	// rootfsRefs collects the gateways' referenced-image reports for the
	// rootfs GC. Created with the server so reports received before the
	// GC starts are not lost.
	rootfsRefs  *firecracker.RootfsReferences
	reviveBytes *semaphore.Weighted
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
		backend:     backend,
		nodeName:    nodeName,
		reviveBytes: semaphore.NewWeighted(sandbox.WorkspaceSnapshotTransportMaxBytes),
		// No reporter is trusted until SetRootfsReporters runs, so the GC
		// keeps every tag image by default.
		rootfsRefs: firecracker.NewRootfsReferences(firecracker.DefaultRootfsReferenceMaxAge, nil),
	}
}

// SetRootfsReporters replaces the reference store with one that records
// reports only from the given reporter names (FC_ROOTFS_GC_REPORTERS).
// Call before the server starts serving.
func (s *AgentServer) SetRootfsReporters(names []string) {
	s.rootfsRefs = firecracker.NewRootfsReferences(firecracker.DefaultRootfsReferenceMaxAge, names)
}

// RootfsReferences returns the store the rootfs GC reads gateway reports
// from.
func (s *AgentServer) RootfsReferences() *firecracker.RootfsReferences {
	return s.rootfsRefs
}

// maxRootfsReferenceImages bounds one report. A gateway sends DISTINCT
// image references, which number in the tens; the cap only stops a
// misbehaving caller from growing agent memory without limit.
const maxRootfsReferenceImages = 4096

// ReportRootfsReferences records which rootfs images the calling
// gateway still references. See RootfsReferences for how reports from
// several gateways combine and expire.
func (s *AgentServer) ReportRootfsReferences(_ context.Context, req *fcpb.ReportRootfsReferencesRequest) (*fcpb.Empty, error) {
	if len(req.GetImages()) > maxRootfsReferenceImages {
		return nil, status.Errorf(codes.InvalidArgument,
			"report names %d images, limit %d", len(req.GetImages()), maxRootfsReferenceImages)
	}
	// Caller authentication belongs to the transport; this only keeps an
	// unexpected reporter's view out of the GC, and tells it so.
	if !s.rootfsRefs.Report(req.GetReporter(), req.GetImages(), req.GetUnknown()) {
		return nil, status.Errorf(codes.PermissionDenied,
			"reporter %q is not in FC_ROOTFS_GC_REPORTERS", firecracker.RootfsReporterName(req.GetReporter()))
	}
	return &fcpb.Empty{}, nil
}

// SetBackend installs the real backend after preflight succeeds.
// Safe under the readiness gate: the atomic.Bool flip in readiness
// happens-after this assignment, and handlers only run when that
// flag is true, so the field write is observed.
func (s *AgentServer) SetBackend(b *firecracker.FirecrackerBackend) {
	s.backend = b
}

// SetFunctionEnvManager installs the isolated-function runtime after the
// backend is ready. Until set, InvokeFunction returns Unavailable — the
// readiness gate keeps callers away before this point anyway.
func (s *AgentServer) SetFunctionEnvManager(m *envmanager.Manager) {
	s.funcEnvs = m
}

func (s *AgentServer) CreateSandbox(ctx context.Context, req *fcpb.CreateSandboxRequest) (*fcpb.SandboxInstance, error) {
	if req == nil || req.Config == nil {
		return nil, fmt.Errorf("create sandbox: request or config is nil")
	}
	config := configFromProto(req.Config)
	if err := sandbox.ValidateUserSandboxIdentity(config.SessionID, config.Name); err != nil {
		return nil, err
	}
	inst, err := s.backend.Create(ctx, req.Id, config)
	if err != nil {
		log.Printf("firecracker-agent: create failed id=%s: %v", req.Id, err)
		return nil, fmt.Errorf("node %s: create failed: %w", s.nodeName, err)
	}
	return s.instanceToProto(inst), nil
}

func (s *AgentServer) CreateAssignedSandbox(ctx context.Context, req *fcpb.CreateAssignedSandboxRequest) (*fcpb.SandboxInstance, error) {
	cfg, err := s.assignedConfig(req)
	if err != nil {
		return nil, err
	}
	inst, err := s.backend.Create(ctx, req.Id, cfg)
	if err != nil {
		return nil, err
	}
	return s.instanceToProto(inst), nil
}

func (s *AgentServer) assignedConfig(req *fcpb.CreateAssignedSandboxRequest) (sandbox.InstanceConfig, error) {
	if s.nodeName == "unknown" || req.GetExpectedNode() == "" || req.GetExpectedNode() != s.nodeName {
		return sandbox.InstanceConfig{}, status.Error(codes.FailedPrecondition, "runner assignment does not match this node")
	}
	if req.GetId() == "" || req.GetAllocationId() == "" || req.GetConfig().GetTenantId() == "" || req.GetConfig().GetSessionId() == "" {
		return sandbox.InstanceConfig{}, status.Error(codes.InvalidArgument, "missing sandbox allocation identity")
	}
	cfg := configFromProto(req.Config)
	if err := sandbox.ValidateUserSandboxIdentity(cfg.SessionID, cfg.Name); err != nil {
		return sandbox.InstanceConfig{}, status.Error(codes.InvalidArgument, err.Error())
	}
	cfg.AllocationID = req.AllocationId
	return cfg, nil
}

func (s *AgentServer) reviveResult(inst *sandbox.Instance) *fcpb.ReviveResult {
	result := &fcpb.ReviveResult{Instance: s.instanceToProto(inst)}
	if inst != nil {
		result.CpuLimit, result.MemoryMb = inst.Config.CPULimit, inst.Config.MemoryMB
		if !inst.BillingStartedAt.IsZero() {
			result.ReadyUnixNano = inst.BillingStartedAt.UnixNano()
		}
	}
	return result
}

func (s *AgentServer) CheckAssignedRevive(ctx context.Context, req *fcpb.CreateAssignedSandboxRequest) (*fcpb.ReviveResult, error) {
	cfg, err := s.assignedConfig(req)
	if err != nil {
		return nil, err
	}
	inst, token, err := s.backend.CheckAssignedRevive(ctx, req.Id, cfg)
	if err != nil {
		return nil, err
	}
	result := s.reviveResult(inst)
	result.ProbeToken = token
	return result, nil
}

func (s *AgentServer) ReviveAssignedSandbox(stream grpc.ClientStreamingServer[fcpb.ReviveChunk, fcpb.ReviveResult]) error {
	header, err := stream.Recv()
	if err != nil {
		return err
	}
	req := header.GetAssignment()
	cfg, err := s.assignedConfig(req)
	if err != nil {
		return err
	}
	if len(header.Data) != 0 {
		return status.Error(codes.InvalidArgument, "expected assignment header before archive data")
	}
	size := header.GetArchiveSize()
	if size < 0 || size > sandbox.WorkspaceSnapshotTransportMaxBytes {
		return status.Error(codes.InvalidArgument, "invalid revive archive size")
	}
	if header.GetProbeToken() == "" {
		return status.Error(codes.InvalidArgument, "missing revive probe token")
	}
	if err := s.reviveBytes.Acquire(stream.Context(), size); err != nil {
		return err
	}
	defer s.reviveBytes.Release(size)
	archive := make([]byte, size)
	offset := 0
	for {
		frame, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if frame.Assignment != nil {
			return status.Error(codes.InvalidArgument, "repeated assignment header")
		}
		if len(frame.Data) > len(archive)-offset {
			return status.Error(codes.InvalidArgument, "revive upload exceeds declared size")
		}
		offset += copy(archive[offset:], frame.Data)
	}
	if offset != len(archive) {
		return status.Error(codes.InvalidArgument, "incomplete revive archive")
	}
	inst, err := s.backend.ReviveAssigned(stream.Context(), req.Id, cfg, header.ProbeToken, archive)
	if err != nil {
		return err
	}
	return stream.SendAndClose(s.reviveResult(inst))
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
		// Without this the agent logged gateway plumbing (process-session
		// bookkeeping, file browser, code search) into the user's Logs tab.
		SilentLog: req.SilentLog,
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
	if req.IncludeDnsHistory {
		ctx = sandbox.WithDNSHistory(ctx)
	}
	st, err := s.backend.Stats(ctx, req.SandboxId)
	if err != nil {
		return nil, err
	}
	var counts []*fcpb.DNSLookupCount
	for _, c := range st.DNSCounts {
		counts = append(counts, &fcpb.DNSLookupCount{Domain: c.Domain, Action: c.Action, Count: c.Count, FirstUnix: c.FirstUnix, LastUnix: c.LastUnix})
	}
	return &fcpb.SandboxStats{
		NetworkCountersAvailable: &st.NetworkCountersAvailable,
		DnsSource:                st.DNSSource,
		DnsCounts:                counts,
		CpuPercent:               st.CPUPercent,
		MemoryUsage:              st.MemoryUsage,
		MemoryLimit:              st.MemoryLimit,
		MemoryPercent:            st.MemoryPercent,
		NetworkRxBytes:           st.NetworkRxBytes,
		NetworkTxBytes:           st.NetworkTxBytes,
		BlockRead:                st.BlockRead,
		BlockWrite:               st.BlockWrite,
		Pids:                     int32(st.PIDs),
		TimestampUnix:            st.Timestamp.Unix(),
	}, nil
}

func (s *AgentServer) ExposePort(ctx context.Context, req *fcpb.ExposePortRequest) (*fcpb.ExposePortResponse, error) {
	if req == nil {
		return nil, fmt.Errorf("expose_port: request is nil")
	}
	hostPort, err := s.backend.ExposePort(ctx, req.SandboxId, int(req.Port), req.Protocol)
	if err != nil {
		return nil, err
	}
	return &fcpb.ExposePortResponse{HostPort: int32(hostPort)}, nil
}

func (s *AgentServer) UnexposePort(ctx context.Context, req *fcpb.UnexposePortRequest) (*fcpb.Empty, error) {
	if req == nil {
		return nil, fmt.Errorf("unexpose_port: request is nil")
	}
	if err := s.backend.UnexposePort(ctx, req.SandboxId, int(req.Port)); err != nil {
		return nil, err
	}
	return &fcpb.Empty{}, nil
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
		NodeName:       s.nodeName,
		AssignedCreate: s.nodeName != "" && s.nodeName != "unknown",
		AssignedRevive: s.nodeName != "" && s.nodeName != "unknown",
		Backend:        s.backend.Name(),
		TimestampUnix:  time.Now().Unix(),
	}, nil
}

// GetNodeHealth returns the agent's self-assessed pressure signal.
// Polled by the gateway's LoadBalancer to gate placement: when
// healthy=false this node gets skipped for new sandbox creates
// until the next poll cycle. Cheap to compute — pure reads from
// /proc + statfs + rlimit, no I/O on the hot path.
//
// Thresholds are evaluated host-side so the gateway stays thin and
// per-host overrides (e.g. small-disk dev nodes) live with the
// node config. Override via FCAGENT_HEALTH_DISK_PCT,
// FCAGENT_HEALTH_MEM_PCT, FCAGENT_HEALTH_CPU_PCT,
// FCAGENT_HEALTH_FD_PCT env vars.
func (s *AgentServer) GetNodeHealth(_ context.Context, _ *fcpb.Empty) (*fcpb.NodeHealth, error) {
	return collectHostHealth(s.backend, defaultPressureThresholds()), nil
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

// Shell proxies a bidirectional interactive shell session. Honors
// init.SessionId for reattach when the underlying backend implements
// PersistentShellBackend; falls back to the legacy "new shell each
// call" behavior for backends that don't.
func (s *AgentServer) Shell(stream grpc.BidiStreamingServer[fcpb.ShellClientMessage, fcpb.ShellServerMessage]) error {
	first, err := stream.Recv()
	if err != nil {
		return fmt.Errorf("shell: recv init: %w", err)
	}
	init := first.GetInit()
	if init == nil {
		return fmt.Errorf("shell: first message must be init")
	}

	// s.backend is the concrete *FirecrackerBackend, which always
	// implements PersistentShellBackend — no interface assertion
	// needed here.
	sess, err := s.backend.ShellWithSession(stream.Context(), init.SandboxId, init.SessionId, init.Command)
	if err != nil {
		// Translate ErrSessionGone into the typed "session_terminated"
		// exit frame so the gateway can present a clean message to
		// the user rather than a stack-trace-shaped string.
		if errors.Is(err, firecracker.ErrSessionGone) {
			_ = stream.Send(&fcpb.ShellServerMessage{
				Msg: &fcpb.ShellServerMessage_Exit{Exit: &fcpb.ShellExit{
					Code:              -1,
					Error:             "session_gone",
					SessionTerminated: true,
				}},
			})
			return nil
		}
		return err
	}
	defer sess.Conn.Close()

	// Send the session metadata as the first server message so the
	// gateway / client knows which session_id it landed on. Older
	// clients ignore unknown oneofs gracefully.
	if sess.ShellSessionID != "" {
		if sendErr := stream.Send(&fcpb.ShellServerMessage{
			Msg: &fcpb.ShellServerMessage_Session{Session: &fcpb.ShellSession{
				SessionId:  sess.ShellSessionID,
				Reattached: sess.Reattached,
				Transport:  sess.Transport,
			}},
		}); sendErr != nil {
			return fmt.Errorf("shell: send session metadata: %w", sendErr)
		}
	}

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

// PortForward relays a single app connection without opening a host-side port.
func (s *AgentServer) PortForward(stream fcpb.FirecrackerAgent_PortForwardServer) error {
	return servePortForward(stream, s.backend.OpenPortForward)
}

func servePortForward(stream fcpb.FirecrackerAgent_PortForwardServer, open func(context.Context, string, int) (net.Conn, error)) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	init := first.GetInit()
	if init == nil || init.SandboxId == "" || init.Port == 0 || init.Port > 65535 || init.Port == 8080 {
		return status.Error(codes.InvalidArgument, "expected sandbox ID and an allowed port in init")
	}

	ctx := stream.Context()
	conn, err := open(ctx, init.SandboxId, int(init.Port))
	if err != nil {
		var notListening *sandbox.PortNotListeningError
		switch {
		case errors.Is(err, firecracker.ErrPortForwardNoGuestIP):
			return status.Error(codes.FailedPrecondition, err.Error())
		case errors.Is(err, firecracker.ErrPortForwardOldGuest):
			return status.Error(codes.Unimplemented, err.Error())
		case errors.As(err, &notListening):
			st := status.New(codes.Unavailable, notListening.Error())
			if detailed, detailErr := st.WithDetails(&errdetails.ErrorInfo{Reason: sandbox.PortNotListeningReason}); detailErr == nil {
				st = detailed
			}
			return st.Err()
		default:
			return err
		}
	}
	return relayForwardStream(stream, conn, init.SandboxId, init.Port)
}

func relayForwardStream(stream fcpb.FirecrackerAgent_PortForwardServer, conn net.Conn, id string, port uint32) error {
	defer conn.Close()
	ctx := stream.Context()
	if err := stream.Send(&fcpb.PortForwardServerMessage{
		Msg: &fcpb.PortForwardServerMessage_Ready{Ready: &fcpb.Empty{}},
	}); err != nil {
		return err
	}

	var toGuest, fromGuest atomic.Int64
	defer func() {
		logger.WithFields("sandbox_id", id, "port", port,
			"bytes_to_guest", toGuest.Load(), "bytes_from_guest", fromGuest.Load()).
			Debug("firecracker: port forward closed")
	}()

	done := make(chan error, 2)
	go func() { done <- receivePortForward(stream, conn, &toGuest) }()
	go func() { done <- sendPortForward(stream, conn, &fromGuest) }()

	// Returning ends the RPC and unblocks any pending Send or Recv. Waiting
	// for the other direction first could hold the stream open indefinitely.
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return status.FromContextError(ctx.Err()).Err()
	}
}

func receivePortForward(stream fcpb.FirecrackerAgent_PortForwardServer, conn net.Conn, transferred *atomic.Int64) error {
	for {
		msg, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		switch frame := msg.Msg.(type) {
		case *fcpb.PortForwardClientMessage_Data:
			data := frame.Data.GetData()
			if len(data) > sandbox.PortForwardMaxFrameSize {
				return status.Error(codes.InvalidArgument, "port forward frame exceeds 32 KiB")
			}
			n, err := conn.Write(data)
			transferred.Add(int64(n))
			if err != nil {
				return status.Error(codes.Unavailable, "guest port connection interrupted")
			}
		case *fcpb.PortForwardClientMessage_Close:
			return nil
		default:
			return status.Error(codes.InvalidArgument, "unexpected port forward message")
		}
	}
}

func sendPortForward(stream fcpb.FirecrackerAgent_PortForwardServer, conn net.Conn, transferred *atomic.Int64) error {
	buf := make([]byte, sandbox.PortForwardMaxFrameSize)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			if sendErr := stream.Send(&fcpb.PortForwardServerMessage{
				Msg: &fcpb.PortForwardServerMessage_Data{Data: &fcpb.PortForwardData{Data: bytes.Clone(buf[:n])}},
			}); sendErr != nil {
				return sendErr
			}
			transferred.Add(int64(n))
		}
		if err != nil {
			closeFrame := &fcpb.PortForwardClose{}
			if !errors.Is(err, io.EOF) {
				closeFrame.Error = "guest port connection interrupted"
			}
			return stream.Send(&fcpb.PortForwardServerMessage{
				Msg: &fcpb.PortForwardServerMessage_Close{Close: closeFrame},
			})
		}
	}
}

// ListSessions enumerates persistent shell sessions inside a sandbox.
// The response carries the guest's wall-clock time so callers can
// compute "last active 3m ago" without trusting their own clock.
func (s *AgentServer) ListSessions(ctx context.Context, req *fcpb.ListSessionsRequest) (*fcpb.ListSessionsResponse, error) {
	if req == nil {
		return nil, fmt.Errorf("list_sessions: request is nil")
	}
	infos, nowUnix, err := s.backend.ListShellSessionsWithClock(ctx, req.SandboxId)
	if err != nil {
		return nil, err
	}
	out := &fcpb.ListSessionsResponse{
		Sessions: make([]*fcpb.SessionInfo, 0, len(infos)),
		NowUnix:  nowUnix,
	}
	for _, i := range infos {
		out.Sessions = append(out.Sessions, &fcpb.SessionInfo{
			SessionId:        i.ID,
			AttachedClients:  uint32(i.AttachedClients),
			CreatedUnix:      i.CreatedUnix,
			LastActivityUnix: i.LastActivityUnix,
		})
	}
	return out, nil
}

// KillSession terminates a persistent shell session.
func (s *AgentServer) KillSession(ctx context.Context, req *fcpb.KillSessionRequest) (*fcpb.Empty, error) {
	if req == nil {
		return nil, fmt.Errorf("kill_session: request is nil")
	}
	if err := s.backend.KillShellSession(ctx, req.SandboxId, req.SessionId); err != nil {
		return nil, err
	}
	return &fcpb.Empty{}, nil
}

// --- Snapshot / Restore (streaming) ---
//
// These two RPCs replace the old "tar in VM → ReadFile entire archive
// as []byte → WriteFile to disk" path that capped the gateway at 1 GB
// per snapshot and OOMed under N concurrent stops. They still buffer
// the archive in fcagent memory (vsock has no streaming primitives),
// but the gateway sees the bytes as a stream of 1 MiB chunks and
// writes them straight to disk without ever holding the full archive.
// fcagent's cgroup is sized for one archive in flight at a time.

const (
	snapshotChunkBytes = 1 << 20 // 1 MiB
	// The guest agent's read_file and exec output both stop at 1 MiB.
	// Archives up to that size use read_file; larger ones are read in
	// slices whose base64 (4/3 of the slice) stays under the exec cap.
	snapshotReadFileMax       = 1 << 20
	snapshotSliceBytes        = 512 << 10
	snapshotInVMArchivePath   = "/tmp/everstack_snapshot.tar.gz"
	restoreInVMArchivePath    = "/tmp/everstack_restore.tar.gz"
	snapshotDefaultSourcePath = "/workspace"
	snapshotDefaultDestPath   = "/workspace"
	snapshotTarTimeout        = 90 * time.Second
)

// Snapshot streams a tar.gz of source_path inside the microVM to the
// caller. Server-streaming so the gateway never holds the full archive.
func (s *AgentServer) Snapshot(req *fcpb.SnapshotRequest, stream grpc.ServerStreamingServer[fcpb.SnapshotChunk]) error {
	if req == nil {
		return fmt.Errorf("snapshot: request is nil")
	}
	if s.backend == nil {
		return fmt.Errorf("snapshot: backend not ready")
	}
	sandboxID := req.GetSandboxId()
	if sandboxID == "" {
		return fmt.Errorf("snapshot: sandbox_id is required")
	}
	sourcePath := req.GetSourcePath()
	if sourcePath == "" {
		sourcePath = snapshotDefaultSourcePath
	}

	ctx := stream.Context()

	// Run tar inside the VM, archiving the requested path. The
	// `stat -c %s` tail prints the archive size so we can enforce
	// max_bytes before pulling the bytes out.
	tarCmd := fmt.Sprintf(
		"tar -czf %s -C / %s && stat -c %%s %s",
		snapshotInVMArchivePath,
		sandboxRelPath(sourcePath),
		snapshotInVMArchivePath,
	)
	res, err := s.backend.Exec(ctx, sandboxID, sandbox.ExecRequest{
		Command: []string{"sh", "-lc", tarCmd},
		Timeout: snapshotTarTimeout,
	})
	if err != nil {
		return fmt.Errorf("snapshot: in-VM tar failed: %w", err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("snapshot: tar exited %d: %s", res.ExitCode, res.Stderr)
	}
	var archiveSize int64
	sizeKnown := false
	// stat prints last; a login shell may print before it.
	if _, scanErr := fmt.Sscanf(lastLine(res.Stdout), "%d", &archiveSize); scanErr == nil && archiveSize >= 0 {
		sizeKnown = true
	}
	if maxBytes := req.GetMaxBytes(); maxBytes > 0 && sizeKnown && archiveSize > maxBytes {
		// Best-effort cap: the archive is already on the VM's /tmp at this
		// point; we just refuse to ship it across.
		s.cleanupInVMArchive(sandboxID, snapshotInVMArchivePath)
		return fmt.Errorf("snapshot: archive %d bytes exceeds cap %d", archiveSize, maxBytes)
	}
	// Best-effort cleanup of the in-VM archive once it is out (or failed),
	// detached so a slow rm doesn't hold up the reply.
	defer func() { go s.cleanupInVMArchive(sandboxID, snapshotInVMArchivePath) }()

	send := func(data []byte) error {
		// The gateway writes each frame straight to disk and never
		// accumulates the full archive in heap.
		for offset := 0; offset < len(data); offset += snapshotChunkBytes {
			end := offset + snapshotChunkBytes
			if end > len(data) {
				end = len(data)
			}
			if err := stream.Send(&fcpb.SnapshotChunk{Data: data[offset:end]}); err != nil {
				return err
			}
		}
		return nil
	}

	// The guest agent's read_file refuses files over 1 MiB, so anything
	// larger (most real workspaces) is pulled out in slices through exec.
	// That works on every guest already running; no rootfs change needed.
	if !sizeKnown || archiveSize <= snapshotReadFileMax {
		data, err := s.backend.ReadFile(ctx, sandboxID, snapshotInVMArchivePath)
		if err != nil {
			return fmt.Errorf("snapshot: readfile archive: %w", err)
		}
		return send(data)
	}
	readSlice := func(offset, n int64) ([]byte, error) {
		return s.readInVMSlice(ctx, sandboxID, snapshotInVMArchivePath, offset, n)
	}
	return streamSlices(archiveSize, snapshotSliceBytes, readSlice, send)
}

// streamSlices reads size bytes in slices of at most slice bytes and hands
// each to send, checking every slice comes back whole.
func streamSlices(size, slice int64, read func(offset, n int64) ([]byte, error), send func([]byte) error) error {
	for offset := int64(0); offset < size; offset += slice {
		want := size - offset
		if want > slice {
			want = slice
		}
		data, err := read(offset, want)
		if err != nil {
			return err
		}
		if int64(len(data)) != want {
			return fmt.Errorf("snapshot: archive slice at %d: got %d bytes, want %d", offset, len(data), want)
		}
		if err := send(data); err != nil {
			return err
		}
	}
	return nil
}

// readInVMSlice reads n bytes at offset of path inside the VM through exec
// (dd | base64), since the guest's read_file stops at 1 MiB.
func (s *AgentServer) readInVMSlice(ctx context.Context, sandboxID, path string, offset, n int64) ([]byte, error) {
	res, err := s.backend.Exec(ctx, sandboxID, sandbox.ExecRequest{
		Command: []string{"sh", "-c", sliceCommand(path, offset, n)},
		Timeout: snapshotTarTimeout,
		// ~700 KB of base64 per slice would fill the VM's log buffer.
		SilentLog: true,
	})
	if err != nil {
		return nil, fmt.Errorf("snapshot: read archive at %d: %w", offset, err)
	}
	if res.ExitCode != 0 {
		return nil, fmt.Errorf("snapshot: read archive at %d: exit %d: %s", offset, res.ExitCode, res.Stderr)
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(res.Stdout))
	if err != nil {
		return nil, fmt.Errorf("snapshot: decode archive slice at %d: %w", offset, err)
	}
	return data, nil
}

func sliceCommand(path string, offset, n int64) string {
	return fmt.Sprintf("dd if=%s iflag=skip_bytes,count_bytes skip=%d count=%d bs=65536 status=none | base64 -w0", path, offset, n)
}

func lastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// Restore extracts a streamed tar.gz into dest_path inside the microVM.
// Client-streaming so the gateway sends 1 MiB chunks straight from disk
// without buffering the archive.
func (s *AgentServer) Restore(stream grpc.ClientStreamingServer[fcpb.RestoreChunk, fcpb.RestoreResponse]) error {
	if s.backend == nil {
		return fmt.Errorf("restore: backend not ready")
	}
	var (
		sandboxID     string
		destPath      string
		buf           []byte
		bytesReceived int64
		gotFirst      bool
	)
	for {
		chunk, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("restore: recv: %w", err)
		}
		if !gotFirst {
			sandboxID = chunk.GetSandboxId()
			destPath = chunk.GetDestPath()
			gotFirst = true
		}
		if len(chunk.Data) > 0 {
			buf = append(buf, chunk.Data...)
			bytesReceived += int64(len(chunk.Data))
		}
	}
	if !gotFirst {
		return fmt.Errorf("restore: empty stream")
	}
	if sandboxID == "" {
		return fmt.Errorf("restore: sandbox_id missing on first frame")
	}
	if destPath == "" {
		destPath = snapshotDefaultDestPath
	}

	ctx := stream.Context()
	if err := s.backend.WriteFile(ctx, sandboxID, restoreInVMArchivePath, buf); err != nil {
		return fmt.Errorf("restore: writefile archive into VM: %w", err)
	}
	tarCmd := fmt.Sprintf(
		"tar -xzf %s -C %s --no-same-owner --no-same-permissions && rm -f %s",
		restoreInVMArchivePath, destPath, restoreInVMArchivePath,
	)
	res, err := s.backend.Exec(ctx, sandboxID, sandbox.ExecRequest{
		Command: []string{"sh", "-lc", tarCmd},
		Timeout: snapshotTarTimeout,
	})
	if err != nil {
		return fmt.Errorf("restore: in-VM tar failed: %w", err)
	}
	return stream.SendAndClose(&fcpb.RestoreResponse{
		ExitCode:      int32(res.ExitCode),
		Stderr:        res.Stderr,
		BytesReceived: bytesReceived,
	})
}

// cleanupInVMArchive removes a temporary archive from inside the VM.
// Best-effort; failures are logged but never returned to the caller.
//
// We swallow EOF / connection-closed errors silently because the
// snapshot-on-stop flow races this goroutine against VM teardown:
// the gateway snapshots, the cleanup fires async, the gateway
// destroys the VM, and the half-finished rm hits a dead vsock. The
// archive lives in the VM's ephemeral rootfs (/tmp), so when the VM
// dies the file dies with it — same effective outcome as a
// successful rm. Surfacing the error just spams the agent log with
// one line per snapshot.
func (s *AgentServer) cleanupInVMArchive(sandboxID, path string) {
	cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := s.backend.Exec(cleanCtx, sandboxID, sandbox.ExecRequest{
		Command: []string{"rm", "-f", path},
		Timeout: 5 * time.Second,
	})
	if err == nil {
		return
	}
	msg := err.Error()
	// Match the vsock client's error wrapping ("failed to read
	// response: EOF") and the manager's "vm not found" path —
	// both mean "VM is gone, file is gone too."
	if strings.Contains(msg, "EOF") ||
		strings.Contains(msg, "use of closed network connection") ||
		strings.Contains(msg, "VM not found") ||
		strings.Contains(msg, "vm not found") {
		return
	}
	log.Printf("snapshot: cleanup in-VM archive %s failed: %v", path, err)
}

// sandboxRelPath strips a single leading '/' so `tar -C /` can use the
// path as a relative archive root.
func sandboxRelPath(p string) string {
	if len(p) > 0 && p[0] == '/' {
		return p[1:]
	}
	return p
}

// --- converters ---

func configFromProto(c *fcpb.SandboxConfig) sandbox.InstanceConfig {
	if c == nil {
		return sandbox.InstanceConfig{}
	}
	return sandbox.InstanceConfig{
		OwnerRunID:              c.OwnerRunId,
		ProvisioningOperationID: c.ProvisioningOperationId,
		Image:                   c.Image,
		CPULimit:                c.CpuLimit,
		MemoryMB:                c.MemoryMb,
		DiskMB:                  c.DiskMb,
		TimeoutSeconds:          int(c.TimeoutSeconds),
		NetworkMode:             sandbox.NetworkMode(c.NetworkMode),
		AllowedHosts:            c.AllowedHosts,
		EnvVars:                 c.EnvVars,
		WorkDir:                 c.WorkDir,
		TenantID:                c.TenantId,
		SessionID:               c.SessionId,
		DNSServers:              c.DnsServers,
		Name:                    c.Name,
		AgentID:                 c.AgentId,
		SSHEnabled:              c.SshEnabled,
	}
}

func (s *AgentServer) instanceToProto(inst *sandbox.Instance) *fcpb.SandboxInstance {
	if inst == nil {
		return nil
	}
	return &fcpb.SandboxInstance{
		OwnerRunId:    inst.Config.OwnerRunID,
		TenantId:      inst.Config.TenantID,
		Id:            inst.ID,
		ContainerId:   inst.ContainerID,
		Status:        string(inst.Status),
		Backend:       inst.Backend,
		CreatedAtUnix: inst.CreatedAt.Unix(),
		ExpiresAtUnix: inst.ExpiresAt.Unix(),
		NodeName:      s.nodeName,
		Name:          inst.Name,
		AgentHealthy:  inst.AgentHealthy,
	}
}

func (s *AgentServer) ForkFilesystem(ctx context.Context, req *fcpb.ForkFilesystemRequest) (*fcpb.SandboxInstance, error) {
	if req == nil || req.Config == nil {
		return nil, status.Error(codes.InvalidArgument, "fork configuration required")
	}
	if err := filesystemDeadline(ctx); err != nil {
		return nil, err
	}
	cfg := configFromProto(req.Config)
	if err := sandbox.ValidateUserSandboxIdentity(cfg.SessionID, cfg.Name); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	inst, err := s.backend.ForkFilesystem(ctx, req.SourceSandboxId, req.SourceRunId, req.ChildSandboxId, cfg, req.RequireReflink)
	if err != nil {
		return nil, err
	}
	return s.instanceToProto(inst), nil
}
