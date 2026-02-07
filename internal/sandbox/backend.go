package sandbox

import (
	"context"
	"io"
	"time"
)

// Status represents the lifecycle state of a sandbox instance.
type Status string

const (
	StatusPending Status = "pending"
	StatusRunning Status = "running"
	StatusStopped Status = "stopped"
	StatusFailed  Status = "failed"
)

// NetworkMode controls network access from within the sandbox.
type NetworkMode string

const (
	NetworkDeny      NetworkMode = "deny"
	NetworkWhitelist NetworkMode = "whitelist"
	NetworkAllow     NetworkMode = "allow"
)

// Backend defines the stateful sandbox interface.
// Unlike isolation.Backend (fire-and-forget execution), sandbox.Backend
// manages long-lived environments that persist across multiple operations
// within a session.
type Backend interface {
	// Name returns the backend identifier (e.g. "docker", "firecracker").
	Name() string
	// Create provisions a new long-lived sandbox. The container/VM stays running.
	Create(ctx context.Context, id string, config InstanceConfig) (*Instance, error)
	// Exec runs a command inside a running sandbox.
	Exec(ctx context.Context, id string, cmd ExecRequest) (*ExecResult, error)
	// WriteFile writes content to a path inside the sandbox.
	WriteFile(ctx context.Context, id string, path string, content []byte) error
	// ReadFile reads content from a path inside the sandbox.
	ReadFile(ctx context.Context, id string, path string) ([]byte, error)
	// ListFiles lists directory contents inside the sandbox.
	ListFiles(ctx context.Context, id string, path string) ([]FileInfo, error)
	// Destroy tears down the sandbox and releases all resources.
	Destroy(ctx context.Context, id string) error
	// Status returns the current sandbox state.
	Status(ctx context.Context, id string) (*Instance, error)
	// Healthy checks if the backend is operational.
	Healthy(ctx context.Context) error
	// Logs returns a stream of container/VM logs.
	Logs(ctx context.Context, id string, opts LogsOptions) (io.ReadCloser, error)
	// Stats returns a one-shot container/VM resource usage snapshot.
	Stats(ctx context.Context, id string) (*ContainerStats, error)
	// Shell opens an interactive shell session inside the sandbox.
	Shell(ctx context.Context, id string, cmd []string) (*ShellSession, error)
	// List returns all sandbox instances known to the backend (for discovery on restart).
	List(ctx context.Context) ([]*Instance, error)
}

// InstanceConfig defines the resource limits and settings for a sandbox.
type InstanceConfig struct {
	Image          string            `json:"image"`
	CPULimit       float64           `json:"cpu_limit"`
	MemoryMB       int64             `json:"memory_mb"`
	DiskMB         int64             `json:"disk_mb"`
	TimeoutSeconds int               `json:"timeout_seconds"`
	NetworkMode    NetworkMode       `json:"network_mode"`
	AllowedHosts   []string          `json:"allowed_hosts,omitempty"`
	EnvVars        map[string]string `json:"env_vars,omitempty"`
	WorkDir        string            `json:"work_dir"`
	TenantID       string            `json:"tenant_id"`
	SessionID      string            `json:"session_id"`
}

// Instance represents a running sandbox environment.
type Instance struct {
	ID                string         `json:"id"`
	ContainerID       string         `json:"container_id"`
	Status            Status         `json:"status"`
	Config            InstanceConfig `json:"config"`
	CreatedAt         time.Time      `json:"created_at"`
	ExpiresAt         time.Time      `json:"expires_at"`
	LastUsedAt        time.Time      `json:"last_used_at"`
	IdleRetentionSecs int            `json:"idle_retention_secs"`
	Backend           string         `json:"backend"`
}

// ExecRequest defines a command to run inside a sandbox.
type ExecRequest struct {
	Command []string          `json:"command"`
	WorkDir string            `json:"work_dir,omitempty"`
	Timeout time.Duration     `json:"timeout"`
	Env     map[string]string `json:"env,omitempty"`
}

// ExecResult contains the output of a sandbox command execution.
type ExecResult struct {
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	DurationMs int64  `json:"duration_ms"`
	TimedOut   bool   `json:"timed_out"`
}

// LogsOptions controls log retrieval behavior.
type LogsOptions struct {
	Follow     bool
	Tail       int
	Since      time.Time
	Timestamps bool
}

// ContainerStats holds a point-in-time resource usage snapshot.
type ContainerStats struct {
	CPUPercent     float64   `json:"cpu_percent"`
	MemoryUsage    int64     `json:"memory_usage"`
	MemoryLimit    int64     `json:"memory_limit"`
	MemoryPercent  float64   `json:"memory_percent"`
	NetworkRxBytes int64     `json:"network_rx_bytes"`
	NetworkTxBytes int64     `json:"network_tx_bytes"`
	BlockRead      int64     `json:"block_read"`
	BlockWrite     int64     `json:"block_write"`
	PIDs           int       `json:"pids"`
	Timestamp      time.Time `json:"timestamp"`
}

// ShellSession represents an interactive shell attached to a sandbox.
type ShellSession struct {
	Conn   io.ReadWriteCloser
	Resize func(rows, cols uint16) error
}

// FileInfo describes a file or directory inside a sandbox.
type FileInfo struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	IsDir bool   `json:"is_dir"`
}
