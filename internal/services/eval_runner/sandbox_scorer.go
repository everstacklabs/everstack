package eval_runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

// CodeScorerInput is the JSON payload written to stdin of the scorer script.
type CodeScorerInput struct {
	Input          interface{} `json:"input"`
	Output         interface{} `json:"output"`
	ExpectedOutput interface{} `json:"expected_output"`
	Context        string      `json:"context"`
	Metadata       interface{} `json:"metadata"`
}

// SandboxScorer delegates code scoring to isolated sandboxes.
type SandboxScorer struct {
	manager *sandbox.SandboxManager

	mu       sync.Mutex
	sessions map[string]bool // sessionID -> created
}

// NewSandboxScorer creates a new sandbox scorer.
func NewSandboxScorer(manager *sandbox.SandboxManager) *SandboxScorer {
	return &SandboxScorer{
		manager:  manager,
		sessions: make(map[string]bool),
	}
}

// ScoreInSandbox runs user code in a tenant-owned sandbox.
func (s *SandboxScorer) ScoreInSandbox(ctx context.Context, namespace, tenantID string, cfg ScoreConfig, input CodeScorerInput) (*ScoreResult, error) {
	sessionID := fmt.Sprintf("eval-%s-%s", namespace, cfg.ID)

	if err := s.ensureSandbox(ctx, sessionID, tenantID, cfg); err != nil {
		return nil, fmt.Errorf("sandbox setup failed: %w", err)
	}

	return s.runCodeInSandbox(ctx, sessionID, cfg, input)
}

func (s *SandboxScorer) ensureSandbox(ctx context.Context, sessionID, tenantID string, cfg ScoreConfig) error {
	s.mu.Lock()
	created := s.sessions[sessionID]
	s.mu.Unlock()

	if created {
		return s.manager.CheckAgentTarget(ctx, tenantID, sandbox.AgentTarget{SessionID: sessionID})
	}

	sbxCfg := sandbox.SandboxConfig{
		Enabled:        true,
		Image:          defaultSandboxImage(cfg.ScorerLanguage),
		CPULimit:       1,
		MemoryMB:       512,
		TimeoutSeconds: 60,
		// Scorers only need stdin and stdout. Deny outbound traffic entirely
		// so a gateway without an allowlist proxy can run them offline.
		NetworkMode: string(sandbox.NetworkDeny),
		Name:        sessionID,
	}

	_, err := s.manager.GetOrCreate(sandbox.WithAgentSandbox(ctx), sessionID, tenantID, sbxCfg)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.sessions[sessionID] = true
	s.mu.Unlock()

	return nil
}

func (s *SandboxScorer) runCodeInSandbox(ctx context.Context, sessionID string, cfg ScoreConfig, input CodeScorerInput) (*ScoreResult, error) {
	inputJSON, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal input: %w", err)
	}

	lang := strings.ToLower(cfg.ScorerLanguage)
	// Use positional arguments. The shell must never interpret scorer source
	// or JSON, and echo would consume backslash escapes in user data.
	var command string
	switch lang {
	case "python":
		command = `printf '%s' "$1" | python3 -c "$2"`
	case "javascript", "js":
		command = `printf '%s' "$1" | node -e "$2"`
	case "typescript", "ts":
		command = `printf '%s' "$2" > /tmp/scorer.cts && printf '%s' "$1" | node --experimental-strip-types /tmp/scorer.cts`
	default:
		return nil, fmt.Errorf("unsupported sandbox language: %s", lang)
	}
	cmd := []string{"sh", "-c", command, "scorer", string(inputJSON), cfg.ScorerCode}
	result, err := s.manager.Exec(sandbox.WithAgentSandbox(ctx), sessionID, sandbox.ExecRequest{
		Command: cmd,
		Timeout: 30 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("sandbox exec failed: %w", err)
	}
	if result.ExitCode != 0 {
		stderr := result.Stderr
		if len(stderr) > 500 {
			stderr = stderr[:500] + "..."
		}
		return nil, fmt.Errorf("code scorer exited %d: %s", result.ExitCode, stderr)
	}

	output := strings.TrimSpace(result.Stdout)
	if output == "" {
		return nil, fmt.Errorf("code scorer produced no output")
	}

	value, reason, err := parseScoreResponse(output, cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to parse sandbox scorer output: %w", err)
	}

	return &ScoreResult{
		Name:   cfg.Name,
		Value:  value,
		Reason: reason,
	}, nil
}

// DestroyRunSandboxes cleans up all sandboxes for a given run.
func (s *SandboxScorer) DestroyRunSandboxes(ctx context.Context, runID string) {
	prefix := fmt.Sprintf("eval-%s-", runID)
	if err := s.manager.DestroyBySessionPrefix(sandbox.WithAgentSandbox(ctx), prefix); err != nil {
		logger.WithFields("eval_run_id", runID).WithError(err).Warn("eval_runner: sandbox prefix cleanup failed")
	}

	s.mu.Lock()
	for sid := range s.sessions {
		if strings.HasPrefix(sid, prefix) {
			delete(s.sessions, sid)
		}
	}
	s.mu.Unlock()
}

func defaultSandboxImage(language string) string {
	switch strings.ToLower(language) {
	case "python":
		return "python:3.11-slim"
	case "typescript", "ts":
		return "node:22-slim"
	case "javascript", "js":
		return "node:20-slim"
	default:
		return "python:3.11-slim"
	}
}
