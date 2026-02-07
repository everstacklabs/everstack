// Package docker provides a Docker-based sandbox backend for long-lived containers.
package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/build"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	isolationdocker "github.com/everstacklabs/everstack/internal/functions/isolation/docker"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

// logEntry represents a single captured log line from exec or shell output.
type logEntry struct {
	Timestamp time.Time
	Stream    string // "stdout", "stderr", "system"
	Line      string
}

// sandboxLogs is a per-sandbox, thread-safe log buffer that captures output
// from exec and shell sessions (which Docker's container log driver cannot see).
type sandboxLogs struct {
	mu      sync.Mutex
	entries []logEntry
	size    int            // approximate byte count of stored entries
	subs    []chan logEntry // subscribers for Follow mode
	closed  bool
}

const maxLogBufferBytes = 1 << 20 // 1MB per sandbox

// append adds a log entry, evicting old entries if the buffer exceeds ~1MB.
func (sl *sandboxLogs) append(e logEntry) {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	if sl.closed {
		return
	}

	entrySize := len(e.Line) + len(e.Stream) + 40 // rough overhead
	sl.entries = append(sl.entries, e)
	sl.size += entrySize

	// Evict oldest entries when buffer exceeds limit
	for sl.size > maxLogBufferBytes && len(sl.entries) > 0 {
		old := sl.entries[0]
		sl.size -= len(old.Line) + len(old.Stream) + 40
		sl.entries = sl.entries[1:]
	}

	// Notify all followers
	for _, ch := range sl.subs {
		select {
		case ch <- e:
		default: // drop if subscriber is slow
		}
	}
}

// snapshot returns a copy of all current entries.
func (sl *sandboxLogs) snapshot(tail int) []logEntry {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	if tail > 0 && tail < len(sl.entries) {
		out := make([]logEntry, tail)
		copy(out, sl.entries[len(sl.entries)-tail:])
		return out
	}
	out := make([]logEntry, len(sl.entries))
	copy(out, sl.entries)
	return out
}

// subscribe returns a channel that receives new log entries.
func (sl *sandboxLogs) subscribe() chan logEntry {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	ch := make(chan logEntry, 64)
	if sl.closed {
		close(ch)
		return ch
	}
	sl.subs = append(sl.subs, ch)
	return ch
}

// unsubscribe removes a subscriber channel.
func (sl *sandboxLogs) unsubscribe(ch chan logEntry) {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	for i, sub := range sl.subs {
		if sub == ch {
			sl.subs = append(sl.subs[:i], sl.subs[i+1:]...)
			break
		}
	}
}

// close marks the log buffer as closed and closes all subscriber channels.
func (sl *sandboxLogs) close() {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	sl.closed = true
	for _, ch := range sl.subs {
		close(ch)
	}
	sl.subs = nil
}

// DockerBackend implements sandbox.Backend using long-lived Docker containers.
// Unlike the isolation Docker backend which creates ephemeral containers per call,
// this backend keeps containers running across multiple Exec/WriteFile/ReadFile operations.
type DockerBackend struct {
	client  *client.Client
	config  DockerConfig
	imageMu sync.Mutex // protects concurrent image builds
	logsMu  sync.RWMutex
	logs    map[string]*sandboxLogs // sandbox ID → log buffer
}

// DockerConfig holds configuration for the Docker sandbox backend.
type DockerConfig struct {
	Host        string // Docker host (auto-detect if empty)
	ImagePrefix string // e.g., "ghcr.io/everstack/sandbox"
	LabelPrefix string // e.g., "everstack.sandbox"
	AutoPull    bool
	AutoBuild   bool // Build from embedded Dockerfile if pull fails
}

// DefaultDockerConfig returns sensible defaults.
func DefaultDockerConfig() DockerConfig {
	return DockerConfig{
		ImagePrefix: "ghcr.io/everstack/sandbox",
		LabelPrefix: "everstack.sandbox",
		AutoPull:    true,
		AutoBuild:   true,
	}
}

// New creates a new Docker sandbox backend.
// Reuses Docker socket detection from the existing isolation package.
func New(cfg DockerConfig) (*DockerBackend, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	host := cfg.Host
	if host == "" {
		// Auto-detect Docker socket using the shared utility from isolation/docker
		paths := isolationdocker.CommonSocketPaths()
		for _, p := range paths {
			socketHost := "unix://" + p
			opts := []client.Opt{
				client.WithHost(socketHost),
				client.WithAPIVersionNegotiation(),
			}
			testCli, err := client.NewClientWithOpts(opts...)
			if err != nil {
				continue
			}
			if _, err := testCli.Ping(ctx); err != nil {
				testCli.Close()
				continue
			}
			testCli.Close()
			host = socketHost
			break
		}
		if host == "" {
			return nil, fmt.Errorf("docker sandbox: could not detect Docker socket")
		}
	}

	opts := []client.Opt{
		client.WithHost(host),
		client.WithAPIVersionNegotiation(),
	}
	cli, err := client.NewClientWithOpts(opts...)
	if err != nil {
		return nil, fmt.Errorf("docker sandbox: failed to create client: %w", err)
	}

	if _, err := cli.Ping(ctx); err != nil {
		cli.Close()
		return nil, fmt.Errorf("docker sandbox: failed to connect to Docker at %s: %w", host, err)
	}

	logger.WithFields("host", host).Info("docker_sandbox: connected to Docker")

	return &DockerBackend{client: cli, config: cfg, logs: make(map[string]*sandboxLogs)}, nil
}

func (b *DockerBackend) Name() string { return "docker" }

// getOrCreateLogs returns the log buffer for a sandbox, creating one if needed.
func (b *DockerBackend) getOrCreateLogs(id string) *sandboxLogs {
	b.logsMu.RLock()
	sl, ok := b.logs[id]
	b.logsMu.RUnlock()
	if ok {
		return sl
	}

	b.logsMu.Lock()
	defer b.logsMu.Unlock()
	if sl, ok := b.logs[id]; ok {
		return sl
	}
	sl = &sandboxLogs{}
	b.logs[id] = sl
	return sl
}

// Create provisions a new long-lived Docker container for the sandbox.
func (b *DockerBackend) Create(ctx context.Context, id string, config sandbox.InstanceConfig) (*sandbox.Instance, error) {
	imageName := config.Image
	if imageName == "" {
		imageName = b.config.ImagePrefix + ":base"
	}

	// Pull image if needed
	if b.config.AutoPull {
		if err := b.ensureImage(ctx, imageName); err != nil {
			return nil, fmt.Errorf("failed to ensure image %s: %w", imageName, err)
		}
	}

	// Build environment variables
	workDir := config.WorkDir
	if workDir == "" {
		workDir = "/workspace"
	}

	// Set HOME to the writable workspace so the shell can write history/profile
	// files without needing a tmpfs on /home/ubuntu.
	envSlice := []string{"HOME=" + workDir}
	for k, v := range config.EnvVars {
		envSlice = append(envSlice, fmt.Sprintf("%s=%s", k, v))
	}

	expiresAt := time.Now().Add(time.Duration(config.TimeoutSeconds) * time.Second)
	now := time.Now()

	containerConfig := &container.Config{
		Image:      imageName,
		Cmd:        []string{"sleep", "infinity"}, // Keep alive
		WorkingDir: workDir,
		Env:        envSlice,
		Labels: map[string]string{
			b.config.LabelPrefix + ".id":              id,
			b.config.LabelPrefix + ".session_id":      config.SessionID,
			b.config.LabelPrefix + ".tenant_id":       config.TenantID,
			b.config.LabelPrefix + ".expires_at":      expiresAt.Format(time.RFC3339),
			b.config.LabelPrefix + ".last_used_at":    now.Format(time.RFC3339),
			b.config.LabelPrefix + ".idle_retention":  fmt.Sprintf("%d", config.TimeoutSeconds),
		},
	}

	networkMode := "none"
	switch config.NetworkMode {
	case sandbox.NetworkAllow:
		networkMode = "bridge"
	case sandbox.NetworkWhitelist:
		networkMode = "bridge" // iptables rules would be applied separately
	case sandbox.NetworkDeny:
		networkMode = "none"
	}

	hostConfig := &container.HostConfig{
		Resources: container.Resources{
			NanoCPUs: int64(config.CPULimit * 1e9),
			Memory:   config.MemoryMB * 1024 * 1024,
		},
		SecurityOpt:    []string{"no-new-privileges"},
		CapDrop:        []string{"ALL"},
		ReadonlyRootfs: true,
		Tmpfs: map[string]string{
			"/tmp":  fmt.Sprintf("rw,noexec,nosuid,size=%dm", 100),
			workDir: fmt.Sprintf("rw,noexec,nosuid,size=%dm,uid=1000,gid=1000", config.DiskMB),
			"/run":  "rw,noexec,nosuid,size=10m",
		},
		NetworkMode: container.NetworkMode(networkMode),
	}

	resp, err := b.client.ContainerCreate(ctx, containerConfig, hostConfig, nil, nil, id)
	if err != nil {
		// If a stale container with the same name exists (e.g. from a previous
		// server run), remove it and retry once.
		if strings.Contains(err.Error(), "Conflict") || strings.Contains(err.Error(), "already in use") {
			logger.WithFields("sandbox_id", id).
				Info("docker_sandbox: removing stale container before retry")
			_ = b.client.ContainerRemove(ctx, id, container.RemoveOptions{Force: true})
			resp, err = b.client.ContainerCreate(ctx, containerConfig, hostConfig, nil, nil, id)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to create container: %w", err)
		}
	}

	if err := b.client.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
		// Clean up created container
		_ = b.client.ContainerRemove(ctx, resp.ID, container.RemoveOptions{Force: true})
		return nil, fmt.Errorf("failed to start container: %w", err)
	}

	logger.WithFields("sandbox_id", id, "container_id", resp.ID[:12], "image", imageName).
		Info("docker_sandbox: container created and started")

	// Initialize the application-level log buffer for this sandbox
	sl := b.getOrCreateLogs(id)
	sl.append(logEntry{
		Timestamp: now,
		Stream:    "system",
		Line:      fmt.Sprintf("sandbox created (image=%s)", imageName),
	})

	return &sandbox.Instance{
		ID:          id,
		ContainerID: resp.ID,
		Status:      sandbox.StatusRunning,
		Config:      config,
		CreatedAt:   now,
		ExpiresAt:   expiresAt,
		LastUsedAt:  now,
		Backend:     "docker",
	}, nil
}

// Exec runs a command inside the running container.
func (b *DockerBackend) Exec(ctx context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	start := time.Now()

	timeout := req.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	workDir := req.WorkDir
	if workDir == "" {
		workDir = "/workspace"
	}

	var envSlice []string
	for k, v := range req.Env {
		envSlice = append(envSlice, fmt.Sprintf("%s=%s", k, v))
	}

	execConfig := container.ExecOptions{
		Cmd:          req.Command,
		WorkingDir:   workDir,
		AttachStdout: true,
		AttachStderr: true,
		Env:          envSlice,
	}

	execResp, err := b.client.ContainerExecCreate(execCtx, id, execConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create exec: %w", err)
	}

	attachResp, err := b.client.ContainerExecAttach(execCtx, execResp.ID, container.ExecAttachOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to attach exec: %w", err)
	}
	defer attachResp.Close()

	// Read stdout and stderr
	var stdout, stderr bytes.Buffer
	_, err = stdcopy.StdCopy(&stdout, &stderr, attachResp.Reader)
	if err != nil && err != io.EOF {
		// Context cancellation means timeout
		if execCtx.Err() != nil {
			return &sandbox.ExecResult{
				ExitCode:   -1,
				Stdout:     truncateOutput(stdout.String()),
				Stderr:     truncateOutput(stderr.String()),
				DurationMs: time.Since(start).Milliseconds(),
				TimedOut:   true,
			}, nil
		}
		return nil, fmt.Errorf("failed to read exec output: %w", err)
	}

	// Get exit code
	inspectResp, err := b.client.ContainerExecInspect(execCtx, execResp.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect exec: %w", err)
	}

	// Capture exec output into the application log buffer
	sl := b.getOrCreateLogs(id)
	now := time.Now()
	cmdStr := strings.Join(req.Command, " ")
	sl.append(logEntry{Timestamp: now, Stream: "system", Line: fmt.Sprintf("$ %s", cmdStr)})
	if s := stdout.String(); s != "" {
		for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
			sl.append(logEntry{Timestamp: now, Stream: "stdout", Line: line})
		}
	}
	if s := stderr.String(); s != "" {
		for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
			sl.append(logEntry{Timestamp: now, Stream: "stderr", Line: line})
		}
	}

	return &sandbox.ExecResult{
		ExitCode:   inspectResp.ExitCode,
		Stdout:     truncateOutput(stdout.String()),
		Stderr:     truncateOutput(stderr.String()),
		DurationMs: time.Since(start).Milliseconds(),
		TimedOut:   false,
	}, nil
}

// WriteFile writes content to a path inside the container using exec.
// We use exec+tee instead of CopyToContainer because the Docker copy API
// doesn't work reliably with read-only rootfs + tmpfs mounts.
func (b *DockerBackend) WriteFile(ctx context.Context, id string, path string, content []byte) error {
	// Use base64 encoding to safely pass binary content through shell
	encoded := base64.StdEncoding.EncodeToString(content)

	// mkdir -p ensures parent directories exist — the writable tmpfs starts
	// empty so any nested path like /workspace/a/b/file.txt would fail without it.
	dir := filepath.Dir(path)
	execConfig := container.ExecOptions{
		Cmd:          []string{"sh", "-c", fmt.Sprintf("mkdir -p '%s' && echo '%s' | base64 -d > '%s'", dir, encoded, path)},
		AttachStdout: true,
		AttachStderr: true,
	}

	execResp, err := b.client.ContainerExecCreate(ctx, id, execConfig)
	if err != nil {
		return fmt.Errorf("failed to create exec: %w", err)
	}

	attachResp, err := b.client.ContainerExecAttach(ctx, execResp.ID, container.ExecAttachOptions{})
	if err != nil {
		return fmt.Errorf("failed to attach exec: %w", err)
	}
	defer attachResp.Close()

	// Read output to completion
	_, _ = io.Copy(io.Discard, attachResp.Reader)

	// Check exit code
	inspectResp, err := b.client.ContainerExecInspect(ctx, execResp.ID)
	if err != nil {
		return fmt.Errorf("failed to inspect exec: %w", err)
	}
	if inspectResp.ExitCode != 0 {
		return fmt.Errorf("write failed with exit code %d", inspectResp.ExitCode)
	}

	return nil
}

// ReadFile reads content from a path inside the container using the Docker copy API.
func (b *DockerBackend) ReadFile(ctx context.Context, id string, path string) ([]byte, error) {
	reader, _, err := b.client.CopyFromContainer(ctx, id, path)
	if err != nil {
		return nil, fmt.Errorf("failed to copy from container: %w", err)
	}
	defer reader.Close()

	tr := tar.NewReader(reader)
	if _, err := tr.Next(); err != nil {
		return nil, fmt.Errorf("failed to read tar header: %w", err)
	}

	// Cap file read at 1MB
	const maxSize = 1 << 20
	limited := io.LimitReader(tr, maxSize)
	content, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("failed to read file content: %w", err)
	}

	return content, nil
}

// ListFiles lists directory contents inside the container.
func (b *DockerBackend) ListFiles(ctx context.Context, id string, path string) ([]sandbox.FileInfo, error) {
	// Use exec to run ls -la
	result, err := b.Exec(ctx, id, sandbox.ExecRequest{
		Command: []string{"find", path, "-maxdepth", "1", "-printf", "%y %s %p\\n"},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list files: %w", err)
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("ls failed: %s", result.Stderr)
	}

	var files []sandbox.FileInfo
	for _, line := range strings.Split(strings.TrimSpace(result.Stdout), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 3)
		if len(parts) != 3 {
			continue
		}
		fileType := parts[0]
		filePath := parts[2]
		if filePath == path {
			continue // Skip the directory itself
		}
		var size int64
		fmt.Sscanf(parts[1], "%d", &size)
		files = append(files, sandbox.FileInfo{
			Name:  filepath.Base(filePath),
			Path:  filePath,
			Size:  size,
			IsDir: fileType == "d",
		})
	}

	return files, nil
}

// Destroy stops and removes the container.
func (b *DockerBackend) Destroy(ctx context.Context, id string) error {
	// Clean up the application log buffer
	b.logsMu.Lock()
	if sl, ok := b.logs[id]; ok {
		sl.close()
		delete(b.logs, id)
	}
	b.logsMu.Unlock()

	timeout := 5
	if err := b.client.ContainerStop(ctx, id, container.StopOptions{Timeout: &timeout}); err != nil {
		logger.WithFields("sandbox_id", id, "error", err.Error()).
			Debug("docker_sandbox: stop failed, forcing remove")
	}

	if err := b.client.ContainerRemove(ctx, id, container.RemoveOptions{Force: true}); err != nil {
		return fmt.Errorf("failed to remove container: %w", err)
	}

	logger.WithFields("sandbox_id", id).Debug("docker_sandbox: container destroyed")
	return nil
}

// Status returns the current state of a sandbox container.
func (b *DockerBackend) Status(ctx context.Context, id string) (*sandbox.Instance, error) {
	inspect, err := b.client.ContainerInspect(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect container: %w", err)
	}

	status := sandbox.StatusRunning
	if !inspect.State.Running {
		status = sandbox.StatusStopped
		if inspect.State.ExitCode != 0 {
			status = sandbox.StatusFailed
		}
	}

	return &sandbox.Instance{
		ID:          id,
		ContainerID: inspect.ID,
		Status:      status,
		Backend:     "docker",
	}, nil
}

// Healthy checks if the Docker daemon is reachable.
func (b *DockerBackend) Healthy(ctx context.Context) error {
	_, err := b.client.Ping(ctx)
	return err
}

func (b *DockerBackend) ensureImage(ctx context.Context, imageName string) error {
	// 1. Check local
	_, _, err := b.client.ImageInspectWithRaw(ctx, imageName)
	if err == nil {
		return nil
	}

	// 2. Try pull from registry
	logger.WithFields("image", imageName).Info("docker_sandbox: pulling image")
	reader, pullErr := b.client.ImagePull(ctx, imageName, image.PullOptions{})
	if pullErr == nil {
		defer reader.Close()
		_, _ = io.Copy(io.Discard, reader)
		return nil
	}
	logger.WithFields("image", imageName, "error", pullErr.Error()).
		Info("docker_sandbox: pull failed, will attempt local build")

	// 3. Build from embedded Dockerfile
	if !b.config.AutoBuild {
		return fmt.Errorf("image %s not found locally and pull failed: %w", imageName, pullErr)
	}
	return b.buildImage(ctx, imageName)
}

func (b *DockerBackend) buildImage(ctx context.Context, imageName string) error {
	b.imageMu.Lock()
	defer b.imageMu.Unlock()

	// Double-check: another goroutine may have built it while we waited
	_, _, err := b.client.ImageInspectWithRaw(ctx, imageName)
	if err == nil {
		return nil
	}

	logger.WithFields("image", imageName).
		Info("docker_sandbox: building image from embedded Dockerfile (this may take a few minutes)")

	// Create tar build context with embedded Dockerfile
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name: "Dockerfile",
		Mode: 0644,
		Size: int64(len(EmbeddedDockerfile)),
	}); err != nil {
		return fmt.Errorf("failed to create build context: %w", err)
	}
	if _, err := tw.Write(EmbeddedDockerfile); err != nil {
		return fmt.Errorf("failed to write Dockerfile to build context: %w", err)
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("failed to close build context: %w", err)
	}

	resp, err := b.client.ImageBuild(ctx, &buf, build.ImageBuildOptions{
		Dockerfile:  "Dockerfile",
		Tags:        []string{imageName},
		Remove:      true,
		ForceRemove: true,
	})
	if err != nil {
		return fmt.Errorf("failed to start image build: %w", err)
	}
	defer resp.Body.Close()

	// Stream build output to logs
	decoder := json.NewDecoder(resp.Body)
	for {
		var msg struct {
			Stream string `json:"stream"`
			Error  string `json:"error"`
		}
		if err := decoder.Decode(&msg); err != nil {
			if err == io.EOF {
				break
			}
			return fmt.Errorf("failed to read build output: %w", err)
		}
		if msg.Error != "" {
			return fmt.Errorf("image build failed: %s", msg.Error)
		}
		if msg.Stream != "" {
			logger.WithFields("image", imageName).
				Debug("docker_sandbox: build: " + strings.TrimSpace(msg.Stream))
		}
	}

	logger.WithFields("image", imageName).Info("docker_sandbox: image built successfully")
	return nil
}

// Logs returns a stream of sandbox logs captured from exec and shell output.
// Docker's ContainerLogs API only captures PID 1 (sleep infinity) output, which
// is always empty. Instead we stream from the application-level log buffer.
func (b *DockerBackend) Logs(ctx context.Context, id string, opts sandbox.LogsOptions) (io.ReadCloser, error) {
	sl := b.getOrCreateLogs(id)

	pr, pw := io.Pipe()

	go func() {
		defer pw.Close()

		// Write existing entries (tail)
		entries := sl.snapshot(opts.Tail)
		for _, e := range entries {
			if !opts.Since.IsZero() && e.Timestamp.Before(opts.Since) {
				continue
			}
			line := b.formatLogEntry(e, opts.Timestamps)
			if _, err := pw.Write([]byte(line + "\n")); err != nil {
				return
			}
		}

		if !opts.Follow {
			return
		}

		// Subscribe for new entries
		ch := sl.subscribe()
		defer sl.unsubscribe(ch)

		for {
			select {
			case <-ctx.Done():
				return
			case e, ok := <-ch:
				if !ok {
					return // log buffer closed (sandbox destroyed)
				}
				line := b.formatLogEntry(e, opts.Timestamps)
				if _, err := pw.Write([]byte(line + "\n")); err != nil {
					return
				}
			}
		}
	}()

	return pr, nil
}

// formatLogEntry formats a log entry as a single line, optionally with timestamps.
func (b *DockerBackend) formatLogEntry(e logEntry, timestamps bool) string {
	if timestamps {
		return fmt.Sprintf("%s [%s] %s", e.Timestamp.Format(time.RFC3339Nano), e.Stream, e.Line)
	}
	return fmt.Sprintf("[%s] %s", e.Stream, e.Line)
}

// Stats returns a one-shot resource usage snapshot for a container.
func (b *DockerBackend) Stats(ctx context.Context, id string) (*sandbox.ContainerStats, error) {
	resp, err := b.client.ContainerStats(ctx, id, false)
	if err != nil {
		return nil, fmt.Errorf("failed to get container stats: %w", err)
	}
	defer resp.Body.Close()

	var raw struct {
		CPUStats struct {
			CPUUsage struct {
				TotalUsage int64 `json:"total_usage"`
			} `json:"cpu_usage"`
			SystemCPUUsage int64 `json:"system_cpu_usage"`
			OnlineCPUs     int   `json:"online_cpus"`
		} `json:"cpu_stats"`
		PreCPUStats struct {
			CPUUsage struct {
				TotalUsage int64 `json:"total_usage"`
			} `json:"cpu_usage"`
			SystemCPUUsage int64 `json:"system_cpu_usage"`
		} `json:"precpu_stats"`
		MemoryStats struct {
			Usage int64 `json:"usage"`
			Limit int64 `json:"limit"`
		} `json:"memory_stats"`
		Networks map[string]struct {
			RxBytes int64 `json:"rx_bytes"`
			TxBytes int64 `json:"tx_bytes"`
		} `json:"networks"`
		BlkioStats struct {
			IOServiceBytesRecursive []struct {
				Op    string `json:"op"`
				Value int64  `json:"value"`
			} `json:"io_service_bytes_recursive"`
		} `json:"blkio_stats"`
		PIDs struct {
			Current int `json:"current"`
		} `json:"pids_stats"`
	}

	decoder := json.NewDecoder(resp.Body)
	if err := decoder.Decode(&raw); err != nil {
		return nil, fmt.Errorf("failed to decode container stats: %w", err)
	}

	// Calculate CPU percentage
	cpuDelta := float64(raw.CPUStats.CPUUsage.TotalUsage - raw.PreCPUStats.CPUUsage.TotalUsage)
	systemDelta := float64(raw.CPUStats.SystemCPUUsage - raw.PreCPUStats.SystemCPUUsage)
	var cpuPercent float64
	if systemDelta > 0 && cpuDelta > 0 {
		cpuPercent = (cpuDelta / systemDelta) * float64(raw.CPUStats.OnlineCPUs) * 100.0
	}

	// Memory
	memPercent := 0.0
	if raw.MemoryStats.Limit > 0 {
		memPercent = float64(raw.MemoryStats.Usage) / float64(raw.MemoryStats.Limit) * 100.0
	}

	// Network totals
	var rxBytes, txBytes int64
	for _, net := range raw.Networks {
		rxBytes += net.RxBytes
		txBytes += net.TxBytes
	}

	// Block I/O
	var blockRead, blockWrite int64
	for _, entry := range raw.BlkioStats.IOServiceBytesRecursive {
		switch entry.Op {
		case "read", "Read":
			blockRead += entry.Value
		case "write", "Write":
			blockWrite += entry.Value
		}
	}

	return &sandbox.ContainerStats{
		CPUPercent:     cpuPercent,
		MemoryUsage:    raw.MemoryStats.Usage,
		MemoryLimit:    raw.MemoryStats.Limit,
		MemoryPercent:  memPercent,
		NetworkRxBytes: rxBytes,
		NetworkTxBytes: txBytes,
		BlockRead:      blockRead,
		BlockWrite:     blockWrite,
		PIDs:           raw.PIDs.Current,
		Timestamp:      time.Now(),
	}, nil
}

// shellConn wraps a Docker HijackedResponse so that reads go through the
// buffered reader (which may contain data read-ahead during the HTTP upgrade)
// while writes go directly to the underlying connection.
type shellConn struct {
	reader io.Reader
	writer io.Writer
	closer io.Closer
}

func (c *shellConn) Read(p []byte) (int, error)  { return c.reader.Read(p) }
func (c *shellConn) Write(p []byte) (int, error) { return c.writer.Write(p) }
func (c *shellConn) Close() error                { return c.closer.Close() }

// logTeeWriter is an io.Writer that captures written data line-by-line into the
// sandbox log buffer. Used to tee shell output for the Logs tab.
type logTeeWriter struct {
	sl  *sandboxLogs
	buf []byte
}

func (w *logTeeWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		idx := bytes.IndexByte(w.buf, '\n')
		if idx < 0 {
			// Flush partial lines longer than 4KB to avoid unbounded buffering
			if len(w.buf) > 4096 {
				w.sl.append(logEntry{Timestamp: time.Now(), Stream: "stdout", Line: string(w.buf)})
				w.buf = w.buf[:0]
			}
			break
		}
		line := string(w.buf[:idx])
		w.buf = w.buf[idx+1:]
		w.sl.append(logEntry{Timestamp: time.Now(), Stream: "stdout", Line: line})
	}
	return len(p), nil
}

// Shell opens an interactive TTY shell session inside the container.
func (b *DockerBackend) Shell(ctx context.Context, id string, cmd []string) (*sandbox.ShellSession, error) {
	if len(cmd) == 0 {
		cmd = []string{"/bin/sh"}
	}

	execConfig := container.ExecOptions{
		Cmd:          cmd,
		Env:          []string{"TERM=xterm"},
		Tty:          true,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
	}

	execResp, err := b.client.ContainerExecCreate(ctx, id, execConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create exec for shell: %w", err)
	}

	attachResp, err := b.client.ContainerExecAttach(ctx, execResp.ID, container.ExecAttachOptions{Tty: true})
	if err != nil {
		return nil, fmt.Errorf("failed to attach exec for shell: %w", err)
	}

	// Tee shell output into the application log buffer so it appears in the Logs tab.
	sl := b.getOrCreateLogs(id)
	sl.append(logEntry{Timestamp: time.Now(), Stream: "system", Line: "shell session started"})
	teeW := &logTeeWriter{sl: sl}
	teeReader := io.TeeReader(attachResp.Reader, teeW)

	// Use attachResp.Reader for reads — it's a *bufio.Reader that may already
	// contain data buffered during the HTTP upgrade handshake (shell prompt, etc.).
	// Writing goes directly to the raw Conn.
	return &sandbox.ShellSession{
		Conn: &shellConn{
			reader: teeReader,
			writer: attachResp.Conn,
			closer: attachResp.Conn,
		},
		Resize: func(rows, cols uint16) error {
			return b.client.ContainerExecResize(ctx, execResp.ID, container.ResizeOptions{
				Height: uint(rows),
				Width:  uint(cols),
			})
		},
	}, nil
}

// List returns all running sandbox containers known to Docker.
// Used on startup to rediscover containers from a previous run.
func (b *DockerBackend) List(ctx context.Context) ([]*sandbox.Instance, error) {
	listCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	containers, err := b.client.ContainerList(listCtx, container.ListOptions{
		Filters: filters.NewArgs(
			filters.Arg("label", b.config.LabelPrefix+".id"),
			filters.Arg("status", "running"),
		),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list sandbox containers: %w", err)
	}

	var instances []*sandbox.Instance
	for _, c := range containers {
		id := c.Labels[b.config.LabelPrefix+".id"]
		sessionID := c.Labels[b.config.LabelPrefix+".session_id"]
		tenantID := c.Labels[b.config.LabelPrefix+".tenant_id"]
		expiresAtStr := c.Labels[b.config.LabelPrefix+".expires_at"]
		lastUsedAtStr := c.Labels[b.config.LabelPrefix+".last_used_at"]
		idleRetentionStr := c.Labels[b.config.LabelPrefix+".idle_retention"]

		if id == "" || sessionID == "" {
			continue
		}

		var expiresAt time.Time
		if expiresAtStr != "" {
			if parsed, err := time.Parse(time.RFC3339, expiresAtStr); err == nil {
				expiresAt = parsed
			}
		}

		var lastUsedAt time.Time
		if lastUsedAtStr != "" {
			if parsed, err := time.Parse(time.RFC3339, lastUsedAtStr); err == nil {
				lastUsedAt = parsed
			}
		}

		var idleRetentionSecs int
		if idleRetentionStr != "" {
			fmt.Sscanf(idleRetentionStr, "%d", &idleRetentionSecs)
		}

		instances = append(instances, &sandbox.Instance{
			ID:          id,
			ContainerID: c.ID,
			Status:      sandbox.StatusRunning,
			Config: sandbox.InstanceConfig{
				SessionID: sessionID,
				TenantID:  tenantID,
				Image:     c.Image,
			},
			CreatedAt:         time.Unix(c.Created, 0),
			ExpiresAt:         expiresAt,
			LastUsedAt:        lastUsedAt,
			IdleRetentionSecs: idleRetentionSecs,
			Backend:           "docker",
		})
	}

	return instances, nil
}

// truncateOutput caps output at 1MB to prevent memory exhaustion.
func truncateOutput(s string) string {
	const maxLen = 1 << 20 // 1MB
	if len(s) > maxLen {
		return s[:maxLen] + "\n... (output truncated at 1MB)"
	}
	return s
}
