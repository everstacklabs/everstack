package tools

import (
	"context"
	"fmt"
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// ============================================================================
// sandbox_git_clone — clone a GitHub repository into /repo (read-only)
// ============================================================================

type sandboxGitCloneHandler struct {
	ctx *SandboxSessionContext
}

func (h *sandboxGitCloneHandler) Name() string { return "sandbox_git_clone" }

func (h *sandboxGitCloneHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "sandbox_git_clone",
			Description: "Clone a GitHub repository into the sandbox at /repo (read-only). Only allowed during initial provisioning.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"repo": map[string]interface{}{
						"type":        "string",
						"description": "GitHub repository in owner/repo format",
					},
					"branch": map[string]interface{}{
						"type":        "string",
						"description": "Branch to clone (defaults to repo's default branch)",
					},
				},
				"required": []string{"repo"},
			},
		},
	}
}

func (h *sandboxGitCloneHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	repoStr, _ := args["repo"].(string)
	if repoStr == "" {
		return "Error: repo is required (format: owner/repo)", nil
	}

	branch, _ := args["branch"].(string)

	// Validate repo format
	parts := strings.SplitN(repoStr, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "Error: repo must be in owner/repo format", nil
	}

	if h.ctx.Manager == nil {
		return "Error: sandbox manager not available", nil
	}

	// Check if sandbox already exists (clone only allowed during provisioning)
	if _, ok := h.ctx.Manager.GetInstance(h.ctx.SessionID); ok {
		return "Error: sandbox_git_clone can only be used during initial provisioning (before sandbox is created)", nil
	}

	// If the session already has a preconfigured repo (e.g., from agent config),
	// do not allow an LLM tool call to silently override it.
	existingRepo := strings.TrimSpace(h.ctx.Config.GitRepoURL)
	if existingRepo != "" {
		if !sameGitHubRepo(existingRepo, repoStr) {
			return fmt.Sprintf(
				"Git repo already preconfigured for this session: %s (branch: %s). Ignoring requested repo %s. Update sandbox.git_repo_url in the agent config or start a new session to change repositories.",
				existingRepo,
				branchOrDefault(strings.TrimSpace(h.ctx.Config.GitBranch)),
				repoStr,
			), nil
		}

		if strings.TrimSpace(branch) != "" {
			h.ctx.Config.GitBranch = branch
		}
		return fmt.Sprintf("Git clone already configured: %s (branch: %s). The repository will be mounted read-only at /repo when the sandbox is created.", existingRepo, branchOrDefault(strings.TrimSpace(h.ctx.Config.GitBranch))), nil
	}

	if h.ctx.Config.GitInstallationID <= 0 {
		return "Error: git_installation_id is not configured for this session; set sandbox.git_installation_id before calling sandbox_git_clone", nil
	}

	h.ctx.Config.GitRepoURL = repoStr
	h.ctx.Config.GitBranch = branch

	return fmt.Sprintf("Git clone configured: %s (branch: %s). The repository will be mounted read-only at /repo when the sandbox is created.", repoStr, branchOrDefault(branch)), nil
}

func branchOrDefault(branch string) string {
	if branch == "" {
		return "default"
	}
	return branch
}

func sameGitHubRepo(a, b string) bool {
	return normalizeGitHubRepo(a) == normalizeGitHubRepo(b)
}

func normalizeGitHubRepo(repo string) string {
	s := strings.TrimSpace(repo)
	s = strings.TrimPrefix(s, "https://github.com/")
	s = strings.TrimPrefix(s, "http://github.com/")
	s = strings.TrimPrefix(s, "git@github.com:")
	s = strings.TrimPrefix(s, "github.com/")
	s = strings.TrimSuffix(s, ".git")
	s = strings.Trim(s, "/")

	parts := strings.Split(s, "/")
	if len(parts) >= 2 {
		return strings.ToLower(parts[0] + "/" + parts[1])
	}
	return strings.ToLower(s)
}
