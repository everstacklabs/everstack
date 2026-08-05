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
	"encoding/json"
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
	Type          string `yaml:"type" json:"type"` // cron | webhook | event
	Name          string `yaml:"name" json:"name"`
	Schedule      string `yaml:"schedule" json:"schedule,omitempty"` // cron expression
	Timezone      string `yaml:"timezone" json:"timezone,omitempty"`
	Input         string `yaml:"input" json:"input,omitempty"` // input template
	Event         string `yaml:"event" json:"event,omitempty"` // for type: event
	SourceAgentID string `yaml:"source_agent_id,omitempty" json:"source_agent_id,omitempty"`
	Enabled       *bool  `yaml:"enabled,omitempty" json:"enabled"`
}

// IsEnabled returns the effective trigger state. Trigger creation defaults to
// enabled, so an omitted enabled field in agent.yaml means true.
func (t Trigger) IsEnabled() bool {
	return t.Enabled == nil || *t.Enabled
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

// ValidateToolName validates the tenant-global Function name emitted for a
// local tool. Pull uses the same contract so it never exports a project that
// deploy cannot load again.
func ValidateToolName(name string) error {
	if !toolNameRe.MatchString(name) {
		return fmt.Errorf("name %q must match %s (lowercase snake_case)", name, toolNameRe)
	}
	return nil
}

// Load reads and validates the agent project rooted at dir.
func Load(dir string) (*Project, error) {
	p, err := load(dir, 0)
	if err != nil {
		return nil, err
	}
	if err := validateDeploymentAgentNames(p); err != nil {
		return nil, err
	}
	if err := validateDeploymentToolNames(p); err != nil {
		return nil, err
	}
	return p, nil
}

func load(dir string, depth int) (*Project, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}

	p := &Project{Dir: abs}
	agentYAML, err := lexicalProjectPath(abs, "agent.yaml")
	if err != nil {
		return nil, fmt.Errorf("agent.yaml: %w", err)
	}
	if _, err := os.Lstat(agentYAML); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no agent.yaml in %s (run `evs init` to scaffold a project)", dir)
		}
		return nil, err
	}
	agentYAML, err = p.resolve("agent.yaml")
	if err != nil {
		return nil, fmt.Errorf("agent.yaml: %w", err)
	}
	raw, err := os.ReadFile(agentYAML)
	if err != nil {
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
	case "":
		cfg.Permissions.TaskMode = "ask"
	case "ask", "always", "deny":
	default:
		return nil, fmt.Errorf("agent.yaml: permissions.task_mode must be ask, always or deny")
	}
	if _, reserved := cfg.Config[projectMetaKey]; reserved {
		return nil, fmt.Errorf("agent.yaml: config.%s is reserved for deployment metadata", projectMetaKey)
	}
	if _, err := json.Marshal(cfg.Config); err != nil {
		return nil, fmt.Errorf("agent.yaml: config must be JSON-compatible: %w", err)
	}
	for name, value := range map[string]int{
		"max_turns":               cfg.Limits.MaxTurns,
		"max_tool_calls_per_turn": cfg.Limits.MaxToolCallsPerTurn,
		"max_steps":               cfg.Limits.MaxSteps,
	} {
		if value < 0 || int64(value) > int64(1<<31-1) {
			return nil, fmt.Errorf("agent.yaml: limits.%s must be between 0 and %d", name, int64(1<<31-1))
		}
	}

	p.Config = cfg

	// Instructions markdown -> system prompt.
	insPath := cfg.Instructions
	if insPath == "" {
		insPath = "instructions.md"
	}
	resolvedInstructions, err := p.resolve(insPath)
	if err != nil {
		return nil, fmt.Errorf("instructions file %s: %w", insPath, err)
	}
	insBytes, err := os.ReadFile(resolvedInstructions)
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
			if _, dup := seen[entry]; dup {
				return nil, fmt.Errorf("duplicate tool name %q", entry)
			}
			seen[entry] = struct{}{}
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
	seenSkills := map[string]struct{}{}
	for _, entry := range cfg.Skills {
		skill, err := p.loadSkill(entry)
		if err != nil {
			return nil, err
		}
		if _, dup := seenSkills[skill.Name]; dup {
			return nil, fmt.Errorf("duplicate skill name %q", skill.Name)
		}
		seenSkills[skill.Name] = struct{}{}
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
		subDir, err := p.resolve(entry)
		if err != nil {
			return nil, fmt.Errorf("subagent %s: %w", entry, err)
		}
		sub, err := load(subDir, depth+1)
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
	seenTriggers := map[string]struct{}{}
	for i, t := range cfg.Triggers {
		switch t.Type {
		case "cron":
			if strings.TrimSpace(t.Schedule) == "" {
				return nil, fmt.Errorf("triggers[%d]: cron trigger needs schedule", i)
			}
		case "webhook":
		case "event":
			if strings.TrimSpace(t.Event) == "" || strings.TrimSpace(t.SourceAgentID) == "" {
				return nil, fmt.Errorf("triggers[%d]: event trigger needs event and source_agent_id", i)
			}
		default:
			return nil, fmt.Errorf("triggers[%d]: type must be cron, webhook or event", i)
		}
		name := strings.TrimSpace(t.Name)
		if name == "" {
			name = fmt.Sprintf("%s-%s-%d", cfg.Name, t.Type, i+1)
		}
		if _, dup := seenTriggers[name]; dup {
			return nil, fmt.Errorf("triggers[%d]: duplicate effective trigger name %q", i, name)
		}
		seenTriggers[name] = struct{}{}
		cfg.Triggers[i].Name = name
		// CreateAgentTrigger normalizes an omitted timezone to UTC. Normalize
		// before hashing and comparison so an unchanged redeploy is a no-op.
		if strings.TrimSpace(t.Timezone) == "" {
			cfg.Triggers[i].Timezone = "UTC"
		}
		if t.Enabled == nil {
			enabled := true
			cfg.Triggers[i].Enabled = &enabled
		}
	}
	p.Config = cfg

	return p, nil
}

// validateDeploymentAgentNames protects the tenant-global agent namespace.
// Duplicate graph names must fail before the deployment preflight can mutate
// the first of two definitions with the same name.
func validateDeploymentAgentNames(root *Project) error {
	owners := map[string]string{}
	var walk func(*Project) error
	walk = func(p *Project) error {
		if owner := owners[p.Config.Name]; owner != "" {
			return fmt.Errorf("agent name %q is declared by both %s and %s", p.Config.Name, owner, p.Dir)
		}
		owners[p.Config.Name] = p.Dir
		for _, sub := range p.Subagents {
			if err := walk(sub); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(root)
}

// validateDeploymentToolNames protects the tenant-global functions namespace.
// A local tool file compiles to a Function by basename, so two projects in the
// same parent/subagent graph cannot safely define the same name twice. Plain
// name references may intentionally point at the one graph-owned Function,
// which is how shared parent/subagent tools round-trip.
func validateDeploymentToolNames(root *Project) error {
	localOwners := map[string]string{}
	var walk func(*Project) error
	walk = func(p *Project) error {
		for _, tool := range p.ToolFiles {
			if owner := localOwners[tool.Name]; owner != "" {
				return fmt.Errorf("tool name %q is a local function in both agent %q and agent %q", tool.Name, owner, p.Config.Name)
			}
			localOwners[tool.Name] = p.Config.Name
		}
		for _, sub := range p.Subagents {
			if err := walk(sub); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(root)
}

const projectMetaKey = "agentproject"

func (p *Project) resolve(rel string) (string, error) {
	candidate, err := lexicalProjectPath(p.Dir, rel)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	if !pathWithin(p.Dir, resolved) {
		return "", fmt.Errorf("path %q must stay within its project directory", rel)
	}
	return resolved, nil
}

func lexicalProjectPath(root, rel string) (string, error) {
	if strings.TrimSpace(rel) == "" {
		return "", fmt.Errorf("project path is empty")
	}
	native := filepath.FromSlash(rel)
	if filepath.IsAbs(native) || filepath.VolumeName(native) != "" {
		return "", fmt.Errorf("path %q must stay within its project directory", rel)
	}
	for _, part := range strings.Split(native, string(filepath.Separator)) {
		if part == ".." {
			return "", fmt.Errorf("path %q must stay within its project directory", rel)
		}
	}
	candidate := filepath.Join(root, filepath.Clean(native))
	if !pathWithin(root, candidate) {
		return "", fmt.Errorf("path %q must stay within its project directory", rel)
	}
	return candidate, nil
}

func pathWithin(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func (p *Project) loadToolFile(entry string) (*ToolFile, error) {
	path, err := p.resolve(entry)
	if err != nil {
		return nil, fmt.Errorf("tool %s: %w", entry, err)
	}
	code, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("tool %s: %w", entry, err)
	}

	base := filepath.Base(path)
	ext := filepath.Ext(base)
	name := strings.TrimSuffix(base, ext)
	if err := ValidateToolName(name); err != nil {
		return nil, fmt.Errorf("tool file %s: %w", entry, err)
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
	sidecarEntry := strings.TrimSuffix(entry, filepath.Ext(entry)) + ".params.json"
	sidecar, err := lexicalProjectPath(p.Dir, sidecarEntry)
	if err != nil {
		return nil, fmt.Errorf("tool %s: params sidecar: %w", entry, err)
	}
	if _, err := os.Lstat(sidecar); err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("tool %s: params sidecar: %w", entry, err)
		}
	} else {
		sidecar, err = p.resolve(sidecarEntry)
		if err != nil {
			return nil, fmt.Errorf("tool %s: params sidecar: %w", entry, err)
		}
		data, err := os.ReadFile(sidecar)
		if err != nil {
			return nil, fmt.Errorf("tool %s: params sidecar: %w", entry, err)
		}
		var params map[string]any
		if err := unmarshalJSON(data, &params); err != nil {
			return nil, fmt.Errorf("tool %s: invalid params sidecar %s: %w", entry, filepath.Base(sidecar), err)
		}
		tf.Parameters = params
	}
	return tf, nil
}

func (p *Project) loadSkill(entry string) (*Skill, error) {
	dir, err := p.resolve(entry)
	if err != nil {
		return nil, fmt.Errorf("skill %s: %w", entry, err)
	}
	skillFile, err := p.resolve(filepath.ToSlash(filepath.Join(entry, "SKILL.md")))
	if err != nil {
		return nil, fmt.Errorf("skill %s: %w", entry, err)
	}
	content, err := os.ReadFile(skillFile)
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
// deployed agent's config so `evs deploy` can identify the exact local state
// that produced a deployment stamp. Raw source paths and channels are omitted:
// paths do not reach the API, and channels are not compiled by the CLI beta.
func (p *Project) Hash() string {
	builtins := append([]string(nil), p.BuiltinTools...)
	sort.Strings(builtins)

	type toolState struct {
		Name       string         `json:"name"`
		Runtime    string         `json:"runtime"`
		Code       string         `json:"code"`
		Parameters map[string]any `json:"parameters,omitempty"`
	}
	tools := make([]toolState, 0, len(p.ToolFiles))
	for _, tf := range p.ToolFiles {
		tool := toolState{Name: tf.Name, Runtime: tf.Runtime, Code: tf.Code}
		if len(tf.Parameters) > 0 {
			tool.Parameters = tf.Parameters
		}
		tools = append(tools, tool)
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })

	type skillState struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		Content     string `json:"content"`
	}
	skills := make([]skillState, 0, len(p.Skills))
	for _, s := range p.Skills {
		skills = append(skills, skillState{Name: s.Name, Description: s.Description, Content: s.Content})
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })

	type subagentState struct {
		Name string `json:"name"`
		Hash string `json:"hash"`
	}
	subagents := make([]subagentState, 0, len(p.Subagents))
	for _, s := range p.Subagents {
		subagents = append(subagents, subagentState{Name: s.Config.Name, Hash: s.Hash()})
	}
	sort.Slice(subagents, func(i, j int) bool { return subagents[i].Name < subagents[j].Name })

	triggers := append([]Trigger(nil), p.Config.Triggers...)
	sort.Slice(triggers, func(i, j int) bool { return triggers[i].Name < triggers[j].Name })

	state := struct {
		Name         string          `json:"name"`
		Description  string          `json:"description,omitempty"`
		Model        string          `json:"model"`
		Instructions string          `json:"instructions"`
		Limits       Limits          `json:"limits"`
		Permissions  Permissions     `json:"permissions"`
		Config       map[string]any  `json:"config,omitempty"`
		BuiltinTools []string        `json:"builtin_tools,omitempty"`
		Tools        []toolState     `json:"tools,omitempty"`
		Skills       []skillState    `json:"skills,omitempty"`
		Triggers     []Trigger       `json:"triggers,omitempty"`
		Subagents    []subagentState `json:"subagents,omitempty"`
	}{
		Name:         p.Config.Name,
		Description:  p.Config.Description,
		Model:        p.Config.Model,
		Instructions: p.Instructions,
		Limits:       p.Config.Limits,
		Permissions:  p.Config.Permissions,
		Config:       p.Config.Config,
		BuiltinTools: builtins,
		Tools:        tools,
		Skills:       skills,
		Triggers:     triggers,
		Subagents:    subagents,
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		// Loaded projects are validated as JSON-compatible, and tool sidecars
		// originate as JSON. Keep Hash total for programmatically constructed
		// Projects while still producing a deterministic failure digest.
		encoded = []byte("invalid-project-state:" + err.Error())
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
