package firecracker

import (
	"context"
	"encoding/json"
	"net"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
)

var _ sandbox.ReleaseTransport = (*FirecrackerBackend)(nil)

func (b *FirecrackerBackend) ReleaseTransportEnabled() bool { return true }

// Lock through connection establishment. A matching database row alone
// cannot tell us whether a runner has already recycled a sandbox ID.
func (b *FirecrackerBackend) withReleaseVM(ctx context.Context, t sandbox.ReleaseTarget, op func(*VsockClient) error) error {
	if !t.Valid() {
		return sandbox.ErrReleaseTarget
	}
	b.mu.RLock()
	vm := b.vms[t.SandboxID]
	b.mu.RUnlock()
	if vm == nil {
		return sandbox.ErrReleaseTarget
	}
	if err := vm.lockOperation(ctx); err != nil {
		return err
	}
	defer vm.operationMu.Unlock()
	b.mu.RLock()
	current := b.vms[t.SandboxID] == vm
	b.mu.RUnlock()
	if !current || vm.Config.TenantID != t.TenantID || vm.Config.OwnerRunID != t.OwnerRunID ||
		vm.Lifecycle.Load() != LifecycleHealthy || vm.Vsock == nil || ctx.Err() != nil {
		return sandbox.ErrReleaseTarget
	}
	return op(vm.Vsock)
}

func (b *FirecrackerBackend) InstallReleaseEnvironment(ctx context.Context, t sandbox.ReleaseTarget, env []byte) error {
	if len(env) > toolbox.MaxEnvironmentFile {
		return sandbox.ErrReleaseTarget
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return b.withReleaseVM(ctx, t, func(c *VsockClient) error {
		result, err := c.call(ctx, toolbox.MethodInstallReleaseEnvironment, toolbox.InstallReleaseEnvironmentRequest{ReleaseID: t.ReleaseID, Environment: env})
		// Guest errors and response bodies are never forwarded or logged.
		if err != nil || string(result) != `"ok"` {
			return sandbox.ErrReleaseTarget
		}
		return nil
	})
}

func (b *FirecrackerBackend) DialReleaseLink(ctx context.Context, t sandbox.ReleaseTarget, config []byte) (net.Conn, error) {
	if len(config) == 0 || len(config) > toolbox.MaxLinkConfig {
		return nil, sandbox.ErrReleaseTarget
	}
	var link net.Conn
	err := b.withReleaseVM(ctx, t, func(c *VsockClient) error {
		conn, err := c.connect(5 * time.Second)
		if err != nil {
			return sandbox.ErrReleaseTarget
		}
		defer func() {
			if link == nil {
				conn.Close()
			}
		}()
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		defer stop()
		if err = conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return err
		}
		// No trailing newline. The guest decodes one JSON object, sends
		// the acknowledgment, then immediately starts the SSH handshake.
		request, err := json.Marshal(rpcRequest{Method: toolbox.MethodReleaseLink, Params: toolbox.ReleaseLinkRequest{ReleaseID: t.ReleaseID, GuestConfig: config}})
		if err != nil {
			return sandbox.ErrReleaseTarget
		}
		if _, err = conn.Write(request); err != nil {
			return sandbox.ErrReleaseTarget
		}
		line, err := readLineUnbuffered(conn, 128)
		var response rpcResponse
		if err != nil || json.Unmarshal([]byte(line), &response) != nil || response.Error != "" || string(response.Result) != `"ok"` || ctx.Err() != nil {
			return sandbox.ErrReleaseTarget
		}
		if err = conn.SetDeadline(time.Time{}); err != nil {
			return err
		}
		link = conn
		return nil
	})
	return link, err
}
