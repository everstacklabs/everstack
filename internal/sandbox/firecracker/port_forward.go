package firecracker

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

var (
	ErrPortForwardNoGuestIP = errors.New("sandbox has no guest IP")
	ErrPortForwardOldGuest  = errors.New("guest agent does not support port forwarding")
)

// OpenPortForward connects to the in-guest agent for the VM that owns id.
func (b *FirecrackerBackend) OpenPortForward(ctx context.Context, id string, port int) (net.Conn, error) {
	b.mu.RLock()
	vm, ok := b.vms[id]
	b.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("VM not found for sandbox %s", id)
	}
	if vm.Network == nil || vm.Network.GuestIP == "" {
		return nil, ErrPortForwardNoGuestIP
	}
	address := net.JoinHostPort(vm.Network.GuestIP, guestAgentHTTPPort)
	return openPortForwardWS(ctx, address, vm.AgentToken, port)
}

func openPortForwardWS(ctx context.Context, address, token string, port int) (net.Conn, error) {
	// Leave time for the guest's own five-second TCP dial and its HTTP reply.
	dialCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	ws, resp, err := dialGuestAgentWS(dialCtx, address, "/forward", "port="+strconv.Itoa(port), token)
	if err != nil {
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusNotFound, http.StatusUnauthorized:
				// 404: an agent without /forward. 401: an agent that never
				// received its bearer. Both predate the tunnel; use DNAT.
				return nil, ErrPortForwardOldGuest
			case http.StatusBadGateway:
				return nil, &sandbox.PortNotListeningError{Port: port}
			}
		}
		return nil, fmt.Errorf("open guest port forward: %w", err)
	}
	return &guestPortConn{Conn: websocket.NetConn(ctx, ws, websocket.MessageBinary), ws: ws}, nil
}

type guestPortConn struct {
	net.Conn
	ws *websocket.Conn
}

func (c *guestPortConn) Close() error {
	// Stream cancellation must release a blocked WebSocket read or write
	// immediately, including when the guest is no longer responsive.
	_ = c.ws.CloseNow()
	return c.Conn.Close()
}
