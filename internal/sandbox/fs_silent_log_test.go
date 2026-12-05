package sandbox

import (
	"context"
	"strings"
	"testing"
)

// silentRecordingBackend records every exec so a test can check that
// file-browser plumbing never reaches the user-facing Logs tab.
type silentRecordingBackend struct {
	Backend
	reqs []ExecRequest
}

func (b *silentRecordingBackend) Exec(_ context.Context, _ string, req ExecRequest) (*ExecResult, error) {
	b.reqs = append(b.reqs, req)
	if len(req.Command) > 0 && req.Command[0] == "realpath" {
		// Echo the paths back unresolved so the destructive-path guard passes.
		var out []string
		for _, a := range req.Command[1:] {
			if a != "-m" && a != "--" {
				out = append(out, a)
			}
		}
		return &ExecResult{Stdout: strings.Join(out, "\n") + "\n"}, nil
	}
	return &ExecResult{}, nil
}

func TestFileBrowserExecsAreSilent(t *testing.T) {
	ctx := context.Background()
	b := &silentRecordingBackend{}
	inst := &Instance{ID: "sbx_1", Config: InstanceConfig{WorkDir: "/workspace", SessionID: "sess-1"}}
	m := &SandboxManager{
		backend:            b,
		instances:          map[string]*Instance{"sess-1": inst},
		instancesBySandbox: map[string]*Instance{"sbx_1": inst},
	}

	calls := map[string]func(){
		"SearchFiles":       func() { _, _ = m.SearchFiles(ctx, "sess-1", "/workspace", "foo", 10) },
		"DeleteFile":        func() { _ = m.DeleteFile(ctx, "sess-1", []string{"/workspace/a.txt"}) },
		"MoveFile":          func() { _ = m.MoveFile(ctx, "sess-1", "/workspace/a.txt", "/workspace/b.txt") },
		"GetFileInfo":       func() { _, _ = m.GetFileInfo(ctx, "sess-1", []string{"/workspace/a.txt"}) },
		"MkdirAll":          func() { _ = m.MkdirAll(ctx, "sess-1", []string{"/workspace/d"}) },
		"DeleteDirectories": func() { _ = m.DeleteDirectories(ctx, "sess-1", []string{"/workspace/d"}) },
		"ChmodFile":         func() { _ = m.ChmodFile(ctx, "sess-1", "/workspace/a.txt", "644") },
	}
	for name, call := range calls {
		b.reqs = nil
		call()
		if len(b.reqs) == 0 {
			t.Errorf("%s: no exec recorded", name)
		}
		for _, req := range b.reqs {
			if !req.SilentLog {
				t.Errorf("%s: exec %q would be logged to the user's Logs tab", name, req.Command)
			}
		}
	}
}
