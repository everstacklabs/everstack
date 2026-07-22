package agents

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

func newInitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init [name]",
		Short: "Scaffold a new agent project directory",
		Long: `Scaffold a directory-based agent project.

Creates <name>/ with agent.yaml, instructions.md, an example sandboxed tool
and an example skill. Deploy it with:

  cd <name> && evs deploy`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := "my-agent"
			if len(args) == 1 {
				name = args[0]
			}
			if _, err := os.Stat(name); err == nil {
				return fmt.Errorf("directory %s already exists", name)
			}

			files := map[string]string{
				"agent.yaml":            initAgentYAML(name),
				"instructions.md":       initInstructions,
				"tools/get_time.ts":     initTool,
				"skills/style/SKILL.md": initSkill,
			}
			for rel, content := range files {
				path := filepath.Join(name, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					return err
				}
			}

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Created agent project %s/\n\n", name)
			fmt.Fprintf(out, "  %s/agent.yaml        agent config (model, tools, triggers)\n", name)
			fmt.Fprintf(out, "  %s/instructions.md   system prompt\n", name)
			fmt.Fprintf(out, "  %s/tools/            sandboxed custom tools (.ts, .js, .py)\n", name)
			fmt.Fprintf(out, "  %s/skills/           markdown playbooks, loaded on demand\n", name)
			fmt.Fprintf(out, "  %s/subagents/        optional nested agent projects\n\n", name)
			fmt.Fprintf(out, "Next: cd %s && evs deploy\n", name)
			return nil
		},
	}
}

func initAgentYAML(name string) string {
	return `name: ` + name + `
description: Describe what this agent does
model: claude-sonnet-5

# The system prompt lives in a plain markdown file.
instructions: ./instructions.md

limits:
  max_turns: 25
  max_tool_calls_per_turn: 10

permissions:
  task_mode: ask # ask | always | deny (subagent delegation approval)

# Model parameters merged into the agent config.
config:
  temperature: 0.3

# Builtin tool names, or ./tools/*.ts|js|py files deployed as sandboxed
# platform functions. publish_site ships work to a live evs.run URL.
tools:
  - web_search
  - publish_site
  - ./tools/get_time.ts

# Markdown playbooks loaded lazily via use_skill.
skills:
  - ./skills/style

# Nested agent projects. Each directory is a full project of its own
# (agent.yaml + instructions.md, and optionally tools/ and skills/) and
# deploys as a subagent linked to this one. Subagents may not nest further.
# subagents:
#   - ./subagents/risk-reviewer

# Uncomment to run on a schedule or expose a webhook.
# triggers:
#   - type: cron
#     name: daily-digest
#     schedule: "0 9 * * *"
#     input: "Write the daily digest."
#   - type: webhook
#     name: inbound
`
}

const initInstructions = `# Role

You are a helpful agent. Explain what you can do when greeted.

# Guidelines

- Prefer tools over guessing.
- When your output is a report or anything web-shaped, publish it with
  publish_site and share the URL.
`

const initTool = `// get_time returns the current server time. Tools are plain files: the
// filename becomes the tool name and the code runs in an isolated sandbox
// on the platform functions runtime. Export a default (or "handler")
// function; it receives the tool-call arguments and its return value is
// the tool result.
export default async function getTime(args: { echo?: string }) {
  return { now: new Date().toISOString(), echo: args?.echo ?? null };
}
`

const initSkill = `---
name: style
description: House style for user-facing answers.
---

# House style

- Lead with the answer, then the reasoning.
- Keep answers under six sentences unless asked for detail.
`
