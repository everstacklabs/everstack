package agentproject

import (
	"os"
	"path/filepath"
	"testing"
)

func scaffold(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const validYAML = `name: support-bot
description: Test agent
model: claude-sonnet-5
limits:
  max_turns: 30
permissions:
  task_mode: ask
config:
  temperature: 0.2
tools:
  - web_search
  - ./tools/lookup.ts
  - ./tools/refund.py
skills:
  - ./skills/billing
triggers:
  - type: cron
    name: daily
    schedule: "0 9 * * *"
    input: "Daily summary"
  - type: webhook
    name: inbound
`

func validProject(t *testing.T) string {
	return scaffold(t, map[string]string{
		"agent.yaml":              validYAML,
		"instructions.md":         "# Role\nBe helpful.",
		"tools/lookup.ts":         "export default async (args) => args;",
		"tools/refund.py":         "def handler(args):\n    return args\n",
		"skills/billing/SKILL.md": "---\nname: billing\ndescription: Billing playbook\n---\n\n# Billing\nRefund policy...",
	})
}

func TestLoadValidProject(t *testing.T) {
	p, err := Load(validProject(t))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if p.Config.Name != "support-bot" || p.Config.Model != "claude-sonnet-5" {
		t.Errorf("config parsed wrong: %+v", p.Config)
	}
	if p.Instructions != "# Role\nBe helpful." {
		t.Errorf("instructions = %q", p.Instructions)
	}
	if len(p.BuiltinTools) != 1 || p.BuiltinTools[0] != "web_search" {
		t.Errorf("builtins = %v", p.BuiltinTools)
	}
	if len(p.ToolFiles) != 2 {
		t.Fatalf("tool files = %d", len(p.ToolFiles))
	}
	if p.ToolFiles[0].Name != "lookup" || p.ToolFiles[0].Runtime != "deno" {
		t.Errorf("ts tool: %+v", p.ToolFiles[0])
	}
	if p.ToolFiles[1].Name != "refund" || p.ToolFiles[1].Runtime != "python3" {
		t.Errorf("py tool: %+v", p.ToolFiles[1])
	}
	if len(p.Skills) != 1 || p.Skills[0].Name != "billing" || p.Skills[0].Description != "Billing playbook" {
		t.Errorf("skills = %+v", p.Skills)
	}
	if len(p.Config.Triggers) != 2 {
		t.Errorf("triggers = %+v", p.Config.Triggers)
	}
}

func TestHashStability(t *testing.T) {
	dir := validProject(t)
	p1, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p1.Hash() != p2.Hash() {
		t.Error("hash not stable across loads")
	}

	// Changing a tool file changes the hash.
	if err := os.WriteFile(filepath.Join(dir, "tools", "lookup.ts"), []byte("export default async () => 42;"), 0o644); err != nil {
		t.Fatal(err)
	}
	p3, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p3.Hash() == p1.Hash() {
		t.Error("hash did not change when tool code changed")
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	cases := map[string]map[string]string{
		"missing name": {
			"agent.yaml":      "model: m\n",
			"instructions.md": "x",
		},
		"missing model": {
			"agent.yaml":      "name: a\n",
			"instructions.md": "x",
		},
		"bad task mode": {
			"agent.yaml":      "name: a\nmodel: m\npermissions:\n  task_mode: sometimes\n",
			"instructions.md": "x",
		},
		"missing instructions": {
			"agent.yaml": "name: a\nmodel: m\n",
		},
		"unknown yaml key": {
			"agent.yaml":      "name: a\nmodel: m\ninstruction: typo.md\n",
			"instructions.md": "x",
		},
		"cron without schedule": {
			"agent.yaml":      "name: a\nmodel: m\ntriggers:\n  - type: cron\n",
			"instructions.md": "x",
		},
		"bad tool extension": {
			"agent.yaml":      "name: a\nmodel: m\ntools:\n  - ./tools/x.rb\n",
			"instructions.md": "x",
			"tools/x.rb":      "puts 1",
		},
	}
	for label, files := range cases {
		if _, err := Load(scaffold(t, files)); err == nil {
			t.Errorf("%s: expected error", label)
		}
	}
}

const parentWithSubagentYAML = `name: support-bot
model: claude-sonnet-5
tools:
  - web_search
subagents:
  - ./subagents/risk-reviewer
`

const riskReviewerYAML = `name: risk-reviewer
model: claude-haiku-4-5
tools:
  - ./tools/score.py
`

func projectWithSubagent(t *testing.T) string {
	return scaffold(t, map[string]string{
		"agent.yaml":                              parentWithSubagentYAML,
		"instructions.md":                         "Parent role.",
		"subagents/risk-reviewer/agent.yaml":      riskReviewerYAML,
		"subagents/risk-reviewer/instructions.md": "Assess risk.",
		"subagents/risk-reviewer/tools/score.py":  "def handler(args):\n    return args\n",
	})
}

func TestLoadSubagents(t *testing.T) {
	p, err := Load(projectWithSubagent(t))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(p.Subagents) != 1 {
		t.Fatalf("subagents = %d", len(p.Subagents))
	}
	sub := p.Subagents[0]
	if sub.Config.Name != "risk-reviewer" || sub.Config.Model != "claude-haiku-4-5" {
		t.Errorf("subagent config: %+v", sub.Config)
	}
	if sub.Instructions != "Assess risk." {
		t.Errorf("subagent instructions = %q", sub.Instructions)
	}
	// Paths inside a subagent resolve against the subagent directory.
	if len(sub.ToolFiles) != 1 || sub.ToolFiles[0].Name != "score" || sub.ToolFiles[0].Runtime != "python3" {
		t.Errorf("subagent tools = %+v", sub.ToolFiles)
	}
}

func TestSubagentChangeDriftsParentHash(t *testing.T) {
	dir := projectWithSubagent(t)
	p1, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "subagents", "risk-reviewer", "instructions.md")
	if err := os.WriteFile(path, []byte("Assess risk carefully."), 0o644); err != nil {
		t.Fatal(err)
	}
	p2, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p1.Hash() == p2.Hash() {
		t.Error("parent hash unchanged after a subagent changed")
	}
}

func TestLoadRejectsBadSubagents(t *testing.T) {
	cases := map[string]map[string]string{
		"nested subagents exceed one level": {
			"agent.yaml":                                               parentWithSubagentYAML,
			"instructions.md":                                          "Parent role.",
			"subagents/risk-reviewer/agent.yaml":                       "name: risk-reviewer\nmodel: m\nsubagents:\n  - ./subagents/deeper\n",
			"subagents/risk-reviewer/instructions.md":                  "x",
			"subagents/risk-reviewer/subagents/deeper/agent.yaml":      "name: deeper\nmodel: m\n",
			"subagents/risk-reviewer/subagents/deeper/instructions.md": "x",
		},
		"subagent name collides with parent": {
			"agent.yaml":                     "name: support-bot\nmodel: m\nsubagents:\n  - ./subagents/dupe\n",
			"instructions.md":                "x",
			"subagents/dupe/agent.yaml":      "name: support-bot\nmodel: m\n",
			"subagents/dupe/instructions.md": "x",
		},
		"duplicate subagent names": {
			"agent.yaml":                  "name: parent\nmodel: m\nsubagents:\n  - ./subagents/a\n  - ./subagents/b\n",
			"instructions.md":             "x",
			"subagents/a/agent.yaml":      "name: same\nmodel: m\n",
			"subagents/a/instructions.md": "x",
			"subagents/b/agent.yaml":      "name: same\nmodel: m\n",
			"subagents/b/instructions.md": "x",
		},
		"missing subagent directory": {
			"agent.yaml":      "name: parent\nmodel: m\nsubagents:\n  - ./subagents/nope\n",
			"instructions.md": "x",
		},
	}
	for label, files := range cases {
		if _, err := Load(scaffold(t, files)); err == nil {
			t.Errorf("%s: expected error", label)
		}
	}
}

func TestLoadMissingProject(t *testing.T) {
	_, err := Load(t.TempDir())
	if err == nil || !contains(err.Error(), "evs init") {
		t.Errorf("expected scaffold hint, got %v", err)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
