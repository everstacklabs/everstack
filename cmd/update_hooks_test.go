package cmd

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/updatecheck"
	"github.com/spf13/cobra"
)

func TestShouldCheckForUpdatesSkipsNonInteractiveAndInternalCommands(t *testing.T) {
	restore := setUpdateHookDependencies(t, true)
	defer restore()
	root := New(io.Discard, strings.NewReader(""), nil, nil)

	for _, name := range []string{
		"completion",
		"version",
		"update",
		"serve",
		"migrate",
		"backfill-eval-hashes",
		"backfill-storage-credentials",
		"backfill-managed-storage-defaults",
		"otel",
	} {
		t.Run(name, func(t *testing.T) {
			var command *cobra.Command
			if name == "completion" {
				command = &cobra.Command{Use: name}
				root.AddCommand(command)
			} else {
				var err error
				command, _, err = root.Find([]string{name})
				if err != nil {
					t.Fatal(err)
				}
			}
			if shouldCheckForUpdates(command) {
				t.Fatalf("shouldCheckForUpdates(%s) = true", name)
			}
		})
	}

	hidden := &cobra.Command{Use: "hidden", Hidden: true}
	hidden.AddCommand(&cobra.Command{Use: "child"})
	root.AddCommand(hidden)
	if shouldCheckForUpdates(hidden.Commands()[0]) {
		t.Fatal("hidden ancestor was not skipped")
	}

	terminal := stderrIsTerminal
	stderrIsTerminal = func(io.Writer) bool { return false }
	statusCommand, _, err := root.Find([]string{"status"})
	if err != nil {
		t.Fatal(err)
	}
	if shouldCheckForUpdates(statusCommand) {
		t.Fatal("non-terminal stderr was not skipped")
	}
	stderrIsTerminal = terminal

	t.Setenv("CI", "1")
	if shouldCheckForUpdates(statusCommand) {
		t.Fatal("CI invocation was not skipped")
	}
}

func TestShouldCheckForUpdatesSkipConditions(t *testing.T) {
	restore := setUpdateHookDependencies(t, true)
	defer restore()

	newStatusCommand := func(t *testing.T) (*cobra.Command, *cobra.Command) {
		t.Helper()
		root := New(io.Discard, strings.NewReader(""), nil, nil)
		command, _, err := root.Find([]string{"status"})
		if err != nil {
			t.Fatal(err)
		}
		return root, command
	}

	_, command := newStatusCommand(t)
	if !shouldCheckForUpdates(command) {
		t.Fatal("eligible terminal command was skipped")
	}

	t.Setenv("EVS_NO_UPDATE_CHECK", "1")
	_, command = newStatusCommand(t)
	if shouldCheckForUpdates(command) {
		t.Fatal("EVS_NO_UPDATE_CHECK=1 was ignored")
	}
	t.Setenv("EVS_NO_UPDATE_CHECK", "")

	root, command := newStatusCommand(t)
	if err := root.PersistentFlags().Set("no-update-check", "true"); err != nil {
		t.Fatal(err)
	}
	if shouldCheckForUpdates(command) {
		t.Fatal("--no-update-check was ignored")
	}
	noUpdateCheck = false

	updateEdition = func() string { return "ee" }
	_, command = newStatusCommand(t)
	if shouldCheckForUpdates(command) {
		t.Fatal("non-CE edition was not skipped")
	}
	updateEdition = func() string { return "ce" }

	updateReleaseVersion = func() (string, bool) { return "", false }
	_, command = newStatusCommand(t)
	if shouldCheckForUpdates(command) {
		t.Fatal("development build was not skipped")
	}
}

func TestAutomaticUpdateHintUsesCachedRelease(t *testing.T) {
	restore := setUpdateHookDependencies(t, true)
	defer restore()
	seedUpdateCache(t, "v9.9.9")

	root := New(io.Discard, strings.NewReader(""), nil, nil)
	root.AddCommand(&cobra.Command{Use: "test-user-command", Run: func(*cobra.Command, []string) {}})
	var stderr strings.Builder
	root.SetOut(io.Discard)
	root.SetErr(&stderr)
	root.SetArgs([]string{"test-user-command"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	want := "\nA new evs release is available: v0.1.45 -> v9.9.9\nTo update, run: evs update\n"
	if stderr.String() != want {
		t.Fatalf("stderr = %q, want %q", stderr.String(), want)
	}
}

func TestAutomaticUpdateHintSkippedWhenStderrIsNotTerminal(t *testing.T) {
	restore := setUpdateHookDependencies(t, false)
	defer restore()
	seedUpdateCache(t, "v9.9.9")

	root := New(io.Discard, strings.NewReader(""), nil, nil)
	root.AddCommand(&cobra.Command{Use: "test-user-command", Run: func(*cobra.Command, []string) {}})
	var stderr strings.Builder
	root.SetOut(io.Discard)
	root.SetErr(&stderr)
	root.SetArgs([]string{"test-user-command"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestCompletionNeverStartsUpdateCheck(t *testing.T) {
	restore := setUpdateHookDependencies(t, true)
	defer restore()
	seedUpdateCache(t, "v9.9.9")
	starts := 0
	shouldStartUpdateCheck = func(*cobra.Command) bool { return true }
	startUpdateCheck = func(string) *updatecheck.Check {
		starts++
		return nil
	}

	root := New(io.Discard, strings.NewReader(""), nil, nil)
	var stdout strings.Builder
	root.SetOut(&stdout)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"__complete", "ag"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if starts != 0 {
		t.Fatalf("update check started %d times", starts)
	}
	if !strings.Contains(stdout.String(), "agents") {
		t.Fatalf("completion returned no agents candidate: %q", stdout.String())
	}
}

func setUpdateHookDependencies(t *testing.T, terminal bool) func() {
	t.Helper()
	previousTerminal := stderrIsTerminal
	previousEdition := updateEdition
	previousReleaseVersion := updateReleaseVersion
	previousStartUpdateCheck := startUpdateCheck
	previousShouldStartUpdateCheck := shouldStartUpdateCheck
	previousExecutable := updateExecutable
	previousEvalSymlinks := updateEvalSymlinks
	previousNoUpdateCheck := noUpdateCheck
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("EVS_NO_UPDATE_CHECK", "")
	t.Setenv("CI", "")
	stderrIsTerminal = func(io.Writer) bool { return terminal }
	updateEdition = func() string { return "ce" }
	updateReleaseVersion = func() (string, bool) { return "v0.1.45", true }
	startUpdateCheck = updatecheck.Start
	shouldStartUpdateCheck = shouldCheckForUpdates
	updateExecutable = func() (string, error) { return filepath.Join(home, "bin", "evs"), nil }
	updateEvalSymlinks = func(path string) (string, error) { return path, nil }
	if err := os.MkdirAll(filepath.Join(home, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	noUpdateCheck = false
	return func() {
		stderrIsTerminal = previousTerminal
		updateEdition = previousEdition
		updateReleaseVersion = previousReleaseVersion
		startUpdateCheck = previousStartUpdateCheck
		shouldStartUpdateCheck = previousShouldStartUpdateCheck
		updateExecutable = previousExecutable
		updateEvalSymlinks = previousEvalSymlinks
		noUpdateCheck = previousNoUpdateCheck
	}
}

func seedUpdateCache(t *testing.T, latest string) {
	t.Helper()
	cacheBase, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cacheBase, "everstack")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{
		"lastChecked": time.Now(),
		"latestTag":   latest,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "update-check.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}
