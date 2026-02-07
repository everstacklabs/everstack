package sandbox

// SandboxConfig is parsed from an agent definition's config JSONB.
// Mirrors the pattern from tools.ParseSpawnConfig.
type SandboxConfig struct {
	Enabled        bool              `json:"enabled"`
	Image          string            `json:"image"`
	CPULimit       float64           `json:"cpu_limit"`
	MemoryMB       int64             `json:"memory_mb"`
	DiskMB         int64             `json:"disk_mb"`
	TimeoutSeconds int               `json:"timeout_seconds"`
	NetworkMode    string            `json:"network_mode"`
	AllowedHosts   []string          `json:"allowed_hosts"`
	EnvVars        map[string]string `json:"env_vars"`
	Tools          []string          `json:"tools"`
}

// DefaultSandboxConfig returns a SandboxConfig with safe defaults.
func DefaultSandboxConfig() SandboxConfig {
	return SandboxConfig{
		Enabled:        false,
		CPULimit:       1.0,
		MemoryMB:       512,
		DiskMB:         1024,
		TimeoutSeconds: 300,
		NetworkMode:    "deny",
	}
}

// ParseSandboxConfig extracts sandbox configuration from the agent config map.
func ParseSandboxConfig(config map[string]interface{}) SandboxConfig {
	cfg := DefaultSandboxConfig()
	if config == nil {
		return cfg
	}
	sandboxRaw, ok := config["sandbox"]
	if !ok {
		return cfg
	}
	sandboxMap, ok := sandboxRaw.(map[string]interface{})
	if !ok {
		return cfg
	}

	if enabled, ok := sandboxMap["enabled"].(bool); ok {
		cfg.Enabled = enabled
	}
	if image, ok := sandboxMap["image"].(string); ok && image != "" {
		cfg.Image = image
	}
	if cpu, ok := sandboxMap["cpu_limit"].(float64); ok && cpu > 0 && cpu <= 8 {
		cfg.CPULimit = cpu
	}
	if mem, ok := sandboxMap["memory_mb"].(float64); ok && mem >= 64 && mem <= 8192 {
		cfg.MemoryMB = int64(mem)
	}
	if disk, ok := sandboxMap["disk_mb"].(float64); ok && disk >= 64 && disk <= 10240 {
		cfg.DiskMB = int64(disk)
	}
	if timeout, ok := sandboxMap["timeout_seconds"].(float64); ok && timeout >= 30 && timeout <= 3600 {
		cfg.TimeoutSeconds = int(timeout)
	}
	if netMode, ok := sandboxMap["network_mode"].(string); ok {
		switch netMode {
		case "deny", "whitelist", "allow":
			cfg.NetworkMode = netMode
		}
	}
	if hosts, ok := sandboxMap["allowed_hosts"].([]interface{}); ok {
		for _, h := range hosts {
			if s, ok := h.(string); ok {
				cfg.AllowedHosts = append(cfg.AllowedHosts, s)
			}
		}
	}
	if envRaw, ok := sandboxMap["env_vars"].(map[string]interface{}); ok {
		cfg.EnvVars = make(map[string]string, len(envRaw))
		for k, v := range envRaw {
			if s, ok := v.(string); ok {
				cfg.EnvVars[k] = s
			}
		}
	}
	if tools, ok := sandboxMap["tools"].([]interface{}); ok {
		for _, t := range tools {
			if s, ok := t.(string); ok {
				cfg.Tools = append(cfg.Tools, s)
			}
		}
	}

	return cfg
}

// GlobalSandboxConfig is set at gateway startup level.
type GlobalSandboxConfig struct {
	Enabled                bool     `json:"enabled"`
	Backend                string   `json:"backend"`
	MaxSandboxes           int      `json:"max_sandboxes"`
	AllowedImages          []string `json:"allowed_images"`
	DefaultImage           string   `json:"default_image"`
	MaxCPU                 float64  `json:"max_cpu"`
	MaxMemoryMB            int64    `json:"max_memory_mb"`
	MaxDiskMB              int64    `json:"max_disk_mb"`
	MaxTimeoutSecs         int      `json:"max_timeout_seconds"`
	DefaultIdleRetentionSecs int    `json:"default_idle_retention_seconds"`
	MaxIdleRetentionSecs     int    `json:"max_idle_retention_seconds"`
}

// DefaultGlobalSandboxConfig returns global config with safe defaults.
func DefaultGlobalSandboxConfig() GlobalSandboxConfig {
	return GlobalSandboxConfig{
		Enabled:                  false,
		Backend:                  "docker",
		MaxSandboxes:             50,
		DefaultImage:             "everstack/sandbox:base",
		MaxCPU:                   4.0,
		MaxMemoryMB:              4096,
		MaxDiskMB:                4096,
		MaxTimeoutSecs:           3600,
		DefaultIdleRetentionSecs: 30 * 24 * 60 * 60,  // 30 days
		MaxIdleRetentionSecs:     365 * 24 * 60 * 60,  // 1 year
	}
}
