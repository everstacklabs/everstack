package firecracker

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// subnetAlloc tracks the 10.0.<n>.0/30 third-octets currently in use
// by running VMs on this host. Replaces the old `rand.Intn(254)+1`
// allocator that had no collision check at all — under any non-trivial
// load that scheme eventually picked the same subnet twice, broke
// `ip addr add` for the second VM, and surfaced as "the sandbox
// randomly has no network."
//
// Range is intentionally just /16 inside RFC1918 10.0.0.0/16, sliced
// into /30 (4 addresses, 2 usable: host TAP and guest). 254 subnets
// per host is more than the practical cap for Firecracker density on
// a single node (memory budget is usually the limit well below that),
// so exhaustion is informational rather than load-bearing.
var (
	subnetAllocMu sync.Mutex
	subnetInUse   = map[int]struct{}{}
	// subnetCursor advances on each allocation so consecutive VMs land
	// on consecutive subnets — easier for operators tailing iptables
	// rules than the random scatter we had before. Wraps modulo 254.
	subnetCursor int
)

// ErrSubnetsExhausted is returned by AllocateSubnet when all 254
// per-host slots are in use. Surfaced upward so the CreateVM path
// can reject cleanly with a 503-shaped error instead of corrupting
// the network state of an existing VM.
var ErrSubnetsExhausted = fmt.Errorf("firecracker: no free /30 subnets in 10.0.0.0/16 (max 254 per host)")

// AllocateSubnet returns the lowest free third-octet in [1, 254] and
// records it as in-use. The caller must call ReleaseSubnet on VM
// teardown OR call ReserveSubnet during recovery to seed an existing
// claim — otherwise the slot leaks until the agent process exits.
func AllocateSubnet() (int, error) {
	subnetAllocMu.Lock()
	defer subnetAllocMu.Unlock()

	// Probe up to 254 positions starting at the cursor so contiguous
	// allocations stay contiguous after a series of releases.
	for attempt := 0; attempt < 254; attempt++ {
		candidate := ((subnetCursor + attempt) % 254) + 1
		if _, taken := subnetInUse[candidate]; !taken {
			subnetInUse[candidate] = struct{}{}
			subnetCursor = candidate
			return candidate, nil
		}
	}
	return 0, ErrSubnetsExhausted
}

// ReleaseSubnet marks a subnet as free for reuse. Idempotent —
// releasing an unallocated subnet is not an error.
func ReleaseSubnet(n int) {
	if n <= 0 || n > 254 {
		return
	}
	subnetAllocMu.Lock()
	delete(subnetInUse, n)
	subnetAllocMu.Unlock()
}

// ReserveSubnet claims a specific subnet, returning an error if it's
// already in use. Used by recovery to repopulate the allocator from
// persisted NetworkConfig — without this, the recovered VM's subnet
// would be invisible to the allocator and a future Allocate could
// hand the same slot to a new VM.
func ReserveSubnet(n int) error {
	if n <= 0 || n > 254 {
		return fmt.Errorf("firecracker: subnet %d out of range [1, 254]", n)
	}
	subnetAllocMu.Lock()
	defer subnetAllocMu.Unlock()
	if _, taken := subnetInUse[n]; taken {
		return fmt.Errorf("firecracker: subnet 10.0.%d.0/30 already in use", n)
	}
	subnetInUse[n] = struct{}{}
	return nil
}

// subnetFromHostIP parses the third octet of a "10.0.<n>.1" host IP
// so recovery can pass it to ReserveSubnet without re-deriving the
// allocation scheme from the IP format.
func subnetFromHostIP(hostIP string) (int, error) {
	parts := strings.Split(hostIP, ".")
	if len(parts) != 4 || parts[0] != "10" || parts[1] != "0" {
		return 0, fmt.Errorf("firecracker: hostIP %q does not match 10.0.<n>.1", hostIP)
	}
	n, err := strconv.Atoi(parts[2])
	if err != nil {
		return 0, fmt.Errorf("firecracker: hostIP %q has non-numeric third octet: %w", hostIP, err)
	}
	return n, nil
}
