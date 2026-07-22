package agents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	functionsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func newPullCmd() *cobra.Command {
	var dir string
	cmd := &cobra.Command{
		Use:   "pull <name>",
		Short: "Export a platform agent into the directory project format",
		Long: `Export a deployed agent back into the directory format: agent.yaml,
instructions.md, skills/ (from inline skills), tools/ (source of
function-backed tools) and subagents/ (subordinate-linked agents). Use it to
reconcile dashboard edits into a project before the next ` + "`evs deploy`" + `.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			target := dir
			if target == "" {
				target = name
			}
			return runPull(cmd, name, target)
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "target directory (default: the agent name)")
	return cmd
}

// pullSummary counts what a pull wrote, for the closing report.
type pullSummary struct {
	skills    int
	tools     int
	subagents int
}

func runPull(cmd *cobra.Command, name, dir string) error {
	f, err := requireFactory()
	if err != nil {
		return err
	}
	ctx := cmd.Context()

	agent, err := findAgentByName(ctx, f, name)
	if err != nil {
		return err
	}
	if agent == nil {
		return fmt.Errorf("no agent named %q", name)
	}

	sum, err := pullAgentInto(ctx, f, dir, agent, true)
	if err != nil {
		return err
	}

	fmt.Fprintf(cmd.OutOrStdout(),
		"Pulled agent %s into %s/ (agent.yaml, instructions.md, %d skills, %d tool entries, %d subagents)\n",
		name, dir, sum.skills, sum.tools, sum.subagents)
	fmt.Fprintln(cmd.OutOrStdout(), "Review the diff, then `evs deploy` to converge.")
	return nil
}

// pullAgentInto writes one agent into dir in the project format. When
// withSubagents is set, subordinate-linked agents are written under
// subagents/<name>/ and referenced from agent.yaml. Nested projects are
// pulled without their own subagents, matching the one-level limit the
// loader enforces.
func pullAgentInto(
	ctx context.Context,
	f *client.Factory,
	dir string,
	agent *agentsv1.AgentDefinition,
	withSubagents bool,
) (pullSummary, error) {
	var sum pullSummary

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return sum, err
	}

	// instructions.md
	if err := os.WriteFile(filepath.Join(dir, "instructions.md"), []byte(agent.GetSystemPrompt()+"\n"), 0o644); err != nil {
		return sum, err
	}

	cfg := agent.GetConfig().AsMap()

	// skills/ from inline config skills.
	skillPaths := []string{}
	if rawSkills, ok := cfg["skills"].([]any); ok {
		for _, rs := range rawSkills {
			m, ok := rs.(map[string]any)
			if !ok {
				continue
			}
			sName, _ := m["name"].(string)
			content, _ := m["content"].(string)
			if sName == "" || content == "" {
				continue
			}
			sDir := filepath.Join(dir, "skills", sName)
			if err := os.MkdirAll(sDir, 0o755); err != nil {
				return sum, err
			}
			if err := os.WriteFile(filepath.Join(sDir, "SKILL.md"), []byte(content), 0o644); err != nil {
				return sum, err
			}
			skillPaths = append(skillPaths, "./skills/"+sName)
		}
	}
	sum.skills = len(skillPaths)

	// tools/: function-backed tools get their source pulled; the rest are
	// builtin names and stay plain entries.
	toolEntries := []string{}
	for _, tool := range agent.GetTools() {
		path, pulled, err := pullToolSource(ctx, f, dir, tool)
		if err != nil {
			return sum, err
		}
		if pulled {
			toolEntries = append(toolEntries, path)
		} else {
			toolEntries = append(toolEntries, tool)
		}
	}
	sum.tools = len(toolEntries)

	delete(cfg, "skills")
	delete(cfg, projectMetaKey)

	y := map[string]any{
		"name":         agent.GetName(),
		"description":  agent.GetDescription(),
		"model":        agent.GetModel(),
		"instructions": "./instructions.md",
		"limits": map[string]any{
			"max_turns":               agent.GetMaxTurns(),
			"max_tool_calls_per_turn": agent.GetMaxToolCallsPerTurn(),
		},
		"tools": toolEntries,
	}
	if mode := taskModeFromProto(agent.GetTaskPermissionMode()); mode != "" {
		y["permissions"] = map[string]any{"task_mode": mode}
	}
	if agent.GetMaxSteps() > 0 {
		y["limits"].(map[string]any)["max_steps"] = agent.GetMaxSteps()
	}
	if len(cfg) > 0 {
		y["config"] = cfg
	}
	if len(skillPaths) > 0 {
		y["skills"] = skillPaths
	}

	// subagents/ from subordinate links.
	if withSubagents {
		subPaths, err := pullSubagents(ctx, f, dir, agent)
		if err != nil {
			return sum, err
		}
		if len(subPaths) > 0 {
			y["subagents"] = subPaths
		}
		sum.subagents = len(subPaths)
	}

	// Triggers.
	trigResp, err := f.Agents().ListAgentTriggers(ctx, connect.NewRequest(&agentsv1.ListAgentTriggersRequest{AgentId: agent.GetId()}))
	if err == nil && len(trigResp.Msg.GetTriggers()) > 0 {
		triggers := []map[string]any{}
		for _, t := range trigResp.Msg.GetTriggers() {
			entry := map[string]any{"type": t.GetTriggerType(), "name": t.GetName()}
			if t.GetCronExpression() != "" {
				entry["schedule"] = t.GetCronExpression()
			}
			if t.GetCronTimezone() != "" {
				entry["timezone"] = t.GetCronTimezone()
			}
			if t.GetInputTemplate() != "" {
				entry["input"] = t.GetInputTemplate()
			}
			if t.GetEventType() != "" {
				entry["event"] = t.GetEventType()
			}
			triggers = append(triggers, entry)
		}
		y["triggers"] = triggers
	}

	data, err := yaml.Marshal(y)
	if err != nil {
		return sum, err
	}
	if err := os.WriteFile(filepath.Join(dir, "agent.yaml"), data, 0o644); err != nil {
		return sum, err
	}
	return sum, nil
}

// pullSubagents writes every subordinate-linked agent under subagents/ and
// returns the agent.yaml entries pointing at them. Links whose target no
// longer exists are skipped rather than failing the whole pull.
func pullSubagents(
	ctx context.Context,
	f *client.Factory,
	dir string,
	agent *agentsv1.AgentDefinition,
) ([]string, error) {
	resp, err := f.Agents().ListAgentLinks(ctx, connect.NewRequest(&agentsv1.ListAgentLinksRequest{AgentId: agent.GetId()}))
	if err != nil {
		return nil, client.MapError(err)
	}

	paths := []string{}
	for _, link := range resp.Msg.GetLinks() {
		if link.GetLinkType() != agentsv1.AgentLinkType_AGENT_LINK_TYPE_SUBORDINATE {
			continue
		}
		if link.GetTargetType() != agentLinkTargetAgent {
			continue
		}

		subResp, err := f.Agents().GetAgent(ctx, connect.NewRequest(&agentsv1.GetAgentRequest{Id: link.GetTargetId()}))
		if err != nil {
			var cerr *connect.Error
			if errors.As(err, &cerr) && cerr.Code() == connect.CodeNotFound {
				continue // the link outlived the agent it pointed at
			}
			return nil, client.MapError(err)
		}
		sub := subResp.Msg.GetAgent()
		if sub == nil || strings.TrimSpace(sub.GetName()) == "" {
			continue
		}

		subDir := filepath.Join(dir, "subagents", sub.GetName())
		if _, err := pullAgentInto(ctx, f, subDir, sub, false); err != nil {
			return nil, fmt.Errorf("subagent %s: %w", sub.GetName(), err)
		}
		paths = append(paths, "./subagents/"+sub.GetName())
	}
	return paths, nil
}

// pullToolSource writes the source of a function-backed tool under tools/
// and returns its agent.yaml entry. Builtin tools (no function with that
// name) return pulled=false.
func pullToolSource(ctx context.Context, f *client.Factory, dir, tool string) (string, bool, error) {
	resp, err := f.Functions().GetFunctionByName(ctx, connect.NewRequest(&functionsv1.GetFunctionByNameRequest{Name: tool}))
	if err != nil {
		var cerr *connect.Error
		if errors.As(err, &cerr) && cerr.Code() == connect.CodeNotFound {
			return "", false, nil
		}
		return "", false, client.MapError(err)
	}
	fn := resp.Msg.GetFunction()
	iso := fn.GetIsolated()
	if fn.GetMode() != functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED || iso.GetCode() == "" {
		return "", false, nil
	}

	ext := ".js"
	switch {
	case iso.GetRuntime() == "deno":
		ext = ".ts"
	case iso.GetRuntime() == "python3":
		ext = ".py"
	case strings.HasPrefix(iso.GetRuntime(), "nodejs"):
		ext = ".js"
	}

	if err := os.MkdirAll(filepath.Join(dir, "tools"), 0o755); err != nil {
		return "", false, err
	}
	rel := "./tools/" + tool + ext
	if err := os.WriteFile(filepath.Join(dir, "tools", tool+ext), []byte(iso.GetCode()), 0o644); err != nil {
		return "", false, err
	}
	return rel, true, nil
}
