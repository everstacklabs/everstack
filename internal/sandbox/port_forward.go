package sandbox

import (
	"errors"
	"fmt"
)

const (
	PortForwardMaxFrameSize = 32 * 1024
	PortNotListeningReason  = "SANDBOX_PORT_NOT_LISTENING"
)

// ErrPortForwardUnsupported is returned only when the runner declines a
// tunnel before ready, so the caller can use the existing DNAT mapping.
var ErrPortForwardUnsupported = errors.New("sandbox port forwarding unavailable on this runner")

// PortNotListeningError means that the guest agent could not connect to the app.
type PortNotListeningError struct {
	Port int
}

func (e *PortNotListeningError) Error() string {
	return fmt.Sprintf("nothing listening on port %d", e.Port)
}
