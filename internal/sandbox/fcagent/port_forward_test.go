package fcagent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeForwardAgent struct {
	fcpb.UnimplementedFirecrackerAgentServer
	forward func(fcpb.FirecrackerAgent_PortForwardServer) error
}

func (a fakeForwardAgent) PortForward(s fcpb.FirecrackerAgent_PortForwardServer) error {
	return a.forward(s)
}

func forwardReady() *fcpb.PortForwardServerMessage {
	return &fcpb.PortForwardServerMessage{Msg: &fcpb.PortForwardServerMessage_Ready{Ready: &fcpb.Empty{}}}
}

func TestDialPortWaitsForReadyAndChunksData(t *testing.T) {
	initSeen := make(chan struct{})
	ready := make(chan struct{})
	agent := fakeForwardAgent{forward: func(s fcpb.FirecrackerAgent_PortForwardServer) error {
		first, err := s.Recv()
		if err != nil {
			return err
		}
		if init := first.GetInit(); init.GetSandboxId() != "sbx-test" || init.GetPort() != 3000 {
			t.Errorf("incorrect init: %v", init)
		}
		close(initSeen)
		select {
		case <-ready:
		case <-s.Context().Done():
			return s.Context().Err()
		}
		if err := s.Send(forwardReady()); err != nil {
			return err
		}
		for {
			req, err := s.Recv()
			if err != nil {
				return err
			}
			if n := len(req.GetData().GetData()); n == 0 || n > sandbox.PortForwardMaxFrameSize {
				t.Errorf("invalid client frame length %d", n)
			}
			if err := s.Send(&fcpb.PortForwardServerMessage{
				Msg: &fcpb.PortForwardServerMessage_Data{Data: req.GetData()},
			}); err != nil {
				return err
			}
		}
	}}
	b := startFakeAgent(t, agent)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	result := make(chan net.Conn, 1)
	go func() {
		conn, err := b.DialPort(ctx, "sbx-test", 3000)
		if err != nil {
			t.Error(err)
		}
		result <- conn
	}()
	select {
	case <-initSeen:
	case <-ctx.Done():
		t.Fatal("runner did not receive init")
	}
	select {
	case <-result:
		t.Fatal("DialPort returned before ready")
	default:
	}
	close(ready)
	conn := <-result
	if conn == nil {
		t.Fatal("no connection after ready")
	}
	defer conn.Close()
	data := bytes.Repeat([]byte("ab"), sandbox.PortForwardMaxFrameSize/2+20)
	if n, err := conn.Write(data); err != nil || n != len(data) {
		t.Fatalf("wrote %d of %d bytes, %v", n, len(data), err)
	}
	got := make([]byte, len(data))
	if n, err := io.ReadFull(conn, got); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read %d bytes, %v", n, err)
	}
}

func TestDialPortSetupErrors(t *testing.T) {
	notListening, err := status.New(codes.Unavailable, "nothing listening on port 3000").
		WithDetails(&errdetails.ErrorInfo{Reason: sandbox.PortNotListeningReason})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		code error
	}{
		{"old runner", status.Error(codes.Unimplemented, "no method")},
		{"no guest IP", status.Error(codes.FailedPrecondition, "no guest IP")},
		{"nothing listening", notListening.Err()},
		{"permission denied", status.Error(codes.PermissionDenied, "wrong bearer")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			b := startFakeAgent(t, fakeForwardAgent{forward: func(s fcpb.FirecrackerAgent_PortForwardServer) error {
				calls.Add(1)
				return tc.code
			}})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			conn, err := b.DialPort(ctx, "sbx-test", 3000)
			if conn != nil || err == nil || calls.Load() != 1 {
				t.Fatalf("setup returned %v, %v after %d calls", conn, err, calls.Load())
			}
			code := status.Code(tc.code)
			if fallback := errors.Is(err, sandbox.ErrPortForwardUnsupported); fallback != (code == codes.Unimplemented || code == codes.FailedPrecondition) {
				t.Fatalf("fallback=%t for %v", fallback, err)
			}
			var noListener *sandbox.PortNotListeningError
			if code == codes.Unavailable && (!errors.As(err, &noListener) || noListener.Port != 3000) {
				t.Fatalf("missing typed not-listening error: %v", err)
			}
		})
	}
}

func TestDialPortPostReadyErrorCannotFallback(t *testing.T) {
	b := startFakeAgent(t, fakeForwardAgent{forward: func(s fcpb.FirecrackerAgent_PortForwardServer) error {
		if _, err := s.Recv(); err != nil {
			return err
		}
		if err := s.Send(forwardReady()); err != nil {
			return err
		}
		return status.Error(codes.Unimplemented, "post-ready failure")
	}})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	conn, err := b.DialPort(ctx, "sbx-test", 3000)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Read(make([]byte, 1)); status.Code(err) != codes.Unimplemented || errors.Is(err, sandbox.ErrPortForwardUnsupported) {
		t.Fatalf("post-ready read returned %v", err)
	}
}

type blockingPortStream struct {
	fcpb.FirecrackerAgent_PortForwardClient
	ctx     context.Context
	blocked chan struct{}
}

func (s blockingPortStream) Recv() (*fcpb.PortForwardServerMessage, error) {
	close(s.blocked)
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}

func (s blockingPortStream) Send(*fcpb.PortForwardClientMessage) error {
	close(s.blocked)
	<-s.ctx.Done()
	return s.ctx.Err()
}

func TestPortForwardConnCloseAndDeadlinesUnblockIO(t *testing.T) {
	for _, tc := range []struct {
		name string
		read bool
		stop func(*portForwardConn) error
		want error
	}{
		{"read deadline", true, func(c *portForwardConn) error { return c.SetReadDeadline(time.Now().Add(10 * time.Millisecond)) }, os.ErrDeadlineExceeded},
		{"write deadline", false, func(c *portForwardConn) error { return c.SetWriteDeadline(time.Now().Add(10 * time.Millisecond)) }, os.ErrDeadlineExceeded},
		{"close during write", false, (*portForwardConn).Close, net.ErrClosed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			blocked := make(chan struct{})
			conn := &portForwardConn{ctx: ctx, cancel: cancel, stream: blockingPortStream{ctx: ctx, blocked: blocked}}
			defer conn.Close()
			result := make(chan error, 1)
			go func() {
				if tc.read {
					_, err := conn.Read(make([]byte, 1))
					result <- err
				} else {
					_, err := conn.Write([]byte("x"))
					result <- err
				}
			}()
			<-blocked
			stop := make(chan error, 1)
			go func() { stop <- tc.stop(conn) }()
			select {
			case err := <-stop:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("cancellation blocked behind I/O")
			}
			select {
			case err := <-result:
				if !errors.Is(err, tc.want) {
					t.Fatalf("I/O returned %v, want %v", err, tc.want)
				}
			case <-time.After(time.Second):
				t.Fatal("I/O did not unblock")
			}
		})
	}
}
