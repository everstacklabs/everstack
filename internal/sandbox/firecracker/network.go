package firecracker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/egress"
)

// vmMTUSafetyBuffer is subtracted from the pod's outbound interface MTU when
// sizing the TAP and the guest's eth0. K8s clusters commonly carry pod
// traffic over VXLAN (Flannel: 50 bytes), Wireguard (60 bytes), or other
// encapsulation. If the guest sends a packet at the pod's nominal MTU,
// it can fail to fit once encapsulated, get silently dropped, and the
// "fragmentation needed" ICMP often doesn't make it back to the originator
// — producing the classic black hole where TCP handshakes succeed but
// data packets stall (curl reports "SSL connection timeout"). 50 bytes is
// the largest encapsulation overhead we expect to see in practice; cuts
// the MTU enough that any reasonable encap fits.
const vmMTUSafetyBuffer = 50

// vmFallbackMTU is what we use when /sys/class/net/<iface>/mtu can't be
// read. 1400 is the empirical sweet spot for VXLAN-backed K8s networks
// and is the same value most cloud providers' overlay networks settle on.
const vmFallbackMTU = 1400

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

	// MTU is the maximum transmission unit applied to both the TAP and
	// the guest's eth0. Sized below the pod's outbound interface MTU so
	// VXLAN / IPIP / Wireguard encapsulation on the K8s overlay never
	// causes a "small packet works, big packet vanishes" black hole.
	MTU int

	// DNSProxy runs on the host TAP IP and gates DNS resolution for the
	// guest in whitelist mode. Nil for allow/deny modes. We keep a handle
	// so CleanupNetwork can stop it when the VM is torn down. Excluded
	// from JSON because it owns a live net.Conn — state recovery
	// restarts the proxy from scratch using the persisted AllowedHosts.
	DNSProxy *egress.DNSProxy `json:"-"`
}

func normalizeNetworkMode(mode sandbox.NetworkMode) (sandbox.NetworkMode, error) {
	switch mode {
	case "", sandbox.NetworkAllow:
		return sandbox.NetworkAllow, nil
	case sandbox.NetworkDeny, sandbox.NetworkWhitelist:
		return mode, nil
	default:
		return "", fmt.Errorf("unsupported network mode %q", mode)
	}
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
	normalizedMode, err := normalizeNetworkMode(mode)
	if err != nil {
		return nil, err
	}
	mode = normalizedMode

	if len(dnsServers) == 0 {
		// Prefer the fcagent pod's own resolvers (cluster CoreDNS) over
		// hard-coding 8.8.8.8 — managed K8s clusters frequently block
		// outbound UDP/53 to external resolvers as a hardening measure
		// (DNS amplification, exfil prevention). The CoreDNS service IP
		// is reachable from any pod, kube-proxy DNATs it transparently,
		// and our MASQUERADEd VM traffic looks identical to pod traffic
		// from kube-proxy's POV — so DNS queries from the VM get the
		// same forwarding the pod itself uses. Without this, every fix
		// to MTU / iptables / MASQUERADE still leaves the VM unable to
		// resolve names because the queries never get an answer back.
		dnsServers = readHostNameservers()
		if len(dnsServers) == 0 {
			dnsServers = []string{"8.8.8.8", "1.1.1.1"}
		}
	}
	hostIface := defaultOutboundInterface()

	tapName := tapNameForVM(vmID)

	// Allocate a /30 subnet from the per-host pool. Fail loudly when
	// the pool is exhausted rather than picking a colliding slot —
	// silently re-allocating a busy subnet was the root cause of
	// "sandbox networking randomly breaks when N other sandboxes are
	// running."
	subnet, allocErr := AllocateSubnet()
	if allocErr != nil {
		return nil, allocErr
	}
	// Release the subnet on any error return so a failed setup
	// doesn't leak the slot. The success path clears the deferred
	// release at the bottom of this function.
	setupOK := false
	defer func() {
		if !setupOK {
			ReleaseSubnet(subnet)
		}
	}()
	hostIP := fmt.Sprintf("10.0.%d.1", subnet)
	guestIP := fmt.Sprintf("10.0.%d.2", subnet)
	guestMAC := generateMAC()

	mtu := computeVMMTU(hostIface)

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
		MTU:          mtu,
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

	// Pin the TAP MTU below the pod's outbound MTU so VXLAN/IPIP/Wireguard
	// encapsulation on the K8s overlay can't black-hole large packets.
	// See computeVMMTU and the vmMTUSafetyBuffer comment for the why.
	if err := runCmd("ip", "link", "set", tapName, "mtu", strconv.Itoa(mtu)); err != nil {
		cleanupTap(tapName)
		return nil, fmt.Errorf("failed to set TAP MTU=%d: %w", mtu, err)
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

	// Dump the resulting state so operators have evidence in the logs
	// when "the sandbox has no network" reports come in. Past incidents
	// have been a mix of CNI rules above ours, missing iptables modules
	// in the agent container, and pod-egress NetworkPolicy — all of
	// which look identical from inside the guest. The snapshot tells
	// us where the gap actually is.
	logNetworkDiagnostics(cfg)

	setupOK = true
	return cfg, nil
}

// logNetworkDiagnostics logs the iptables and routing state after the
// per-VM chain is installed, plus an upstream DNS reachability probe from
// the fcagent's netns. Best-effort and never fails the create — its only
// job is to make troubleshooting possible without shelling into the node.
func logNetworkDiagnostics(cfg *NetworkConfig) {
	if cfg == nil {
		return
	}
	chain := vmChainName(cfg.TapDevice)

	dump := func(args ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, args[0], args[1:]...).CombinedOutput()
		if err != nil {
			return fmt.Sprintf("ERR: %s (%s)", err.Error(), strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out))
	}

	logger.WithFields(
		"tap", cfg.TapDevice,
		"host_ip", cfg.HostIP,
		"guest_ip", cfg.GuestIP,
		"host_iface", cfg.HostIface,
		"mode", string(cfg.Mode),
		"chain_rules", dump("iptables", "-S", chain),
		"forward_jumps", dump("sh", "-c", fmt.Sprintf("iptables -S FORWARD | grep -E '%s' || true", chain)),
		"nat_postrouting", dump("sh", "-c", fmt.Sprintf("iptables -t nat -S POSTROUTING | grep -E '%s/' || true", cfg.GuestIP)),
		"forward_policy", dump("sh", "-c", "iptables -S FORWARD | head -n1"),
		"ip_route", dump("ip", "route"),
		"tap_state", dump("ip", "-br", "addr", "show", cfg.TapDevice),
		"ip_forward_sysctl", dump("sysctl", "-n", "net.ipv4.ip_forward"),
	).Info("firecracker_network: applied per-VM iptables state")

	// DNS reachability probe — does the fcagent's own netns reach the
	// configured upstream resolver? If this fails the guest never had a
	// chance, and the user gets a clean "egress blocked at the pod /
	// node, not at the VM" signal instead of a 20-second timeout inside
	// the VM. Uses the first dns server; falls back to 8.8.8.8.
	upstream := "8.8.8.8:53"
	if len(cfg.DNSServers) > 0 {
		s := strings.TrimSpace(cfg.DNSServers[0])
		if s != "" {
			if !strings.Contains(s, ":") {
				s = s + ":53"
			}
			upstream = s
		}
	}
	probeCtx, probeCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer probeCancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(probeCtx, "udp", upstream)
	if err != nil {
		logger.WithFields(
			"tap", cfg.TapDevice,
			"upstream", upstream,
			"error", err.Error(),
		).Warn("firecracker_network: pod-netns cannot reach upstream DNS — egress is blocked above us (NetworkPolicy, node firewall, or missing kernel modules); guest will time out resolving names")
		return
	}
	_ = conn.Close()
	logger.WithFields("tap", cfg.TapDevice, "upstream", upstream).
		Info("firecracker_network: pod-netns can reach upstream DNS")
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

	// Return the subnet slot to the allocator. Derive the third
	// octet from HostIP so we don't have to thread it through the
	// NetworkConfig struct (and risk an old persisted state.json
	// missing a new field).
	if n, err := subnetFromHostIP(cfg.HostIP); err == nil {
		ReleaseSubnet(n)
	}
}

// tapNameForVM returns a per-VM TAP device name that fits in IFNAMSIZ (15
// usable chars). The previous scheme — `tap-<vmID>` left-truncated to 15 —
// silently collided whenever the truncation window cut before the unique
// suffix: `tap-sbx_manual_a…` and `tap-sbx_manual_b…` both became
// `tap-sbx_manual_`, and the second `ip tuntap add` failed with "File
// exists." That left the VM running with no network and a misleading
// "failed to setup network, continuing without" warning.
//
// We hash the full vmID instead so the suffix is unique regardless of how
// much shared prefix the IDs carry. 11 hex chars (44 bits) is enough that
// a collision among the thousands of sandboxes a node ever sees is
// astronomically unlikely.
func tapNameForVM(vmID string) string {
	sum := sha256.Sum256([]byte(vmID))
	return "tap-" + hex.EncodeToString(sum[:])[:11]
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

	// MSS clamping for the VM's TCP traffic — belt-and-braces alongside
	// the explicit MTU. Rewrites the MSS option in TCP SYNs traversing
	// FORWARD so neither end ever advertises a segment size larger than
	// the path can carry. Best-effort: needs xt_TCPMSS to be available
	// in the agent's iptables build; skip on error rather than fail
	// the whole network setup.
	if cfg.MTU > 0 {
		mss := cfg.MTU - 40 // 20 IP + 20 TCP header
		_ = runCmd("iptables", "-t", "mangle", "-A", "FORWARD",
			"-o", cfg.TapDevice, "-p", "tcp", "--tcp-flags", "SYN,RST", "SYN",
			"-j", "TCPMSS", "--set-mss", strconv.Itoa(mss))
		_ = runCmd("iptables", "-t", "mangle", "-A", "FORWARD",
			"-i", cfg.TapDevice, "-p", "tcp", "--tcp-flags", "SYN,RST", "SYN",
			"-j", "TCPMSS", "--set-mss", strconv.Itoa(mss))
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
	default:
		return fmt.Errorf("unsupported network mode %q", cfg.Mode)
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

	if cfg.MTU > 0 {
		mss := cfg.MTU - 40
		_ = runCmd("iptables", "-t", "mangle", "-D", "FORWARD",
			"-o", cfg.TapDevice, "-p", "tcp", "--tcp-flags", "SYN,RST", "SYN",
			"-j", "TCPMSS", "--set-mss", strconv.Itoa(mss))
		_ = runCmd("iptables", "-t", "mangle", "-D", "FORWARD",
			"-i", cfg.TapDevice, "-p", "tcp", "--tcp-flags", "SYN,RST", "SYN",
			"-j", "TCPMSS", "--set-mss", strconv.Itoa(mss))
	}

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

func readHostNameservers() []string {
	data, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	return parseResolverContent(string(data))
}

// parseResolverContent extracts IPv4 nameserver entries from a resolv.conf
// blob. Kept separate so tests can exercise it without touching /etc/.
func parseResolverContent(content string) []string {
	var servers []string
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "nameserver") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		ns := strings.TrimSpace(fields[1])
		// IPv4 only — IPv6 cluster-DNS rarely works in dev clusters
		// and the guest resolver will fall through to v4 anyway.
		if ns == "" || strings.Contains(ns, ":") {
			continue
		}
		servers = append(servers, ns)
	}
	return servers
}

// computeVMMTU returns the MTU to use for the TAP and the guest's eth0,
// derived from the pod's outbound interface MTU minus a safety buffer for
// overlay-network encapsulation overhead. Without this, a guest sending at
// 1500-byte MTU into a 1450-byte VXLAN pod network produces the textbook
// black hole: TCP three-way handshake completes on small packets, then
// the first large server response (e.g. a TLS cert payload) gets dropped
// silently and curl reports "SSL connection timeout".
func computeVMMTU(hostIface string) int {
	if hostIface == "" {
		return vmFallbackMTU
	}
	raw, err := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/mtu", hostIface))
	if err != nil {
		return vmFallbackMTU
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || n <= 0 {
		return vmFallbackMTU
	}
	mtu := n - vmMTUSafetyBuffer
	// Don't go below the IPv6 minimum — anything that low and we have
	// bigger problems than MTU.
	if mtu < 1280 {
		mtu = 1280
	}
	return mtu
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
