package firecracker

import (
	"context"
	"errors"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

// Join through the host-only vsock channel after the guest has an address.
// The regular exec/log paths must never see the credential. The guest's
// Tailscale CLI consumes the key on stdin and the daemon never inherits it.
func joinGuestTailnet(ctx context.Context, vm *MicroVM, id, key string) error {
	if vm.Vsock == nil {
		return errors.New("tailnet setup requires the guest vsock agent")
	}
	const join = `set -eu
key=$SANDBOX_TAILSCALE_AUTH_KEY
unset SANDBOX_TAILSCALE_AUTH_KEY
command -v tailscale >/dev/null && command -v tailscaled >/dev/null || exit 127
if [ ! -S /var/run/tailscale/tailscaled.sock ]; then
  tailscaled --tun=userspace-networking --socks5-server=localhost:1055 --outbound-http-proxy-listen=localhost:1055 </dev/null >/dev/null 2>&1 &
  i=0
  until [ -S /var/run/tailscale/tailscaled.sock ]; do
    i=$((i+1))
    [ "$i" -lt 50 ] || exit 1
    sleep 0.1
  done
fi
printf '%s' "$key" | tailscale up --auth-key=file:/dev/stdin --hostname="$1" --accept-routes --timeout=30s >/dev/null 2>&1`
	result, err := vm.Vsock.Exec(ctx, ExecCommand{Command: []string{"sh", "-ec", join, "sh", "everstack-" + tapNameForVM(id)[4:]}, Env: map[string]string{sandbox.TailscaleKeyEnv: key}, TimeoutMS: 40000})
	if err != nil || result == nil || result.ExitCode != 0 || result.TimedOut {
		return errors.New("customer tailnet setup failed; verify the guest image includes Tailscale and the enrollment key is valid")
	}
	return nil
}
