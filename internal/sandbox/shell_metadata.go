package sandbox

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// ShellCaller is populated at the authenticated transport boundary.
type ShellCaller struct {
	Transport    string
	UserID       string
	CredentialID string
	PeerIP       string
}

type shellCallerKey struct{}

// WithShellCaller associates verified transport metadata with a shell attachment.
func WithShellCaller(ctx context.Context, caller ShellCaller) context.Context {
	return context.WithValue(ctx, shellCallerKey{}, caller)
}

func (m *SandboxManager) observeShell(ctx context.Context, inst *Instance, sessionID string, sess *ShellSession) {
	caller, _ := ctx.Value(shellCallerKey{}).(ShellCaller)
	if !m.cloudAuditMetadata.Load() {
		message := "Shell session opened"
		if caller.Transport == "ssh" {
			message = "Shell session opened (SSH)"
		}
		m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventShellOpen, message, nil, nil, "")
		return
	}
	attachment := uuid.NewString()
	m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventShellOpen, "Shell session opened", map[string]interface{}{
		"attachment_id": attachment,
		"reattached":    sess.Reattached,
		"transport":     caller.Transport,
		"user_id":       caller.UserID,
		"credential_id": caller.CredentialID,
		"peer_ip":       caller.PeerIP,
	}, nil, "")
	if sess.Conn == nil {
		return
	}
	started := time.Now()
	sess.Conn = &shellTrafficConn{ReadWriteCloser: sess.Conn, finished: func(in, out int64) {
		duration := time.Since(started).Milliseconds()
		m.recordEvent(inst.ID, sessionID, inst.Config.TenantID, EventShellClose, "Shell session closed", map[string]interface{}{"attachment_id": attachment, "bytes_in": in, "bytes_out": out}, &duration, "")
	}}
}

type shellTrafficConn struct {
	io.ReadWriteCloser
	in, out  atomic.Int64
	once     sync.Once
	closeErr error
	finished func(in, out int64)
}

func (c *shellTrafficConn) Read(p []byte) (int, error) {
	n, err := c.ReadWriteCloser.Read(p)
	c.out.Add(int64(n))
	return n, err
}
func (c *shellTrafficConn) Write(p []byte) (int, error) {
	n, err := c.ReadWriteCloser.Write(p)
	c.in.Add(int64(n))
	return n, err
}
func (c *shellTrafficConn) Close() error {
	c.once.Do(func() {
		c.closeErr = c.ReadWriteCloser.Close()
		c.finished(c.in.Load(), c.out.Load())
	})
	return c.closeErr
}
