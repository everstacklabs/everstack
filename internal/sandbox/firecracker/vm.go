package firecracker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

// MicroVM represents a running Firecracker microVM instance.
type MicroVM struct {
	ID         string
	SocketPath string // Unix socket for Firecracker API
	Process    *os.Process
	VsockPath  string // Unix socket for vsock host-side
	RootfsPath string // Copy-on-write overlay of base rootfs
	Status     sandbox.Status
	Config     sandbox.InstanceConfig
	CreatedAt  time.Time
	ExpiresAt  time.Time
	VCPUs      int
	MemoryMB   int64
	Vsock      *VsockClient
	Network    *NetworkConfig
	workDir    string
}

// vmAPIClient wraps HTTP calls to the Firecracker REST API over a Unix socket.
type vmAPIClient struct {
	socketPath string
	httpClient *http.Client
}

func newVMAPIClient(socketPath string) *vmAPIClient {
	return &vmAPIClient{
		socketPath: socketPath,
		httpClient: &http.Client{
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return net.DialTimeout("unix", socketPath, 5*time.Second)
				},
			},
		},
	}
}

func (c *vmAPIClient) put(ctx context.Context, path string, body interface{}) error {
	return c.do(ctx, "PUT", path, body)
}

// patch sends a PATCH request to the Firecracker API. Used for VM
// state transitions (Paused/Resumed) and machine-config edits — the
// Firecracker spec uses PATCH for these so we can't reuse PUT.
func (c *vmAPIClient) patch(ctx context.Context, path string, body interface{}) error {
	return c.do(ctx, "PATCH", path, body)
}

func (c *vmAPIClient) do(ctx context.Context, method, path string, body interface{}) error {
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, strings.NewReader(string(data)))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("API call failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("API %s %s returned %d: %s", method, path, resp.StatusCode, bytes.TrimSpace(respBody))
	}
	return nil
}

// CreateVM creates a new Firecracker microVM with the given configuration.
func CreateVM(cfg FirecrackerConfig, id string, instanceCfg sandbox.InstanceConfig) (*MicroVM, error) {
	networkMode, err := normalizeNetworkMode(instanceCfg.NetworkMode)
	if err != nil {
		return nil, err
	}
	instanceCfg.NetworkMode = networkMode

	vmWorkDir := filepath.Join(cfg.WorkDir, id)
	if err := os.MkdirAll(vmWorkDir, 0750); err != nil {
		return nil, fmt.Errorf("failed to create VM work directory: %w", err)
	}

	socketPath := filepath.Join(vmWorkDir, "firecracker.sock")
	vsockPath := filepath.Join(vmWorkDir, "vsock.sock")

	// Clean leftover sockets from a prior failed create on the same
	// sandbox ID. Firecracker fails to bind --api-sock when the path
	// already exists, which then trips waitForSocket. The reconciler
	// retries every ~13s with the same ID/workdir, so without this
	// cleanup the second-and-subsequent attempts cascade-fail off
	// the corpse of the first.
	_ = os.Remove(socketPath)
	_ = os.Remove(vsockPath)

	// Create copy-on-write rootfs overlay
	rootfsPath, err := createRootfsOverlay(cfg.RootfsDir, vmWorkDir, instanceCfg.Image)
	if err != nil {
		return nil, fmt.Errorf("failed to create rootfs overlay: %w", err)
	}

	// Start Firecracker process
	cmd := exec.Command(cfg.BinaryPath,
		"--api-sock", socketPath,
		"--level", "Warning",
	)
	cmd.Dir = vmWorkDir

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("failed to start Firecracker: %w", err)
	}

	// killAndReap is the cleanup primitive every create-error path
	// MUST call instead of bare Process.Kill(). Without the Wait()
	// the kernel leaves a defunct entry in /proc, which the orphan
	// reaper then re-discovers every sweep and tries to "kill"
	// forever. cmd.Wait() is the only call that drops the zombie.
	killAndReap := func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}

	// Wait for socket to become available. 30s budget instead of the
	// original 5s because on the OVH dev cluster (k3s on a single
	// CCX33), firecracker startup is consistently overshooting 5s
	// under load — every create errors at the socket-not-ready check
	// and persistent troopers can't reprovision. The wait itself is
	// cheap (50ms poll on a unix socket), so the higher ceiling
	// only matters when the binary is actually slow.
	if err := waitForSocket(socketPath, 30*time.Second); err != nil {
		killAndReap()
		return nil, fmt.Errorf("Firecracker socket not ready: %w", err)
	}

	apiClient := newVMAPIClient(socketPath)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	vcpus := cfg.VM.VCPUs
	memoryMB := cfg.VM.MemoryMB
	if instanceCfg.CPULimit > 0 {
		vcpus = int(instanceCfg.CPULimit)
	}
	if instanceCfg.MemoryMB > 0 {
		memoryMB = instanceCfg.MemoryMB
	}
	// Firecracker requires vcpu_count to be 1 or an even number when SMT is
	// enabled on the host (which it almost always is). Round odd values >1
	// up to the next even number so fractional/odd InstanceConfig.CPULimit
	// values still produce a valid machine-config.
	if vcpus < 1 {
		vcpus = 1
	} else if vcpus > 1 && vcpus%2 != 0 {
		vcpus++
	}

	// Configure VM via Firecracker API
	if err := apiClient.put(ctx, "/machine-config", map[string]interface{}{
		"vcpu_count":   vcpus,
		"mem_size_mib": memoryMB,
	}); err != nil {
		killAndReap()
		return nil, fmt.Errorf("failed to configure machine: %w", err)
	}

	bootArgs := "console=ttyS0 reboot=k panic=1 pci=off"
	if err := apiClient.put(ctx, "/boot-source", map[string]interface{}{
		"kernel_image_path": cfg.KernelPath,
		"boot_args":         bootArgs,
	}); err != nil {
		killAndReap()
		return nil, fmt.Errorf("failed to configure boot source: %w", err)
	}

	if err := apiClient.put(ctx, "/drives/rootfs", map[string]interface{}{
		"drive_id":       "rootfs",
		"path_on_host":   rootfsPath,
		"is_root_device": true,
		"is_read_only":   false,
	}); err != nil {
		killAndReap()
		return nil, fmt.Errorf("failed to configure rootfs drive: %w", err)
	}

	// Configure vsock for host↔guest communication
	guestCID := allocateCID()
	if err := apiClient.put(ctx, "/vsock", map[string]interface{}{
		"guest_cid": guestCID,
		"uds_path":  vsockPath,
	}); err != nil {
		killAndReap()
		return nil, fmt.Errorf("failed to configure vsock: %w", err)
	}

	// Configure network if not denied
	var netCfg *NetworkConfig
	if instanceCfg.NetworkMode != sandbox.NetworkDeny {
		netCfg, err = SetupNetwork(id, instanceCfg.NetworkMode, instanceCfg.AllowedHosts, instanceCfg.DNSServers)
		if err != nil {
			killAndReap()
			return nil, fmt.Errorf("failed to setup network: %w", err)
		}
		if err := apiClient.put(ctx, "/network-interfaces/eth0", map[string]interface{}{
			"iface_id":      "eth0",
			"host_dev_name": netCfg.TapDevice,
			"guest_mac":     netCfg.GuestMAC,
		}); err != nil {
			CleanupNetwork(netCfg)
			killAndReap()
			return nil, fmt.Errorf("failed to attach network interface: %w", err)
		}
	}

	// Start the VM
	if err := apiClient.put(ctx, "/actions", map[string]interface{}{
		"action_type": "InstanceStart",
	}); err != nil {
		killAndReap()
		if netCfg != nil {
			CleanupNetwork(netCfg)
		}
		return nil, fmt.Errorf("failed to start VM: %w", err)
	}

	// Create vsock client and wait for guest agent readiness
	vsockClient := NewVsockClient(guestCID, vsockPath)
	if err := vsockClient.WaitReady(ctx, 10*time.Second); err != nil {
		killAndReap()
		if netCfg != nil {
			CleanupNetwork(netCfg)
		}
		return nil, fmt.Errorf("guest agent not ready: %w", err)
	}

	// Configure guest networking + run an end-to-end self-test before
	// surfacing the VM as ready. Firecracker VMs don't have DHCP, so the
	// guest network must be configured explicitly after boot. The probe
	// catches the failure modes that look healthy from the host side
	// (TAP up, iptables installed) but die inside the guest — typically
	// the DNS resolver writing the wrong nameserver, or a guest agent
	// race where eth0 is up but hasn't seen the route yet.
	//
	// One retry: transient vsock-write failures, kernel asking for a
	// moment between iface up and route insertion, that sort of thing.
	// Two attempts is enough to absorb those without masking a real bug.
	if netCfg != nil {
		var lastErr error
		for attempt := 1; attempt <= 2; attempt++ {
			lastErr = configureGuestNetwork(ctx, id, vsockClient, netCfg)
			if lastErr == nil {
				break
			}
			logger.WithFields("sandbox_id", id, "attempt", attempt, "error", lastErr.Error()).
				Warn("firecracker_vm: guest network self-test failed, retrying")
			// Small backoff before retry. Long enough for transient
			// kernel state to settle, short enough not to add real
			// latency to the cold-start path.
			time.Sleep(500 * time.Millisecond)
		}
		if lastErr != nil {
			killAndReap()
			CleanupNetwork(netCfg)
			return nil, fmt.Errorf("guest network self-test failed after retry: %w", lastErr)
		}
	}

	return &MicroVM{
		ID:         id,
		SocketPath: socketPath,
		Process:    cmd.Process,
		VsockPath:  vsockPath,
		RootfsPath: rootfsPath,
		Status:     sandbox.StatusRunning,
		Config:     instanceCfg,
		CreatedAt:  time.Now(),
		VCPUs:      vcpus,
		MemoryMB:   memoryMB,
		Vsock:      vsockClient,
		Network:    netCfg,
		workDir:    vmWorkDir,
	}, nil
}

// Destroy halts the VM and cleans up all resources.
func (vm *MicroVM) Destroy(ctx context.Context) error {
	vm.Status = sandbox.StatusStopped

	// Try graceful halt first
	apiClient := newVMAPIClient(vm.SocketPath)
	haltCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_ = apiClient.put(haltCtx, "/actions", map[string]interface{}{
		"action_type": "InstanceHalt",
	})

	// Kill the process if still running
	if vm.Process != nil {
		_ = vm.Process.Kill()
		_, _ = vm.Process.Wait()
	}

	// Clean up network
	if vm.Network != nil {
		CleanupNetwork(vm.Network)
	}

	// Clean up work directory
	if vm.workDir != "" {
		_ = os.RemoveAll(vm.workDir)
	}

	return nil
}

// createRootfsOverlay creates a copy-on-write rootfs for the VM.
//
// Rootfs file selection:
//  1. Parse the image tag (e.g. `ghcr.io/.../sandbox:node` → "node").
//  2. Try `<rootfsDir>/<tag>.ext4`.
//  3. If missing, fall back to `<rootfsDir>/base.ext4` so the sandbox
//     still boots — the per-template rootfs build pipeline lags the
//     template catalog, and erroring would silently downgrade UX (the
//     user sees "create failed" with no path to recovery).
//
// Tag identity stays on the row regardless of which file boots, so a
// later `node.ext4` drop on the host is a zero-code change.
func createRootfsOverlay(rootfsDir, vmWorkDir, imageName string) (string, error) {
	requestedTag := "base"
	if imageName != "" {
		if parts := strings.Split(imageName, ":"); len(parts) > 1 {
			requestedTag = parts[len(parts)-1]
		}
	}

	srcPath := filepath.Join(rootfsDir, requestedTag+".ext4")
	if _, err := os.Stat(srcPath); err != nil {
		// Per-template rootfs not on disk yet — fall back to base if
		// it exists. Log loudly so operators know the template isn't
		// fully baked.
		basePath := filepath.Join(rootfsDir, "base.ext4")
		if _, baseErr := os.Stat(basePath); baseErr != nil {
			return "", fmt.Errorf("rootfs not found: tried %s and %s", srcPath, basePath)
		}
		logger.WithFields(
			"requested_tag", requestedTag,
			"requested_path", srcPath,
			"fallback_path", basePath,
		).Warn("firecracker: per-template rootfs missing, booting from base.ext4")
		srcPath = basePath
	}

	// Per-VM rootfs copy. cloneRootfs runs the FICLONE →
	// copy_file_range → io.Copy fallback chain so the agent's RSS
	// stays flat regardless of rootfs size. The old os.ReadFile +
	// os.WriteFile path allocated the entire ext4 (default 2 GiB)
	// into the Go heap on every VM create — three concurrent creates
	// crossed the cgroup limit and OOMKilled the agent.
	dstPath := filepath.Join(vmWorkDir, "rootfs.ext4")
	method, err := cloneRootfs(srcPath, dstPath)
	if err != nil {
		return "", fmt.Errorf("failed to clone rootfs: %w", err)
	}
	logger.WithFields(
		"src", srcPath,
		"dst", dstPath,
		"method", method,
	).Debug("firecracker: rootfs cloned")

	return dstPath, nil
}

// waitForSocket waits for a Unix socket to become available.
func waitForSocket(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("unix", path, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("socket %s not available after %v", path, timeout)
}

// validateBinaryExists checks that the Firecracker binary is accessible.
func validateBinaryExists(path string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("binary not found: %s", path)
	}
	return nil
}

// validateKVMAccess checks that /dev/kvm is accessible.
func validateKVMAccess() error {
	if _, err := os.Stat("/dev/kvm"); err != nil {
		return fmt.Errorf("/dev/kvm not accessible: %w", err)
	}
	return nil
}

// cidCounter is a simple monotonic counter for guest CIDs.
// In production, use a proper allocator with persistence.
var cidCounter uint32 = 3 // Start at 3 (0, 1, 2 are reserved)

func allocateCID() uint32 {
	cidCounter++
	return cidCounter
}

// guestProbeHost is the canary the post-boot self-test resolves and
// connects to. Public anycast HTTP — no TLS so the probe doesn't depend
// on the guest having a usable cert store, and using HTTP (not just
// raw TCP) catches the case where the path completes the TCP handshake
// but the response gets black-holed (MTU bugs we've already eaten).
// Override with FCAGENT_PROBE_HOST.
var guestProbeHost = "1.1.1.1"

// guestProbeDNSName is what we ask getent to resolve as a DNS smoke test
// independent of the IP-only HTTP probe. A separate hostname so a
// successful DNS lookup proves the per-VM proxy is wired up, not just
// that the IP-only path works. Override with FCAGENT_PROBE_DNS_NAME.
var guestProbeDNSName = "cloudflare.com"

// configureGuestNetwork writes the guest's /etc/resolv.conf, configures
// eth0 + default route, then runs a DNS-and-HTTP self-test inside the
// guest via vsock. Returns nil only when both the network configuration
// applies and the probe passes — the caller treats failure as a hard
// "this VM is not usable" signal.
//
// Probe contents: getent resolves the canary hostname (proves DNS works
// end-to-end: guest → host TAP → DNS proxy → upstream), then wget
// connects to a known public IP on :80 (proves egress works). HTTP not
// HTTPS to avoid making the test depend on the guest's cert store; if
// the path is MTU-broken, even an HTTP response gets fragmented and
// fails, so we still catch the MTU class of bugs.
func configureGuestNetwork(ctx context.Context, sandboxID string, vsockClient *VsockClient, netCfg *NetworkConfig) error {
	// /etc/resolv.conf
	var resolv strings.Builder
	for _, ns := range netCfg.GuestResolvers() {
		resolv.WriteString("nameserver " + ns + "\n")
	}
	if err := vsockClient.WriteFile(ctx, "/etc/resolv.conf", []byte(resolv.String())); err != nil {
		return fmt.Errorf("write /etc/resolv.conf: %w", err)
	}

	// Pin the guest's eth0 MTU to the same value we put on the TAP so the
	// kernel inside the VM doesn't emit 1500-byte packets into an overlay
	// path that can only carry ~1450. Without this, TCP handshakes succeed
	// (small packets) but data transfer stalls (TLS cert response gets
	// black-holed). Curl reports this as "SSL connection timeout".
	mtu := netCfg.MTU
	if mtu <= 0 {
		mtu = 1400
	}
	netCmd := fmt.Sprintf(
		"ip addr add %s/30 dev eth0 && ip link set eth0 mtu %d && ip link set eth0 up && ip route add default via %s",
		netCfg.GuestIP, mtu, netCfg.HostIP,
	)
	if res, err := vsockClient.Exec(ctx, ExecCommand{
		ID:      "net-setup",
		Command: []string{"sh", "-c", netCmd},
		Timeout: 5000,
	}); err != nil {
		return fmt.Errorf("configure eth0: %w", err)
	} else if res != nil && res.ExitCode != 0 {
		// Tolerate "File exists" / "RTNETLINK answers: File exists" on
		// retry — the iface is already configured from the previous
		// attempt and the second ip-addr-add reports nonzero. As long
		// as the probe below passes, we're fine.
		if !strings.Contains(res.Stderr, "File exists") {
			return fmt.Errorf("configure eth0 nonzero exit %d: %s", res.ExitCode, strings.TrimSpace(res.Stderr))
		}
	}

	// Network self-test. Public probe targets are overridable for air-
	// gapped environments via env on the agent.
	probeHost := guestProbeHost
	if v := strings.TrimSpace(os.Getenv("FCAGENT_PROBE_HOST")); v != "" {
		probeHost = v
	}
	probeDNS := guestProbeDNSName
	if v := strings.TrimSpace(os.Getenv("FCAGENT_PROBE_DNS_NAME")); v != "" {
		probeDNS = v
	}

	// Two-part probe in a single shell so the result reflects both DNS
	// and TCP/HTTP working. getent uses the libc resolver path the rest
	// of the guest's userland will use, so success here proves the
	// proxy is reachable; wget against an IP proves egress works
	// independent of DNS. Combined exit nonzero ⇒ something is broken.
	probeCmd := fmt.Sprintf(
		"getent hosts %s >/dev/null 2>&1 && wget -T 5 -q --spider http://%s/",
		shellQuote(probeDNS), shellQuote(probeHost),
	)
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := vsockClient.Exec(probeCtx, ExecCommand{
		ID:      "net-probe",
		Command: []string{"sh", "-c", probeCmd},
		Timeout: 12000,
	})
	if err != nil {
		return fmt.Errorf("self-test exec: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		exitCode := -1
		stderr := ""
		if res != nil {
			exitCode = res.ExitCode
			stderr = strings.TrimSpace(res.Stderr)
		}
		logger.WithFields(
			"sandbox_id", sandboxID,
			"probe_dns", probeDNS,
			"probe_host", probeHost,
			"exit_code", exitCode,
			"stderr", stderr,
			"guest_ip", netCfg.GuestIP,
			"host_ip", netCfg.HostIP,
			"resolvers", netCfg.GuestResolvers(),
		).Warn("firecracker_vm: guest network self-test failed")
		return fmt.Errorf("probe exit=%d: %s", exitCode, stderr)
	}
	return nil
}

// shellQuote returns a single-quoted version of s safe to embed in a
// `sh -c` invocation. Doesn't need to be perfect — only used with our
// own probe constants, never user input — but cheap to be careful.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
