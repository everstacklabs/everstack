// Package agentproject loads and validates directory-based agent projects
// (the `evs init` / `evs deploy` format). A project compiles onto existing
// platform primitives: agent.yaml + instructions.md become an agent
// definition, tools/* become isolated platform functions, skills/*/SKILL.md
// become inline skills, triggers become agent triggers, and subagents/* become
// their own subagent-mode definitions linked back to the parent.
//
//	my-agent/
//	  agent.yaml
//	  instructions.md
//	  tools/lookup_invoice.ts
//	  skills/refunds/SKILL.md
//	  subagents/risk-reviewer/agent.yaml
//	  subagents/risk-reviewer/instructions.md
package agentproject

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config is the parsed agent.yaml.
type Config struct {
	Name         string         `yaml:"name"`
	Description  string         `yaml:"description"`
	Model        string         `yaml:"model"`
	Instructions string         `yaml:"instructions"` // path to markdown file, default ./instructions.md
	Limits       Limits         `yaml:"limits"`
	Permissions  Permissions    `yaml:"permissions"`
	Config       map[string]any `yaml:"config"`    // merged into AgentDefinition.config
	Tools        []string       `yaml:"tools"`     // builtin names or ./tools/*.ts|js|py paths
	Skills       []string       `yaml:"skills"`    // ./skills/<name> directories
	Subagents    []string       `yaml:"subagents"` // ./subagents/<name> directories
	Triggers     []Trigger      `yaml:"triggers"`
	Channels     []yaml.Node    `yaml:"channels"` // parsed but not synced in the beta
}

type Limits struct {
	MaxTurns            int `yaml:"max_turns"`
	MaxToolCallsPerTurn int `yaml:"max_tool_calls_per_turn"`
	MaxSteps            int `yaml:"max_steps"`
}

type Permissions struct {
	TaskMode string `yaml:"task_mode"` // ask | always | deny
}

type Trigger struct {
	Type     string `yaml:"type"` // cron | webhook | event
	Name     string `yaml:"name"`
	Schedule string `yaml:"schedule"` // cron expression
	Timezone string `yaml:"timezone"`
	Input    string `yaml:"input"` // input template
	Event    string `yaml:"event"` // for type: event
}

// ToolFile is a local custom tool destined for the functions runtime.
type ToolFile struct {
	Name    string // function/tool name, derived from the file basename
	Path    string // path as written in agent.yaml
	Runtime string // nodejs20 | deno | python3
	Code    string
	// Parameters is the optional JSON-schema sidecar (<file>.params.json).
	Parameters map[string]any
}

// Skill is a local SKILL.md destined for inline agent skills config.
type Skill struct {
	Name        string
	Description string
	Content     string
}

// Project is a fully loaded, validated agent project.
type Project struct {
	Dir          string
	Config       Config
	Instructions string
	BuiltinTools []string
	ToolFiles    []ToolFile
	Skills       []Skill
	// Subagents are nested projects declared via `subagents:`. Each deploys
	// as its own agent definition in subagent mode, linked to this one as a
	// subordinate. A subagent may not declare subagents of its own.
	Subagents []*Project
}

// maxSubagentDepth allows exactly one level of nesting: a root project may
// declare subagents, but those may not nest further. The platform links
// parent to child as a flat subordinate relation, so deeper trees would
// have no faithful representation on deploy or pull.
const maxSubagentDepth = 1

var toolNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)

// Load reads and validates the agent project rooted at dir.
func Load(dir string) (*Project, error) {
	return load(dir, 0)
}

func load(dir string, depth int) (*Project, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}

	raw, err := os.ReadFile(filepath.Join(abs, "agent.yaml"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no agent.yaml in %s (run `evs init` to scaffold a project)", dir)
		}
		return nil, err
	}

	var cfg Config
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("agent.yaml: %w", err)
	}

	if strings.TrimSpace(cfg.Name) == "" {
		return nil, fmt.Errorf("agent.yaml: name is required")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, fmt.Errorf("agent.yaml: model is required")
	}
	switch cfg.Permissions.TaskMode {
	case "", "ask", "always", "deny":
	default:
		return nil, fmt.Errorf("agent.yaml: permissions.task_mode must be ask, always or deny")
	}

	p := &Project{Dir: abs, Config: cfg}

	// Instructions markdown -> system prompt.
	insPath := cfg.Instructions
	if insPath == "" {
		insPath = "instructions.md"
	}
	insBytes, err := os.ReadFile(p.resolve(insPath))
	if err != nil {
		return nil, fmt.Errorf("instructions file %s: %w", insPath, err)
	}
	p.Instructions = strings.TrimSpace(string(insBytes))
	if p.Instructions == "" {
		return nil, fmt.Errorf("instructions file %s is empty", insPath)
	}

	// Tools: local files vs builtin names.
	seen := map[string]struct{}{}
	for _, entry := range cfg.Tools {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if !strings.HasPrefix(entry, "./") && !strings.HasPrefix(entry, "tools/") {
			p.BuiltinTools = append(p.BuiltinTools, entry)
			continue
		}
		tf, err := p.loadToolFile(entry)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[tf.Name]; dup {
			return nil, fmt.Errorf("duplicate tool name %q", tf.Name)
		}
		seen[tf.Name] = struct{}{}
		p.ToolFiles = append(p.ToolFiles, *tf)
	}

	// Skills directories.
	for _, entry := range cfg.Skills {
		skill, err := p.loadSkill(entry)
		if err != nil {
			return nil, err
		}
		p.Skills = append(p.Skills, *skill)
	}

	// Subagent directories: each is a full project in its own right.
	if len(cfg.Subagents) > 0 && depth >= maxSubagentDepth {
		return nil, fmt.Errorf("subagent %q may not declare subagents of its own", cfg.Name)
	}
	seenSub := map[string]struct{}{}
	for _, entry := range cfg.Subagents {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		sub, err := load(p.resolve(entry), depth+1)
		if err != nil {
			return nil, fmt.Errorf("subagent %s: %w", entry, err)
		}
		if sub.Config.Name == cfg.Name {
			return nil, fmt.Errorf("subagent %s: name %q collides with its parent", entry, sub.Config.Name)
		}
		if _, dup := seenSub[sub.Config.Name]; dup {
			return nil, fmt.Errorf("duplicate subagent name %q", sub.Config.Name)
		}
		seenSub[sub.Config.Name] = struct{}{}
		p.Subagents = append(p.Subagents, sub)
	}

	// Triggers.
	for i, t := range cfg.Triggers {
		switch t.Type {
		case "cron":
			if strings.TrimSpace(t.Schedule) == "" {
				return nil, fmt.Errorf("triggers[%d]: cron trigger needs schedule", i)
			}
		case "webhook", "event":
		default:
			return nil, fmt.Errorf("triggers[%d]: type must be cron, webhook or event", i)
		}
	}

	return p, nil
}

func (p *Project) resolve(rel string) string {
	return filepath.Join(p.Dir, filepath.FromSlash(strings.TrimPrefix(rel, "./")))
}

func (p *Project) loadToolFile(entry string) (*ToolFile, error) {
	path := p.resolve(entry)
	code, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("tool %s: %w", entry, err)
	}

	base := filepath.Base(path)
	ext := filepath.Ext(base)
	name := strings.TrimSuffix(base, ext)
	if !toolNameRe.MatchString(name) {
		return nil, fmt.Errorf("tool file %s: name %q must match %s (lowercase snake_case)", entry, name, toolNameRe)
	}

	var runtime string
	switch ext {
	case ".ts":
		runtime = "deno" // runs TypeScript natively, no build step
	case ".js", ".mjs":
		runtime = "nodejs20"
	case ".py":
		runtime = "python3"
	default:
		return nil, fmt.Errorf("tool file %s: unsupported extension %q (use .ts, .js or .py)", entry, ext)
	}

	tf := &ToolFile{Name: name, Path: entry, Runtime: runtime, Code: string(code)}

	// Optional JSON-schema sidecar: tools/<name>.params.json
	sidecar := strings.TrimSuffix(path, ext) + ".params.json"
	if data, err := os.ReadFile(sidecar); err == nil {
		var params map[string]any
		if err := unmarshalJSON(data, &params); err != nil {
			return nil, fmt.Errorf("tool %s: invalid params sidecar %s: %w", entry, filepath.Base(sidecar), err)
		}
		tf.Parameters = params
	}
	return tf, nil
}

func (p *Project) loadSkill(entry string) (*Skill, error) {
	dir := p.resolve(entry)
	content, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return nil, fmt.Errorf("skill %s: %w", entry, err)
	}

	name := filepath.Base(dir)
	description := ""
	body := string(content)

	// Optional YAML frontmatter: name + description override the directory name.
	if strings.HasPrefix(body, "---\n") {
		if end := strings.Index(body[4:], "\n---"); end >= 0 {
			var fm struct {
				Name        string `yaml:"name"`
				Description string `yaml:"description"`
			}
			if err := yaml.Unmarshal([]byte(body[4:4+end]), &fm); err == nil {
				if fm.Name != "" {
					name = fm.Name
				}
				description = fm.Description
			}
		}
	}

	return &Skill{Name: name, Description: description, Content: body}, nil
}

// Hash returns a stable digest of the compiled desired state; stored in the
// deployed agent's config so `evs deploy` can detect dashboard drift.
func (p *Project) Hash() string {
	h := sha256.New()
	write := func(parts ...string) {
		for _, s := range parts {
			h.Write([]byte(s))
			h.Write([]byte{0})
		}
	}
	write(p.Config.Name, p.Config.Description, p.Config.Model, p.Instructions,
		p.Config.Permissions.TaskMode,
		fmt.Sprint(p.Config.Limits.MaxTurns, p.Config.Limits.MaxToolCallsPerTurn, p.Config.Limits.MaxSteps))

	builtins := append([]string(nil), p.BuiltinTools...)
	sort.Strings(builtins)
	write(builtins...)
	for _, tf := range p.ToolFiles {
		write(tf.Name, tf.Runtime, tf.Code)
	}
	for _, s := range p.Skills {
		write(s.Name, s.Content)
	}
	for _, t := range p.Config.Triggers {
		write(t.Type, t.Name, t.Schedule, t.Timezone, t.Input, t.Event)
	}
	// Fold each subagent's own digest in so a change inside a nested project
	// drifts the parent too.
	for _, s := range p.Subagents {
		write(s.Config.Name, s.Hash())
	}
	return hex.EncodeToString(h.Sum(nil))
}
