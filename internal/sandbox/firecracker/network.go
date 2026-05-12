package firecracker

import (
	"fmt"
	"math/rand"
	"os/exec"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/egress"
)

// NetworkConfig holds the network configuration for a Firecracker VM.
type NetworkConfig struct {
	TapDevice    string
	HostIP       string
	HostIface    string
	GuestIP      string
	GuestMAC     string
	SubnetMask   string
	AllowedHosts []string
	DNSServers   []string
	Mode         sandbox.NetworkMode

	// DNSProxy runs on the host TAP IP and gates DNS resolution for the
	// guest in whitelist mode. Nil for allow/deny modes. We keep a handle
	// so CleanupNetwork can stop it when the VM is torn down.
	DNSProxy *egress.DNSProxy
}

// GuestResolvers returns the list of nameservers the guest should write into
// /etc/resolv.conf. In whitelist mode this is the host TAP IP (so DNS flows
// through the per-VM proxy and gets gated against the allowlist); in other
// modes the guest talks directly to the configured upstream resolvers.
func (c *NetworkConfig) GuestResolvers() []string {
	if c == nil {
		return nil
	}
	if c.Mode == sandbox.NetworkWhitelist {
		return []string{c.HostIP}
	}
	return c.DNSServers
}

// SetupNetwork creates a TAP device and configures iptables for the VM.
func SetupNetwork(vmID string, mode sandbox.NetworkMode, allowedHosts []string, dnsServers []string) (*NetworkConfig, error) {
	if len(dnsServers) == 0 {
		dnsServers = []string{"8.8.8.8", "1.1.1.1"}
	}
	hostIface := defaultOutboundInterface()

	// Generate unique TAP device name (max 15 chars for IFNAMSIZ)
	tapName := fmt.Sprintf("tap-%s", vmID)
	if len(tapName) > 15 {
		tapName = tapName[:15]
	}

	// Allocate subnet: 10.0.{random}.0/30
	subnet := rand.Intn(254) + 1
	hostIP := fmt.Sprintf("10.0.%d.1", subnet)
	guestIP := fmt.Sprintf("10.0.%d.2", subnet)
	guestMAC := generateMAC()

	cfg := &NetworkConfig{
		TapDevice:    tapName,
		HostIP:       hostIP,
		HostIface:    hostIface,
		GuestIP:      guestIP,
		GuestMAC:     guestMAC,
		SubnetMask:   "/30",
		AllowedHosts: allowedHosts,
		DNSServers:   dnsServers,
		Mode:         mode,
	}

	// Create TAP device
	if err := runCmd("ip", "tuntap", "add", tapName, "mode", "tap"); err != nil {
		return nil, fmt.Errorf("failed to create TAP device: %w", err)
	}

	// Assign IP
	if err := runCmd("ip", "addr", "add", hostIP+"/30", "dev", tapName); err != nil {
		cleanupTap(tapName)
		return nil, fmt.Errorf("failed to assign IP: %w", err)
	}

	// Bring up
	if err := runCmd("ip", "link", "set", tapName, "up"); err != nil {
		cleanupTap(tapName)
		return nil, fmt.Errorf("failed to bring up TAP: %w", err)
	}

	// Ensure the host forwards packets between the TAP interface and its
	// outbound interface. This is usually enabled on Kubernetes nodes, but dev
	// Firecracker hosts are often plain VMs where the kernel default is off.
	if err := runCmd("sysctl", "-w", "net.ipv4.ip_forward=1"); err != nil {
		cleanupTap(tapName)
		return nil, fmt.Errorf("failed to enable IPv4 forwarding: %w", err)
	}

	// Start the per-VM DNS proxy before iptables so the host is ready to
	// answer queries the moment the guest comes up. Whitelist mode only —
	// allow/deny don't need it.
	if mode == sandbox.NetworkWhitelist {
		proxy, err := startWhitelistDNSProxy(vmID, hostIP, allowedHosts, dnsServers)
		if err != nil {
			cleanupTap(tapName)
			return nil, fmt.Errorf("failed to start DNS proxy: %w", err)
		}
		cfg.DNSProxy = proxy
	}

	// Configure iptables based on network mode
	if err := configureIptables(cfg); err != nil {
		if cfg.DNSProxy != nil {
			cfg.DNSProxy.Stop()
		}
		cleanupTap(tapName)
		return nil, fmt.Errorf("failed to configure iptables: %w", err)
	}

	return cfg, nil
}

// startWhitelistDNSProxy spins up an egress DNSProxy bound to the host TAP IP
// on port 53. The guest is configured (via /etc/resolv.conf) to send all DNS
// queries here; we enforce the allowlist by returning NXDOMAIN for non-matching
// names. Upstream resolution for matches uses the configured dnsServers.
func startWhitelistDNSProxy(vmID, hostIP string, allowedHosts, dnsServers []string) (*egress.DNSProxy, error) {
	upstream := make([]string, 0, len(dnsServers))
	for _, s := range dnsServers {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !strings.Contains(s, ":") {
			s = s + ":53"
		}
		upstream = append(upstream, s)
	}

	proxy := egress.NewDNSProxy(egress.DNSProxyConfig{
		AllowedHosts: allowedHosts,
		Upstream:     upstream,
		ListenAddr:   hostIP + ":53",
		SandboxID:    vmID,
	})

	errCh := make(chan error, 1)
	go func() {
		if err := proxy.Start(); err != nil {
			errCh <- err
		}
	}()

	// Give ListenAndServe a brief window to bind. If it errors immediately
	// (port in use, permission denied) we want to surface that to the
	// caller rather than discover it when the first DNS query hangs.
	select {
	case err := <-errCh:
		return nil, err
	case <-time.After(150 * time.Millisecond):
	}

	logger.WithFields("vm_id", vmID, "listen", hostIP+":53", "allowed_hosts", len(allowedHosts)).
		Info("firecracker_network: DNS proxy started for whitelist mode")
	return proxy, nil
}

// CleanupNetwork removes the TAP device and associated iptables rules.
func CleanupNetwork(cfg *NetworkConfig) {
	if cfg == nil {
		return
	}

	// Stop the per-VM DNS proxy before tearing down iptables — once the
	// FORWARD rules are gone the proxy can't service in-flight queries
	// anyway, and we want the listener socket closed before the next
	// VM tries to bind the same hostIP:53.
	if cfg.DNSProxy != nil {
		cfg.DNSProxy.Stop()
	}

	// Remove iptables rules
	cleanupIptables(cfg)

	// Remove TAP device
	cleanupTap(cfg.TapDevice)
}

// vmChainName returns the per-VM iptables chain name. All FORWARD rules for
// a given VM live inside this chain, and FORWARD jumps to it at position 1
// so CNI / default-DROP rules above us cannot preempt egress.
func vmChainName(tapDevice string) string {
	// iptables caps chain names at 28 chars; tap names are <=15, so
	// "EVS-<tap>" stays well under the limit.
	return "EVS-" + tapDevice
}

func configureIptables(cfg *NetworkConfig) error {
	if cfg.Mode == sandbox.NetworkDeny {
		return nil // no rules needed
	}

	chain := vmChainName(cfg.TapDevice)

	// Build the per-VM chain up front, then jump into it from FORWARD at
	// position 1. Doing the inner rules inside our own chain means we don't
	// have to fight for position against CNI rules that live in FORWORD —
	// they get one shot at a packet (the jump) and our chain owns the
	// decision from there.
	//
	// If a previous instance with the same TAP name crashed without cleanup,
	// the chain may already exist. Flushing first keeps us idempotent.
	_ = runCmd("iptables", "-F", chain)
	_ = runCmd("iptables", "-X", chain)
	if err := runCmd("iptables", "-N", chain); err != nil {
		return fmt.Errorf("create chain %s: %w", chain, err)
	}

	// Return traffic for established connections is always allowed (both
	// directions of an existing flow).
	if err := runCmd("iptables", "-A", chain,
		"-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"); err != nil {
		return err
	}

	switch cfg.Mode {
	case sandbox.NetworkAllow:
		// Unrestricted egress for the guest.
		if err := runCmd("iptables", "-A", chain, "-i", cfg.TapDevice, "-j", "ACCEPT"); err != nil {
			return err
		}

	case sandbox.NetworkWhitelist:
		// Whitelist mode is enforced at the DNS layer by the per-VM proxy
		// running on cfg.HostIP:53 (see startWhitelistDNSProxy). Non-allowed
		// names resolve to NXDOMAIN, so the guest cannot obtain an IP for a
		// blocked host through normal name resolution. Once a name resolves,
		// the resulting traffic is allowed through MASQUERADE. This matches
		// the threat model the Docker backend already implements via its
		// egress sidecar.
		//
		// The previous implementation tried `iptables -A FORWARD -d <hostname>`,
		// which only resolved the hostname once at rule-insertion time. CDN
		// rotations and wildcard entries silently failed and the trailing
		// DROP rule killed all egress — that was the user-visible bug.

		// Force the guest through the proxy: drop any DNS traffic that's
		// going somewhere other than our host IP, so a misconfigured guest
		// or a malicious one can't bypass the allowlist by hard-coding
		// 8.8.8.8. The proxy itself uses cfg.DNSServers as upstream from
		// the host network, so legitimate lookups still succeed.
		if err := runCmd("iptables", "-A", chain, "-i", cfg.TapDevice,
			"!", "-d", cfg.HostIP, "-p", "udp", "--dport", "53", "-j", "DROP"); err != nil {
			return err
		}
		if err := runCmd("iptables", "-A", chain, "-i", cfg.TapDevice,
			"!", "-d", cfg.HostIP, "-p", "tcp", "--dport", "53", "-j", "DROP"); err != nil {
			return err
		}

		// All other egress is allowed; the DNS layer is what limits which
		// hosts the guest can reach.
		if err := runCmd("iptables", "-A", chain, "-i", cfg.TapDevice, "-j", "ACCEPT"); err != nil {
			return err
		}

		// Accept DNS queries from the guest destined for the host TAP IP
		// (where our proxy listens). Inserted at position 1 of INPUT so a
		// stricter default policy can't block us.
		if err := runCmd("iptables", "-I", "INPUT", "1", "-i", cfg.TapDevice, "-d", cfg.HostIP,
			"-p", "udp", "--dport", "53", "-j", "ACCEPT"); err != nil {
			return err
		}
		if err := runCmd("iptables", "-I", "INPUT", "1", "-i", cfg.TapDevice, "-d", cfg.HostIP,
			"-p", "tcp", "--dport", "53", "-j", "ACCEPT"); err != nil {
			return err
		}

		if len(cfg.AllowedHosts) > 0 {
			logger.WithFields("tap", cfg.TapDevice, "allowed_hosts", len(cfg.AllowedHosts)).
				Debug("firecracker_network: whitelist gated at DNS proxy, allowing MASQUERADEd egress")
		}
	}

	// Jump into the per-VM chain at the very top of FORWARD for both
	// directions. Position 1 is essential — hosts running CNI (k3s/k8s,
	// flannel, calico) often have DROP rules above us, and `-A FORWARD`
	// would put our jumps at the bottom where they never see a packet.
	// That's why "allow" mode appeared to give no network despite the
	// MASQUERADE being in place.
	if err := runCmd("iptables", "-I", "FORWARD", "1", "-i", cfg.TapDevice, "-j", chain); err != nil {
		return err
	}
	if err := runCmd("iptables", "-I", "FORWARD", "1", "-o", cfg.TapDevice, "-j", chain); err != nil {
		return err
	}

	// Source-NAT for outbound traffic. Same logic — insert at the top of
	// POSTROUTING so we run before any CNI MASQUERADE that might rewrite
	// our packets onto a different interface than we expect.
	if err := runCmd("iptables", "-t", "nat", "-I", "POSTROUTING", "1",
		"-o", cfg.HostIface, "-s", cfg.GuestIP+"/32", "-j", "MASQUERADE"); err != nil {
		return err
	}

	return nil
}

func cleanupIptables(cfg *NetworkConfig) {
	if cfg.Mode == sandbox.NetworkDeny {
		return
	}

	chain := vmChainName(cfg.TapDevice)

	// Remove the FORWARD jumps before flushing the chain — iptables
	// refuses to delete a chain that's still referenced.
	_ = runCmd("iptables", "-D", "FORWARD", "-i", cfg.TapDevice, "-j", chain)
	_ = runCmd("iptables", "-D", "FORWARD", "-o", cfg.TapDevice, "-j", chain)

	if cfg.Mode == sandbox.NetworkWhitelist {
		_ = runCmd("iptables", "-D", "INPUT", "-i", cfg.TapDevice, "-d", cfg.HostIP,
			"-p", "udp", "--dport", "53", "-j", "ACCEPT")
		_ = runCmd("iptables", "-D", "INPUT", "-i", cfg.TapDevice, "-d", cfg.HostIP,
			"-p", "tcp", "--dport", "53", "-j", "ACCEPT")
	}

	_ = runCmd("iptables", "-t", "nat", "-D", "POSTROUTING",
		"-o", cfg.HostIface, "-s", cfg.GuestIP+"/32", "-j", "MASQUERADE")

	_ = runCmd("iptables", "-F", chain)
	_ = runCmd("iptables", "-X", chain)
}

func cleanupTap(tapName string) {
	_ = runCmd("ip", "link", "del", tapName)
}

func runCmd(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w (%s)", name, strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return nil
}

func defaultOutboundInterface() string {
	cmd := exec.Command("ip", "route", "show", "default")
	output, err := cmd.Output()
	if err != nil {
		return "eth0"
	}
	fields := strings.Fields(string(output))
	for i, f := range fields {
		if f == "dev" && i+1 < len(fields) {
			return fields[i+1]
		}
	}
	return "eth0"
}

func generateMAC() string {
	// Generate a locally administered unicast MAC address
	mac := make([]byte, 6)
	rand.Read(mac)
	mac[0] = (mac[0] & 0xFE) | 0x02 // Set locally administered, clear multicast
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
}
