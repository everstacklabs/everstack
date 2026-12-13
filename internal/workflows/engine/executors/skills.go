package executors

import (
	"fmt"
	"regexp"
	"strings"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	agentskills "github.com/everstacklabs/everstack/internal/agents/skills"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

// Skill names become a single directory component in sandbox-backed sessions.
var skillNamePattern = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$")

func skillLibrary(config map[string]any) ([]agentrt.SkillEntry, error) {
	raw, exists := config["skills"]
	if !exists || raw == nil {
		return nil, nil
	}
	definitions := agentskills.ParseSkillsConfig(config)
	if values, ok := raw.([]any); !ok || len(values) != len(definitions) || len(values) > 32 {
		return nil, fmt.Errorf("skills must contain up to 32 named instructions")
	}
	seen := make(map[string]bool, len(definitions))
	var result []agentrt.SkillEntry
	total := 0
	for _, skill := range definitions {
		if !skillNamePattern.MatchString(skill.Name) || seen[skill.Name] {
			return nil, fmt.Errorf("each skill requires a unique, path-safe name up to 64 characters")
		}
		seen[skill.Name] = true
		total += len(skill.Content)
		if strings.TrimSpace(skill.Content) == "" || len(skill.Content) > 32<<10 || len(skill.Description) > 1024 || total > 256<<10 {
			return nil, fmt.Errorf("invalid skill %q: provide instructions up to 32 KiB, 256 KiB total", skill.Name)
		}
		result = append(result, agentrt.SkillEntry{Name: skill.Name, Description: skill.Description, Content: skill.Content})
	}
	return result, nil
}

// Explicitly selected workflow skills take precedence over equally named
// agent skills. Merely adding a skill to the library never grants a tool.
func resolveAgentSkills(n *engine.GraphNode, ec *engine.ExecutionContext, cfg *agentConfig) ([]agentrt.SkillEntry, error) {
	library := map[string]agentrt.SkillEntry{}
	for _, skill := range ec.Skills {
		library[skill.Name] = skill
	}
	var result []agentrt.SkillEntry
	seen := map[string]bool{}
	names := n.GetConfigStringSlice("skillNames")
	if raw := n.Config["skillNames"]; raw != nil {
		switch v := raw.(type) {
		case []any:
			if len(v) != len(names) {
				return nil, fmt.Errorf("skill selection must contain names")
			}
		case []string:
			names = v
		default:
			return nil, fmt.Errorf("skill selection must contain names")
		}
	}
	if _, exists := n.Config["inheritSkills"]; exists {
		if _, ok := n.Config["inheritSkills"].(bool); !ok {
			return nil, fmt.Errorf("inheritSkills must be true or false")
		}
	}
	for _, conn := range n.Agent.Skills {
		name := conn.GetConfigString("name")
		if name == "" {
			return nil, fmt.Errorf("choose a skill for %q", conn.Label)
		}
		names = append(names, name)
	}
	for _, name := range names {
		skill, found := library[name]
		if !found {
			return nil, fmt.Errorf("workflow skill %q is missing", name)
		}
		if !seen[name] {
			result = append(result, skill)
			seen[name] = true
		}
	}
	if inherit, ok := n.Config["inheritSkills"].(bool); !ok || inherit {
		inherited, err := skillLibrary(cfg.RuntimeConfig)
		if err != nil {
			return nil, err
		}
		for _, skill := range inherited {
			if !seen[skill.Name] {
				result = append(result, skill)
				seen[skill.Name] = true
			}
		}
	}
	if len(result) > 0 && !workflowRuntimeToolEnabled(cfg.RuntimeConfig, "use_skill") {
		return nil, fmt.Errorf("use_skill is disabled on this agent")
	}
	return result, nil
}

func addBuiltinSkills(in *agentrt.LoopInput) {
	names := map[string]bool{}
	for _, s := range in.Skills {
		names[s.Name] = true
	}
	for _, s := range agentskills.ResolveBuiltinSkills(in.Tools) {
		if !names[s.Name] {
			in.Skills = append(in.Skills, agentrt.SkillEntry{Name: s.Name, Description: s.Description, Content: s.Content})
		}
	}
}
