package cmd

import (
	"io"
	"strings"
	"testing"
)

func TestUserFacingCommandsAcceptGlobalFlags(t *testing.T) {
	commands := [][]string{
		{"agents"},
		{"sandbox"},
		{"database", "list"},
		{"database", "connect"},
		{"database", "proxy"},
		{"memory"},
		{"auth"},
		{"instances", "list"},
		{"instances", "use"},
		{"config"},
		{"init"},
		{"deploy"},
		{"login"},
		{"logout"},
		{"whoami"},
		{"version"},
		{"completion", "zsh"},
	}

	for _, path := range commands {
		name := strings.Join(path, " ")
		t.Run(name, func(t *testing.T) {
			root := New(io.Discard, strings.NewReader(""), nil, nil)
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			args := append([]string{"--no-update-check"}, path...)
			args = append(args,
				"--api-url", "https://example.invalid",
				"--api-key", "test-key",
				"--tenant-id", "test-tenant",
				"--output", "json",
				"--yes",
				"--no-color",
				"--help",
			)
			root.SetArgs(args)
			if err := root.Execute(); err != nil {
				t.Fatalf("evs %s with global flags: %v", name, err)
			}
		})
	}
}

func TestConnectionFlagsKeepExistingPositions(t *testing.T) {
	commands := [][]string{
		{"agents", "--api-url", "https://example.invalid", "run", "--help"},
		{"deploy", "--api-url", "https://example.invalid", "--help"},
		{"sandbox", "--api-key", "test-key", "list", "--help"},
		{"memory", "--tenant-id", "test-tenant", "collections", "list", "--help"},
	}

	for _, args := range commands {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			root := New(io.Discard, strings.NewReader(""), nil, nil)
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			root.SetArgs(append([]string{"--no-update-check"}, args...))
			if err := root.Execute(); err != nil {
				t.Fatalf("evs %s: %v", strings.Join(args, " "), err)
			}
		})
	}
}

func TestRootRegistersProjectDeploymentCommands(t *testing.T) {
	root := New(io.Discard, strings.NewReader(""), nil, nil)

	for _, name := range []string{"agents", "init", "deploy"} {
		t.Run(name, func(t *testing.T) {
			command, _, err := root.Find([]string{name})
			if err != nil {
				t.Fatalf("Find(%q): %v", name, err)
			}
			if command == root || command.Name() != name {
				t.Fatalf("Find(%q) returned %q", name, command.CommandPath())
			}
		})
	}
}

// The whole agent workflow is reachable under `evs agents`, matching the
// quickstart, in addition to the top-level `evs init` / `evs deploy`.
func TestAgentsGroupRegistersWorkflowCommands(t *testing.T) {
	root := New(io.Discard, strings.NewReader(""), nil, nil)

	for _, name := range []string{"init", "deploy", "run", "pull"} {
		t.Run(name, func(t *testing.T) {
			command, _, err := root.Find([]string{"agents", name})
			if err != nil {
				t.Fatalf("Find(agents %s): %v", name, err)
			}
			if command.CommandPath() != "evs agents "+name {
				t.Fatalf("Find(agents %s) returned %q", name, command.CommandPath())
			}
		})
	}
}

// A command group must reject a subcommand it does not have instead of
// printing help and exiting 0.
func TestCommandGroupsRejectUnknownSubcommands(t *testing.T) {
	for _, group := range []string{"agents", "sandbox", "database", "memory", "auth", "config"} {
		t.Run(group, func(t *testing.T) {
			root := New(io.Discard, strings.NewReader(""), nil, nil)
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			root.SetArgs([]string{"--no-update-check", group, "definitely-not-a-command"})
			err := root.Execute()
			if err == nil {
				t.Fatalf("evs %s definitely-not-a-command succeeded", group)
			}
			if !strings.Contains(err.Error(), `unknown command "definitely-not-a-command" for "evs `+group+`"`) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestCommandGroupWithoutArgsStillPrintsHelp(t *testing.T) {
	root := New(io.Discard, strings.NewReader(""), nil, nil)
	var out strings.Builder
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"--no-update-check", "agents"})
	if err := root.Execute(); err != nil {
		t.Fatalf("evs agents: %v", err)
	}
	if !strings.Contains(out.String(), "Available Commands:") {
		t.Fatalf("expected help output, got:\n%s", out.String())
	}
}

func TestUnknownSubcommandSuggestsNearMatch(t *testing.T) {
	root := New(io.Discard, strings.NewReader(""), nil, nil)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"--no-update-check", "agents", "depoly"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "Did you mean this?\n\tdeploy") {
		t.Fatalf("expected a deploy suggestion, got: %v", err)
	}
}
