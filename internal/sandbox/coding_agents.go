package sandbox

import (
	"context"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// CodingAgent is a coding-agent CLI that ships preinstalled in the sandbox
// rootfs (services/sandbox-rootfs/Dockerfile). Picking one at create time
// makes the sandbox's first interactive shell start that CLI, the way a
// developer would type `claude` in a fresh terminal. Every agent stays on
// PATH regardless of the pick; the choice only decides what launches first.
//
// The catalog is code-defined like TemplateCatalog, and exposed read-only
// next to the templates so the frontend does not hardcode it.
type CodingAgent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Vendor      string `json:"vendor"`
	Description string `json:"description"`
	// Command is the binary the first shell runs. It must be a bare name
	// on the sandbox user's PATH: the guest shell hook refuses anything
	// with a path separator or whitespace.
	Command string `json:"command"`
	Icon    string `json:"icon"`
	// LoginHint is the one line a user needs to authenticate inside the
	// sandbox. Agents print their own login screen on first run too.
	LoginHint string `json:"login_hint"`
	// APIKeyEnv lists the environment variables the CLI reads an API key
	// from, for users who prefer a key over an interactive login.
	APIKeyEnv []string `json:"api_key_env,omitempty"`
	DocsURL   string   `json:"docs_url"`
	// RecommendedMemoryMB is the smallest sandbox memory the agent runs
	// comfortably in. Measured 2026-12-06 at 512 MB and half a CPU, idle
	// at its first screen: OpenCode, Kilo and Gemini already sat at
	// 400 to 490 MB, the rest at 110 to 260 MB. Real work needs headroom.
	// Advisory: the create flow warns, the API does not refuse.
	RecommendedMemoryMB int64 `json:"recommended_memory_mb"`
}

// CodingAgentCatalog lists the preinstalled coding agents. Order is the
// display order in the create flow.
var CodingAgentCatalog = []CodingAgent{
	{
		ID:                  "claude",
		Name:                "Claude Code",
		Vendor:              "Anthropic",
		Description:         "Anthropic's agentic coding tool in the terminal.",
		Command:             "claude",
		Icon:                "simple-icons:claude",
		LoginHint:           "Sign in with your Claude account when it starts, or set ANTHROPIC_API_KEY.",
		APIKeyEnv:           []string{"ANTHROPIC_API_KEY"},
		RecommendedMemoryMB: 1024,
		DocsURL:             "https://docs.claude.com/en/docs/claude-code/overview",
	},
	{
		ID:                  "codex",
		Name:                "Codex",
		Vendor:              "OpenAI",
		Description:         "OpenAI's coding agent CLI.",
		Command:             "codex",
		Icon:                "simple-icons:openai",
		LoginHint:           "Run `codex login --device-auth` to sign in with ChatGPT, or set OPENAI_API_KEY.",
		APIKeyEnv:           []string{"OPENAI_API_KEY"},
		RecommendedMemoryMB: 1024,
		DocsURL:             "https://developers.openai.com/codex/cli",
	},
	{
		ID:                  "opencode",
		Name:                "OpenCode",
		Vendor:              "SST",
		Description:         "Open-source coding agent that works with any model provider.",
		Command:             "opencode",
		Icon:                "heroicons:code-bracket-square",
		LoginHint:           "Run `opencode auth login` to connect a provider.",
		RecommendedMemoryMB: 2048,
		DocsURL:             "https://opencode.ai/docs",
	},
	{
		ID:                  "pi",
		Name:                "Pi",
		Vendor:              "Earendil",
		Description:         "Minimal, extensible terminal coding agent.",
		Command:             "pi",
		Icon:                "heroicons:command-line",
		LoginHint:           "Use /login inside pi, or set ANTHROPIC_API_KEY.",
		APIKeyEnv:           []string{"ANTHROPIC_API_KEY"},
		RecommendedMemoryMB: 1024,
		DocsURL:             "https://www.npmjs.com/package/@earendil-works/pi-coding-agent",
	},
	{
		ID:                  "cursor",
		Name:                "Cursor CLI",
		Vendor:              "Cursor",
		Description:         "Cursor's coding agent, outside the editor.",
		Command:             "cursor-agent",
		Icon:                "simple-icons:cursor",
		LoginHint:           "Run `cursor-agent login`, or set CURSOR_API_KEY.",
		APIKeyEnv:           []string{"CURSOR_API_KEY"},
		RecommendedMemoryMB: 1024,
		DocsURL:             "https://cursor.com/cli",
	},
	{
		ID:                  "kilo",
		Name:                "Kilo Code",
		Vendor:              "Kilo",
		Description:         "Open-source coding agent with many model providers.",
		Command:             "kilo",
		Icon:                "heroicons:sparkles",
		LoginHint:           "Run `kilo auth` to sign in, or set KILO_API_KEY.",
		APIKeyEnv:           []string{"KILO_API_KEY"},
		RecommendedMemoryMB: 2048,
		DocsURL:             "https://kilo.ai",
	},
	{
		ID:                  "droid",
		Name:                "Droid",
		Vendor:              "Factory",
		Description:         "Factory's software development agent.",
		Command:             "droid",
		Icon:                "heroicons:cpu-chip",
		LoginHint:           "Sign in when it starts, or set FACTORY_API_KEY.",
		APIKeyEnv:           []string{"FACTORY_API_KEY"},
		RecommendedMemoryMB: 1024,
		DocsURL:             "https://factory.ai",
	},
	{
		ID:                  "gemini",
		Name:                "Gemini CLI",
		Vendor:              "Google",
		Description:         "Google's open-source agent for the terminal.",
		Command:             "gemini",
		Icon:                "simple-icons:googlegemini",
		LoginHint:           "Set GEMINI_API_KEY, or sign in with Google when it starts.",
		APIKeyEnv:           []string{"GEMINI_API_KEY"},
		RecommendedMemoryMB: 2048,
		DocsURL:             "https://github.com/google-gemini/gemini-cli",
	},
	{
		ID:                  "amp",
		Name:                "Amp",
		Vendor:              "Amp",
		Description:         "Frontier coding agent from the Amp team.",
		Command:             "amp",
		Icon:                "heroicons:bolt",
		LoginHint:           "Run `amp login`, or set AMP_API_KEY.",
		APIKeyEnv:           []string{"AMP_API_KEY"},
		RecommendedMemoryMB: 1024,
		DocsURL:             "https://ampcode.com",
	},
}

var codingAgentIndex = func() map[string]*CodingAgent {
	idx := make(map[string]*CodingAgent, len(CodingAgentCatalog))
	for i := range CodingAgentCatalog {
		idx[CodingAgentCatalog[i].ID] = &CodingAgentCatalog[i]
	}
	return idx
}()

// GetCodingAgent returns the catalog entry for id, or nil when unknown or
// when CodingAgentsEnabled is false. Lookup is case-insensitive and
// ignores surrounding whitespace.
func GetCodingAgent(id string) *CodingAgent {
	if !CodingAgentsEnabled() {
		return nil
	}
	return codingAgentIndex[strings.ToLower(strings.TrimSpace(id))]
}

// CodingAgentsEnvVar turns the coding-agent catalog on for this gateway.
// It defaults off because the CLIs exist only in sandbox images that
// install them: the Firecracker rootfs from the build that added them
// (services/sandbox-rootfs/Dockerfile), and not yet the Docker images.
// Turn it on in the same change that pins such a rootfs, so the create
// flow never offers an agent the sandbox does not have.
const CodingAgentsEnvVar = "EVS_SANDBOX_CODING_AGENTS"

// CodingAgentsEnabled reports whether this gateway offers coding agents.
func CodingAgentsEnabled() bool {
	return envBool(CodingAgentsEnvVar, false)
}

// ListCodingAgents returns a copy of the catalog in display order, or
// nothing when CodingAgentsEnabled is false.
func ListCodingAgents() []CodingAgent {
	if !CodingAgentsEnabled() {
		return []CodingAgent{}
	}
	out := make([]CodingAgent, len(CodingAgentCatalog))
	copy(out, CodingAgentCatalog)
	return out
}

// CodingAgentLaunchPath is where the host tells the guest which agent the
// first interactive shell should start. It lives on the guest's /run
// tmpfs, so a stop/start cycle clears it and the next shell open writes it
// again. The guest hook (internal/sandbox/docker/common/shell/) reads it
// and records that it launched under the sandbox user's home, so the agent
// starts once per sandbox, not once per tab.
const CodingAgentLaunchPath = "/run/everstack/coding-agent"

// primeCodingAgent writes the launch file before a shell opens. It is a
// best-effort side channel: it goes straight to the backend (no user-facing
// file event, no idle-timer touch, no stale-sandbox purge) and a failure
// only means the shell opens without the agent, never that the shell fails.
func (m *SandboxManager) primeCodingAgent(ctx context.Context, inst *Instance) {
	if inst == nil || m.backend == nil {
		return
	}
	agent := GetCodingAgent(inst.Config.CodingAgent)
	if agent == nil {
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := m.backend.WriteFile(writeCtx, inst.ID, CodingAgentLaunchPath, []byte(agent.Command+"\n")); err != nil {
		logger.WithFields(
			"sandbox_id", inst.ID,
			"coding_agent", agent.ID,
			"error", err.Error(),
		).Warn("sandbox: could not prime coding agent launch; shell opens without it")
	}
}
