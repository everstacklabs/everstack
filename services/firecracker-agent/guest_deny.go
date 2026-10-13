package main

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/firecracker"
)

// guestDenyRecheck is how often the shared guest deny chains are
// re-detected and re-asserted. Matches the preflight re-check cadence.
// Every VM create also asserts them synchronously (and fails closed), so
// this loop only has to catch host firewall reloads and address changes
// between creates.
const guestDenyRecheck = 30 * time.Second

// maintainGuestDeny keeps the guest private-destination deny guard
// installed until ctx is done. See internal/sandbox/firecracker/guest_deny.go.
func maintainGuestDeny(ctx context.Context) {
	firecracker.MaintainGuestDeny(ctx, guestDenyRecheck)
}
