package fcagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const portForwardSetupTimeout = 10 * time.Second

// DialPort opens one app connection on the sandbox's routed runner.
func (b *FCAgentBackend) DialPort(ctx context.Context, sandboxID string, port int) (net.Conn, error) {
	if port < 1 || port > 65535 || port == 8080 {
		return nil, fmt.Errorf("port %d cannot be forwarded", port)
	}
	return b.dialForwardStream(ctx, sandboxID, fmt.Sprintf("%s:%d", sandboxID, port), func(attemptCtx context.Context, cli fcpb.FirecrackerAgentClient) (fcpb.FirecrackerAgent_PortForwardClient, error) {
		return openPortForward(attemptCtx, cli, sandboxID, port)
	})
}

func (b *FCAgentBackend) dialForwardStream(ctx context.Context, sandboxID, remote string, open func(context.Context, fcpb.FirecrackerAgentClient) (fcpb.FirecrackerAgent_PortForwardClient, error)) (net.Conn, error) {
	setupCtx, stopSetup := context.WithTimeout(ctx, portForwardSetupTimeout)
	defer stopSetup()
	connCtx, cancelConn := context.WithCancelCause(ctx)
	type dialResult struct {
		conn net.Conn
		err  error
	}
	result := make(chan dialResult, 1)
	go func() {
		conn, err := withRoute(b, setupCtx, sandboxID, func(cli fcpb.FirecrackerAgentClient) (net.Conn, error) {
			attemptCtx, cancelAttempt := context.WithCancel(connCtx)
			stream, err := open(attemptCtx, cli)
			if err != nil {
				cancelAttempt()
				return nil, err
			}
			return &portForwardConn{
				ctx: connCtx,
				cancel: func(cause error) {
					cancelConn(cause)
					cancelAttempt()
				},
				stream: stream,
				remote: portForwardAddr(remote),
			}, nil
		})
		result <- dialResult{conn, err}
	}()

	// Route recovery may be waiting on discovery. Bound setup independently
	// while keeping the successful stream alive past the setup deadline.
	select {
	case <-setupCtx.Done():
		cancelConn(setupCtx.Err())
		return nil, setupCtx.Err()
	case r := <-result:
		if err := setupCtx.Err(); err != nil {
			cancelConn(err)
			return nil, err
		}
		if r.err != nil {
			cancelConn(r.err)
		}
		return r.conn, r.err
	}
}

func openPortForward(ctx context.Context, cli fcpb.FirecrackerAgentClient, id string, port int) (fcpb.FirecrackerAgent_PortForwardClient, error) {
	stream, err := cli.PortForward(ctx)
	if err != nil {
		return nil, portForwardSetupError(err, port)
	}
	err = stream.Send(&fcpb.PortForwardClientMessage{
		Msg: &fcpb.PortForwardClientMessage_Init{Init: &fcpb.PortForwardInit{SandboxId: id, Port: uint32(port)}},
	})
	// If the peer closed the stream before Send, Recv returns its RPC status.
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, portForwardSetupError(err, port)
	}
	first, err := stream.Recv()
	if err != nil {
		return nil, portForwardSetupError(err, port)
	}
	if first.GetReady() == nil {
		return nil, errors.New("port forward did not send ready")
	}
	return stream, nil
}

func portForwardSetupError(err error, port int) error {
	st := status.Convert(err)
	switch st.Code() {
	case codes.Unimplemented, codes.FailedPrecondition:
		return fmt.Errorf("%w: %w", sandbox.ErrPortForwardUnsupported, err)
	case codes.Unavailable:
		for _, detail := range st.Details() {
			if info, ok := detail.(*errdetails.ErrorInfo); ok && info.Reason == sandbox.PortNotListeningReason {
				// Keep this application result out of withRoute's Unavailable
				// retry path, which is for stale or unhealthy runner routes.
				return &sandbox.PortNotListeningError{Port: port}
			}
		}
	}
	return err
}

type portForwardAddr string

func (a portForwardAddr) Network() string { return "port-forward" }
func (a portForwardAddr) String() string  { return string(a) }

type portForwardConn struct {
	stream fcpb.FirecrackerAgent_PortForwardClient
	ctx    context.Context
	cancel context.CancelCauseFunc
	remote portForwardAddr

	readMu  sync.Mutex
	pending []byte
	readErr error
	writeMu sync.Mutex

	deadlineMu sync.Mutex
	readTimer  *time.Timer
	writeTimer *time.Timer
}

func (c *portForwardConn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if err := context.Cause(c.ctx); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	for len(c.pending) == 0 && c.readErr == nil {
		msg, err := c.stream.Recv()
		if err != nil {
			c.readErr = err
			break
		}
		switch frame := msg.Msg.(type) {
		case *fcpb.PortForwardServerMessage_Data:
			c.pending = frame.Data.GetData()
			if len(c.pending) > sandbox.PortForwardMaxFrameSize {
				_ = c.Close()
				return 0, errors.New("port forward frame exceeds 32 KiB")
			}
		case *fcpb.PortForwardServerMessage_Close:
			c.readErr = io.EOF
			if reason := frame.Close.GetError(); reason != "" {
				c.readErr = errors.New(reason)
			}
		default:
			_ = c.Close()
			return 0, errors.New("unexpected port forward message")
		}
	}
	if err := context.Cause(c.ctx); err != nil {
		return 0, err
	}
	if c.readErr != nil {
		return 0, c.readErr
	}
	n := copy(p, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}

func (c *portForwardConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	written := 0
	for {
		if err := context.Cause(c.ctx); err != nil {
			return written, err
		}
		if len(p) == 0 {
			return written, nil
		}
		n := min(len(p), sandbox.PortForwardMaxFrameSize)
		err := c.stream.Send(&fcpb.PortForwardClientMessage{
			Msg: &fcpb.PortForwardClientMessage_Data{Data: &fcpb.PortForwardData{Data: bytes.Clone(p[:n])}},
		})
		if err != nil {
			if cause := context.Cause(c.ctx); cause != nil {
				return written, cause
			}
			return written, err
		}
		written += n
		p = p[n:]
	}
}

func (c *portForwardConn) Close() error {
	// gRPC Send can block on flow control. Cancellation releases it without
	// waiting for a writer or attempting to send another frame.
	c.cancel(net.ErrClosed)
	c.deadlineMu.Lock()
	defer c.deadlineMu.Unlock()
	c.stopDeadline(&c.readTimer)
	c.stopDeadline(&c.writeTimer)
	return nil
}

func (c *portForwardConn) LocalAddr() net.Addr  { return portForwardAddr("gateway") }
func (c *portForwardConn) RemoteAddr() net.Addr { return c.remote }

func (c *portForwardConn) SetDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	defer c.deadlineMu.Unlock()
	c.setDeadline(&c.readTimer, t)
	c.setDeadline(&c.writeTimer, t)
	return nil
}

func (c *portForwardConn) SetReadDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	defer c.deadlineMu.Unlock()
	c.setDeadline(&c.readTimer, t)
	return nil
}

func (c *portForwardConn) SetWriteDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	defer c.deadlineMu.Unlock()
	c.setDeadline(&c.writeTimer, t)
	return nil
}

func (c *portForwardConn) stopDeadline(timer **time.Timer) {
	if *timer != nil {
		(*timer).Stop()
		*timer = nil
	}
}

func (c *portForwardConn) setDeadline(timer **time.Timer, t time.Time) {
	c.stopDeadline(timer)
	if t.IsZero() || c.ctx.Err() != nil {
		return
	}
	if !t.After(time.Now()) {
		c.cancel(os.ErrDeadlineExceeded)
		return
	}
	// Check which timer fired so replacing a deadline cannot cancel the new one.
	var scheduled *time.Timer
	scheduled = time.AfterFunc(time.Until(t), func() {
		c.deadlineMu.Lock()
		defer c.deadlineMu.Unlock()
		if *timer == scheduled {
			c.cancel(os.ErrDeadlineExceeded)
		}
	})
	*timer = scheduled
}
