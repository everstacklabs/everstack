package firecracker

import (
	"fmt"
	"math/rand"
	"os/exec"
	"strings"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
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

	// Configure iptables based on network mode
	if err := configureIptables(cfg); err != nil {
		cleanupTap(tapName)
		return nil, fmt.Errorf("failed to configure iptables: %w", err)
	}

	return cfg, nil
}

// CleanupNetwork removes the TAP device and associated iptables rules.
func CleanupNetwork(cfg *NetworkConfig) {
	if cfg == nil {
		return
	}

	// Remove iptables rules
	cleanupIptables(cfg)

	// Remove TAP device
	cleanupTap(cfg.TapDevice)
}

func configureIptables(cfg *NetworkConfig) error {
	switch cfg.Mode {
	case sandbox.NetworkAllow:
		// Allow all outbound, enable NAT
		if err := runCmd("iptables", "-t", "nat", "-A", "POSTROUTING",
			"-o", cfg.HostIface, "-s", cfg.GuestIP+"/32", "-j", "MASQUERADE"); err != nil {
			return err
		}
		if err := runCmd("iptables", "-A", "FORWARD", "-o", cfg.TapDevice,
			"-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"); err != nil {
			return err
		}
		return runCmd("iptables", "-A", "FORWARD", "-i", cfg.TapDevice, "-j", "ACCEPT")

	case sandbox.NetworkWhitelist:
		// Allow only specific hosts
		if err := runCmd("iptables", "-t", "nat", "-A", "POSTROUTING",
			"-o", cfg.HostIface, "-s", cfg.GuestIP+"/32", "-j", "MASQUERADE"); err != nil {
			return err
		}
		if err := runCmd("iptables", "-A", "FORWARD", "-o", cfg.TapDevice,
			"-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"); err != nil {
			return err
		}

		// Allow DNS traffic (UDP+TCP port 53) to configured nameservers so
		// hostname-based whitelist entries and package installs can resolve.
		for _, dns := range cfg.DNSServers {
			_ = runCmd("iptables", "-A", "FORWARD", "-i", cfg.TapDevice, "-d", dns, "-p", "udp", "--dport", "53", "-j", "ACCEPT")
			_ = runCmd("iptables", "-A", "FORWARD", "-i", cfg.TapDevice, "-d", dns, "-p", "tcp", "--dport", "53", "-j", "ACCEPT")
		}

		for _, host := range cfg.AllowedHosts {
			if err := runCmd("iptables", "-A", "FORWARD",
				"-i", cfg.TapDevice, "-d", host, "-j", "ACCEPT"); err != nil {
				logger.WithFields("host", host, "error", err.Error()).
					Warn("firecracker_network: failed to add whitelist rule")
			}
		}

		// Drop everything else from this interface
		return runCmd("iptables", "-A", "FORWARD", "-i", cfg.TapDevice, "-j", "DROP")

	default: // NetworkDeny - no rules needed, no NAT
		return nil
	}
}

func cleanupIptables(cfg *NetworkConfig) {
	switch cfg.Mode {
	case sandbox.NetworkAllow:
		_ = runCmd("iptables", "-t", "nat", "-D", "POSTROUTING",
			"-o", cfg.HostIface, "-s", cfg.GuestIP+"/32", "-j", "MASQUERADE")
		_ = runCmd("iptables", "-D", "FORWARD", "-o", cfg.TapDevice,
			"-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT")
		_ = runCmd("iptables", "-D", "FORWARD", "-i", cfg.TapDevice, "-j", "ACCEPT")

	case sandbox.NetworkWhitelist:
		_ = runCmd("iptables", "-t", "nat", "-D", "POSTROUTING",
			"-o", cfg.HostIface, "-s", cfg.GuestIP+"/32", "-j", "MASQUERADE")
		_ = runCmd("iptables", "-D", "FORWARD", "-o", cfg.TapDevice,
			"-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT")
		for _, dns := range cfg.DNSServers {
			_ = runCmd("iptables", "-D", "FORWARD", "-i", cfg.TapDevice, "-d", dns, "-p", "udp", "--dport", "53", "-j", "ACCEPT")
			_ = runCmd("iptables", "-D", "FORWARD", "-i", cfg.TapDevice, "-d", dns, "-p", "tcp", "--dport", "53", "-j", "ACCEPT")
		}
		for _, host := range cfg.AllowedHosts {
			_ = runCmd("iptables", "-D", "FORWARD",
				"-i", cfg.TapDevice, "-d", host, "-j", "ACCEPT")
		}
		_ = runCmd("iptables", "-D", "FORWARD", "-i", cfg.TapDevice, "-j", "DROP")
	}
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
