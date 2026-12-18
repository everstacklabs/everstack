package worker

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"time"
)

// Closing the caller's connection always kills and reaps its child, even
// when initialization is blocked or a provider's own shutdown is broken.
func runProcess(ctx context.Context, conn net.Conn) error {
	defer conn.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd, err := command(ctx)
	if err != nil {
		return err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	cmd.Stdout = conn
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(in, conn)
		cancel()
		_ = conn.Close()
	}()
	return cmd.Wait()
}

// In Kubernetes the supervisor lives in its own memory cgroup. The socket
// directory is shared only by the gateway and supervisor within this pod.
func serveSocket(path string) error {
	if path == "" {
		return errors.New("missing worker socket")
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSocket != 0 {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	for {
		c, err := listener.Accept()
		if err != nil {
			return err
		}
		go runProcess(context.Background(), c)
	}
}

func (s *Supervisor) open(ctx context.Context) (net.Conn, func(), error) {
	if s.Socket != "" {
		d := net.Dialer{Timeout: 3 * time.Second}
		c, err := d.DialContext(ctx, "unix", s.Socket)
		if err != nil {
			return nil, nil, err
		}
		return c, func() { _ = c.Close() }, nil
	}
	c, other := net.Pipe()
	done := make(chan struct{})
	go func() { defer close(done); _ = runProcess(ctx, other) }()
	return c, func() { _ = c.Close(); <-done }, nil
}
