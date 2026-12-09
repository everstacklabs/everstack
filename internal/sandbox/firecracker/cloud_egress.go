package firecracker

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/egress"
)

// Each table is replaced in one netlink transaction. This keeps the policy
// in force while fcagent recovers a running VM or rebuilds its iptables rules.
func cloudEgressMode(mode sandbox.NetworkMode) bool {
	return mode == sandbox.NetworkCloudRestricted || mode == sandbox.NetworkCloudInternet
}

func cloudTable(tap string) string {
	return "evs_" + strings.TrimPrefix(tap, "tap-")
}

func installCloudEgress(cfg *NetworkConfig) error {
	if !cloudEgressMode(cfg.Mode) {
		return nil
	}
	// No caller-controlled text goes into the nft program.
	if len(cfg.TapDevice) != 15 || !strings.HasPrefix(cfg.TapDevice, "tap-") || strings.Trim(cfg.TapDevice[4:], "0123456789abcdef") != "" || net.ParseIP(cfg.HostIP).To4() == nil {
		return fmt.Errorf("invalid Cloud egress interface or host address")
	}
	table := cloudTable(cfg.TapDevice)
	// Rules see the original destination before DNAT. Responses to an
	// inbound guest connection are allowed by the existing ingress policy.
	var b strings.Builder
	fmt.Fprintf(&b, "add table inet %s\ndelete table inet %s\ntable inet %s {\n", table, table, table)
	if cfg.Mode == sandbox.NetworkCloudRestricted {
		b.WriteString("set destinations { type ipv4_addr; flags timeout; size 4096; }\n")
	}
	b.WriteString("chain prerouting { type filter hook prerouting priority -140; policy accept;\n")
	fmt.Fprintf(&b, "iifname != %q return\n", cfg.TapDevice)
	b.WriteString("meta nfproto ipv6 counter drop\n")
	b.WriteString("limit rate over 12500 kbytes/second burst 512 kbytes counter drop\n")
	b.WriteString("ct direction reply return\n")
	b.WriteString("tcp dport 25 counter drop\n")
	b.WriteString("ct state new limit rate over 100/second burst 200 packets counter drop\n")
	if cfg.Mode == sandbox.NetworkCloudRestricted {
		fmt.Fprintf(&b, "ip daddr %s meta l4proto { udp, tcp } th dport 53 return\n", cfg.HostIP)
		b.WriteString("ct state established return\nip daddr @destinations return\ncounter drop\n")
	}
	b.WriteString("}\n}\n")
	return applyNFT(b.String())
}

func applyNFT(program string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nft", "-f", "-")
	cmd.Stdin = strings.NewReader(program)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("apply sandbox egress policy: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func cloudDNSGrants(vmID string) func([]egress.AddressGrant) error {
	table := cloudTable(tapNameForVM(vmID))
	// Bound host subprocesses even when the guest issues concurrent queries.
	slots := make(chan struct{}, 4)
	return func(grants []egress.AddressGrant) error {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-time.After(250 * time.Millisecond):
			return fmt.Errorf("DNS address updater busy")
		}
		var b strings.Builder
		for _, grant := range grants {
			ip := grant.Address.String()
			ttl := max(300, min(grant.TTL, 86400))
			// Replace atomically so repeated queries renew the existing timeout.
			fmt.Fprintf(&b, "add element inet %s destinations { %s }\ndelete element inet %s destinations { %s }\nadd element inet %s destinations { %s timeout %ds }\n", table, ip, table, ip, table, ip, ttl)
		}
		return applyNFT(b.String())
	}
}
