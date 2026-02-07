package tools

import (
	"context"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

// SandboxSessionContext provides shared state for all sandbox tool handlers
// within a single agent session.
type SandboxSessionContext struct {
	Manager   *sandbox.SandboxManager
	SessionID string
	TenantID  string
	Config    sandbox.SandboxConfig
	Emitter   *agentrt.Emitter
}

// WireSandboxEmitter sets the emitter on the SandboxSessionContext via the interceptor.
// Called after PrepareSession returns the emitter.
func WireSandboxEmitter(interceptor *ToolInterceptor, emitter *agentrt.Emitter) {
	sandboxTools := []string{"sandbox_execute", "sandbox_shell", "sandbox_write_file", "sandbox_read_file", "sandbox_list_files"}
	for _, name := range sandboxTools {
		if handler, ok := interceptor.Handlers[name]; ok {
			if se, ok := handler.(sandboxEmitterWirer); ok {
				se.wireEmitter(emitter)
				return // All handlers share the same context, only need to set once
			}
		}
	}
}

// sandboxEmitterWirer is an internal interface for wiring the emitter.
type sandboxEmitterWirer interface {
	wireEmitter(emitter *agentrt.Emitter)
}

// NewSandboxHandlers creates the 5 sandbox synthetic tool handlers.
func NewSandboxHandlers(ctx *SandboxSessionContext) []SyntheticToolHandler {
	handlers := []SyntheticToolHandler{
		&sandboxExecuteHandler{ctx: ctx},
		&sandboxShellHandler{ctx: ctx},
		&sandboxWriteFileHandler{ctx: ctx},
		&sandboxReadFileHandler{ctx: ctx},
		&sandboxListFilesHandler{ctx: ctx},
	}

	// Filter by configured tools if specified
	if len(ctx.Config.Tools) > 0 {
		allowed := make(map[string]bool, len(ctx.Config.Tools))
		for _, t := range ctx.Config.Tools {
			allowed[t] = true
		}
		var filtered []SyntheticToolHandler
		for _, h := range handlers {
			if allowed[h.Name()] {
				filtered = append(filtered, h)
			}
		}
		return filtered
	}

	return handlers
}

// ensureSandbox lazily provisions the sandbox on first tool call.
func ensureSandbox(ctx context.Context, sctx *SandboxSessionContext) (*sandbox.Instance, error) {
	inst, err := sctx.Manager.GetOrCreate(ctx, sctx.SessionID, sctx.TenantID, sctx.Config)
	if err != nil {
		if sctx.Emitter != nil {
			sctx.Emitter.Emit(agentrt.Event{
				Type:      agentrt.EventSandboxError,
				SessionID: sctx.SessionID,
				Timestamp: time.Now(),
				Error:     err.Error(),
			})
		}
		return nil, err
	}

	if sctx.Emitter != nil {
		sctx.Emitter.Emit(agentrt.Event{
			Type:      agentrt.EventSandboxReady,
			SessionID: sctx.SessionID,
			Timestamp: time.Now(),
			SandboxID: inst.ID,
			Data: map[string]interface{}{
				"image":   inst.Config.Image,
				"backend": inst.Backend,
			},
		})
	}

	return inst, nil
}

// ============================================================================
// sandbox_execute — runs code in a specific language
// ============================================================================

type sandboxExecuteHandler struct {
	ctx *SandboxSessionContext
}

func (h *sandboxExecuteHandler) Name() string { return "sandbox_execute" }

func (h *sandboxExecuteHandler) wireEmitter(emitter *agentrt.Emitter) {
	h.ctx.Emitter = emitter
}

func (h *sandboxShellHandler) wireEmitter(emitter *agentrt.Emitter) {
	h.ctx.Emitter = emitter
}

func (h *sandboxWriteFileHandler) wireEmitter(emitter *agentrt.Emitter) {
	h.ctx.Emitter = emitter
}

func (h *sandboxReadFileHandler) wireEmitter(emitter *agentrt.Emitter) {
	h.ctx.Emitter = emitter
}

func (h *sandboxListFilesHandler) wireEmitter(emitter *agentrt.Emitter) {
	h.ctx.Emitter = emitter
}

func (h *sandboxExecuteHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "sandbox_execute",
			Description: "Execute code in a sandboxed environment. The code runs in an isolated container with no access to the host system. The sandbox persists across calls within this session, so files written in one call are available in the next.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"language": map[string]interface{}{
						"type":        "string",
						"description": "Programming language to execute. Supported: python, javascript, typescript, ruby, go, bash, rust.",
						"enum":        []string{"python", "javascript", "typescript", "ruby", "go", "bash", "rust"},
					},
					"code": map[string]interface{}{
						"type":        "string",
						"description": "The code to execute.",
					},
					"timeout_seconds": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum execution time in seconds (default: 30, max: 300).",
					},
				},
				"required": []string{"language", "code"},
			},
		},
	}
}

func (h *sandboxExecuteHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	language, _ := args["language"].(string)
	code, _ := args["code"].(string)
	if language == "" || code == "" {
		return "", fmt.Errorf("language and code are required")
	}

	timeout := 30
	if t, ok := args["timeout_seconds"].(float64); ok && t > 0 && t <= 300 {
		timeout = int(t)
	}

	inst, err := ensureSandbox(ctx, h.ctx)
	if err != nil {
		return fmt.Sprintf("Failed to create sandbox: %s", err.Error()), nil
	}

	// Write code to temp file
	ext, cmd := languageCommand(language)
	if cmd == nil {
		return fmt.Sprintf("Unsupported language: %s", language), nil
	}

	filePath := "/workspace/.sandbox_exec" + ext
	if err := h.ctx.Manager.WriteFile(ctx, h.ctx.SessionID, filePath, []byte(code)); err != nil {
		return fmt.Sprintf("Failed to write code file: %s", err.Error()), nil
	}

	if h.ctx.Emitter != nil {
		h.ctx.Emitter.Emit(agentrt.Event{
			Type:      agentrt.EventSandboxExec,
			SessionID: h.ctx.SessionID,
			Timestamp: time.Now(),
			SandboxID: inst.ID,
			Data: map[string]interface{}{
				"language": language,
				"tool":     "sandbox_execute",
			},
		})
	}

	result, err := h.ctx.Manager.Exec(ctx, h.ctx.SessionID, sandbox.ExecRequest{
		Command: cmd,
		Timeout: time.Duration(timeout) * time.Second,
	})
	if err != nil {
		return fmt.Sprintf("Execution failed: %s", err.Error()), nil
	}

	if h.ctx.Emitter != nil {
		h.ctx.Emitter.Emit(agentrt.Event{
			Type:              agentrt.EventSandboxResult,
			SessionID:         h.ctx.SessionID,
			Timestamp:         time.Now(),
			SandboxID:         inst.ID,
			SandboxExitCode:   result.ExitCode,
			SandboxDurationMs: result.DurationMs,
		})
	}

	return formatExecResult(result), nil
}

// ============================================================================
// sandbox_shell — runs a shell command directly
// ============================================================================

type sandboxShellHandler struct {
	ctx *SandboxSessionContext
}

func (h *sandboxShellHandler) Name() string { return "sandbox_shell" }

func (h *sandboxShellHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "sandbox_shell",
			Description: "Execute a shell command in the sandbox environment. Use this for running CLI tools, installing packages, or file operations.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"command": map[string]interface{}{
						"type":        "string",
						"description": "The shell command to execute.",
					},
					"working_directory": map[string]interface{}{
						"type":        "string",
						"description": "Working directory for the command (default: /workspace).",
					},
					"timeout_seconds": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum execution time in seconds (default: 30, max: 300).",
					},
				},
				"required": []string{"command"},
			},
		},
	}
}

func (h *sandboxShellHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	command, _ := args["command"].(string)
	if command == "" {
		return "", fmt.Errorf("command is required")
	}

	workDir, _ := args["working_directory"].(string)
	if workDir == "" {
		workDir = "/workspace"
	}

	timeout := 30
	if t, ok := args["timeout_seconds"].(float64); ok && t > 0 && t <= 300 {
		timeout = int(t)
	}

	inst, err := ensureSandbox(ctx, h.ctx)
	if err != nil {
		return fmt.Sprintf("Failed to create sandbox: %s", err.Error()), nil
	}

	if h.ctx.Emitter != nil {
		h.ctx.Emitter.Emit(agentrt.Event{
			Type:      agentrt.EventSandboxExec,
			SessionID: h.ctx.SessionID,
			Timestamp: time.Now(),
			SandboxID: inst.ID,
			Data: map[string]interface{}{
				"command": truncateStr(command, 200),
				"tool":    "sandbox_shell",
			},
		})
	}

	result, err := h.ctx.Manager.Exec(ctx, h.ctx.SessionID, sandbox.ExecRequest{
		Command: []string{"sh", "-c", command},
		WorkDir: workDir,
		Timeout: time.Duration(timeout) * time.Second,
	})
	if err != nil {
		return fmt.Sprintf("Shell execution failed: %s", err.Error()), nil
	}

	if h.ctx.Emitter != nil {
		h.ctx.Emitter.Emit(agentrt.Event{
			Type:              agentrt.EventSandboxResult,
			SessionID:         h.ctx.SessionID,
			Timestamp:         time.Now(),
			SandboxID:         inst.ID,
			SandboxExitCode:   result.ExitCode,
			SandboxDurationMs: result.DurationMs,
		})
	}

	return formatExecResult(result), nil
}

// ============================================================================
// sandbox_write_file — writes a file to the sandbox
// ============================================================================

type sandboxWriteFileHandler struct {
	ctx *SandboxSessionContext
}

func (h *sandboxWriteFileHandler) Name() string { return "sandbox_write_file" }

func (h *sandboxWriteFileHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "sandbox_write_file",
			Description: "Write content to a file in the sandbox environment. The file will be created or overwritten.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Absolute path to write to (e.g., /workspace/script.py).",
					},
					"content": map[string]interface{}{
						"type":        "string",
						"description": "Content to write to the file.",
					},
					"encoding": map[string]interface{}{
						"type":        "string",
						"description": "Content encoding: 'utf-8' (default) or 'base64'.",
						"enum":        []string{"utf-8", "base64"},
					},
				},
				"required": []string{"path", "content"},
			},
		},
	}
}

func (h *sandboxWriteFileHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	path, _ := args["path"].(string)
	content, _ := args["content"].(string)
	if path == "" || content == "" {
		return "", fmt.Errorf("path and content are required")
	}

	// Ensure path is within /workspace
	if !strings.HasPrefix(filepath.Clean(path), "/workspace") && !strings.HasPrefix(filepath.Clean(path), "/tmp") {
		return "Error: path must be under /workspace or /tmp", nil
	}

	encoding, _ := args["encoding"].(string)
	var data []byte
	if encoding == "base64" {
		var err error
		data, err = base64.StdEncoding.DecodeString(content)
		if err != nil {
			return fmt.Sprintf("Invalid base64 content: %s", err.Error()), nil
		}
	} else {
		data = []byte(content)
	}

	if _, err := ensureSandbox(ctx, h.ctx); err != nil {
		return fmt.Sprintf("Failed to create sandbox: %s", err.Error()), nil
	}

	if err := h.ctx.Manager.WriteFile(ctx, h.ctx.SessionID, path, data); err != nil {
		return fmt.Sprintf("Failed to write file: %s", err.Error()), nil
	}

	return fmt.Sprintf("Successfully wrote %d bytes to %s", len(data), path), nil
}

// ============================================================================
// sandbox_read_file — reads a file from the sandbox
// ============================================================================

type sandboxReadFileHandler struct {
	ctx *SandboxSessionContext
}

func (h *sandboxReadFileHandler) Name() string { return "sandbox_read_file" }

func (h *sandboxReadFileHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "sandbox_read_file",
			Description: "Read the contents of a file from the sandbox environment.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Absolute path to read from (e.g., /workspace/output.txt).",
					},
					"encoding": map[string]interface{}{
						"type":        "string",
						"description": "Response encoding: 'utf-8' (default) or 'base64'.",
						"enum":        []string{"utf-8", "base64"},
					},
					"max_size_bytes": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum bytes to read (default: 1048576 / 1MB).",
					},
				},
				"required": []string{"path"},
			},
		},
	}
}

func (h *sandboxReadFileHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	path, _ := args["path"].(string)
	if path == "" {
		return "", fmt.Errorf("path is required")
	}

	if _, err := ensureSandbox(ctx, h.ctx); err != nil {
		return fmt.Sprintf("Failed to create sandbox: %s", err.Error()), nil
	}

	data, err := h.ctx.Manager.ReadFile(ctx, h.ctx.SessionID, path)
	if err != nil {
		return fmt.Sprintf("Failed to read file: %s", err.Error()), nil
	}

	encoding, _ := args["encoding"].(string)
	if encoding == "base64" {
		return base64.StdEncoding.EncodeToString(data), nil
	}

	return string(data), nil
}

// ============================================================================
// sandbox_list_files — lists directory contents in the sandbox
// ============================================================================

type sandboxListFilesHandler struct {
	ctx *SandboxSessionContext
}

func (h *sandboxListFilesHandler) Name() string { return "sandbox_list_files" }

func (h *sandboxListFilesHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "sandbox_list_files",
			Description: "List files and directories in the sandbox environment.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Directory path to list (default: /workspace).",
					},
					"recursive": map[string]interface{}{
						"type":        "boolean",
						"description": "List recursively (default: false).",
					},
				},
			},
		},
	}
}

func (h *sandboxListFilesHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	path, _ := args["path"].(string)
	if path == "" {
		path = "/workspace"
	}

	if _, err := ensureSandbox(ctx, h.ctx); err != nil {
		return fmt.Sprintf("Failed to create sandbox: %s", err.Error()), nil
	}

	files, err := h.ctx.Manager.ListFiles(ctx, h.ctx.SessionID, path)
	if err != nil {
		return fmt.Sprintf("Failed to list files: %s", err.Error()), nil
	}

	if len(files) == 0 {
		return "Directory is empty", nil
	}

	var sb strings.Builder
	for _, f := range files {
		typeStr := "file"
		if f.IsDir {
			typeStr = "dir"
		}
		fmt.Fprintf(&sb, "[%s] %s (%d bytes)\n", typeStr, f.Path, f.Size)
	}
	return sb.String(), nil
}

// ============================================================================
// Helpers
// ============================================================================

// languageCommand maps a language name to the file extension and interpreter command.
func languageCommand(language string) (string, []string) {
	switch strings.ToLower(language) {
	case "python":
		return ".py", []string{"python3", "/workspace/.sandbox_exec.py"}
	case "javascript", "node":
		return ".js", []string{"node", "/workspace/.sandbox_exec.js"}
	case "typescript":
		return ".ts", []string{"npx", "tsx", "/workspace/.sandbox_exec.ts"}
	case "ruby":
		return ".rb", []string{"ruby", "/workspace/.sandbox_exec.rb"}
	case "go":
		return ".go", []string{"go", "run", "/workspace/.sandbox_exec.go"}
	case "bash", "sh":
		return ".sh", []string{"bash", "/workspace/.sandbox_exec.sh"}
	case "rust":
		return ".rs", []string{"sh", "-c", "rustc /workspace/.sandbox_exec.rs -o /tmp/sandbox_exec && /tmp/sandbox_exec"}
	default:
		return "", nil
	}
}

func formatExecResult(result *sandbox.ExecResult) string {
	var sb strings.Builder

	if result.TimedOut {
		sb.WriteString("TIMED OUT\n\n")
	}

	sb.WriteString(fmt.Sprintf("Exit code: %d\n", result.ExitCode))
	sb.WriteString(fmt.Sprintf("Duration: %dms\n", result.DurationMs))

	if result.Stdout != "" {
		sb.WriteString("\n--- stdout ---\n")
		sb.WriteString(result.Stdout)
	}
	if result.Stderr != "" {
		sb.WriteString("\n--- stderr ---\n")
		sb.WriteString(result.Stderr)
	}

	return sb.String()
}
