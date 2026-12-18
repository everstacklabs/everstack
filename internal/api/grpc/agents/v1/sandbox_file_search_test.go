package v1

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// hostExecBackend runs sandbox commands in a temp directory on the test host,
// so these tests cover what the shell does with a request, not just its argv.
type hostExecBackend struct {
	namedCatalogBackend
	dir string
}

func (b hostExecBackend) Exec(ctx context.Context, _ string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	cmd := exec.CommandContext(ctx, req.Command[0], req.Command[1:]...)
	cmd.Dir = b.dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return nil, err
	}
	return &sandbox.ExecResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: cmd.ProcessState.ExitCode()}, nil
}

func fileSearchServer(t *testing.T) (*Server, context.Context, string) {
	t.Helper()
	for _, bin := range []string{"sh", "grep", "find", "xargs", "perl"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s is not installed", bin)
		}
	}
	dir := t.TempDir()
	inst := &sandbox.Instance{ID: "sbx-search", Config: sandbox.InstanceConfig{SessionID: "session-search", TenantID: "tenant"}}
	mgr := sandbox.NewManager(hostExecBackend{namedCatalogBackend{name: "docker"}, dir}, sandbox.GlobalSandboxConfig{})
	mgr.SeedSessionsForTest(map[string]*sandbox.Instance{"session-search": inst})
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil) })
	return &Server{sandboxMgr: mgr}, context.WithValue(context.Background(), resolvedSandboxCtxKey{}, inst), dir
}

// commandAttempts are values that ran a command, or were read as an option,
// when they were formatted into the shell text.
var commandAttempts = []string{
	"$(touch ran)", "`touch ran`", `"; touch ran; "`, "'; touch ran; '", "x' ran; touch ran; echo '",
	"/e; system('touch ran'); s/x", "@{[system('touch ran')]}", "(?{system('touch ran')})", "--pre=touch", "-delete", "-e",
}

func TestFileSearchRequestsNeverRunAsCommands(t *testing.T) {
	for _, value := range commandAttempts {
		t.Run(value, func(t *testing.T) {
			s, ctx, dir := fileSearchServer(t)
			keep := filepath.Join(dir, "keep.txt")
			if err := os.WriteFile(keep, []byte("hello\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, search := range []*agentspb.ContentSearchRequest{
				{SandboxId: "sbx-search", Pattern: value},
				{SandboxId: "sbx-search", Pattern: "hello", Path: value},
			} {
				if _, err := s.ContentSearch(ctx, connect.NewRequest(search)); err != nil {
					t.Fatal(err)
				}
			}
			for _, dry := range []bool{true, false} {
				for _, replace := range []*agentspb.GlobalReplaceRequest{
					{SandboxId: "sbx-search", Pattern: value, Replacement: "x", DryRun: dry},
					{SandboxId: "sbx-search", Pattern: "absent", Replacement: value, DryRun: dry},
					{SandboxId: "sbx-search", Pattern: "hello", Replacement: "x", Path: value, DryRun: dry},
				} {
					if _, err := s.GlobalReplace(ctx, connect.NewRequest(replace)); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
				t.Fatal("the request ran a command")
			}
			if got, err := os.ReadFile(keep); err != nil || string(got) != "hello\n" {
				t.Fatalf("keep.txt changed: %q %v", got, err)
			}
		})
	}
}

func TestContentSearchFindsLiteralShellCharacters(t *testing.T) {
	s, ctx, dir := fileSearchServer(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ncost $HOME now\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := s.ContentSearch(ctx, connect.NewRequest(&agentspb.ContentSearchRequest{SandboxId: "sbx-search", Pattern: `cost \$HOME`}))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Msg.Matches) != 1 || out.Msg.Matches[0].Line != 2 || out.Msg.Matches[0].MatchText != "cost $HOME now" {
		t.Fatalf("matches = %v", out.Msg.Matches)
	}
}

func TestGlobalReplace(t *testing.T) {
	for name, tc := range map[string]struct {
		in, pattern, replacement, want string
		fails                          bool
	}{
		"literal":             {in: "old old\n", pattern: "old", replacement: "new", want: "new new\n"},
		"capture groups":      {in: "ab cd\n", pattern: `(\w+) (\w+)`, replacement: `$2-${1}-\1-$&`, want: "cd-ab-ab-ab cd\n"},
		"slashes":             {in: "http://a/b\n", pattern: "http://a", replacement: "https://c/d", want: "https://c/d/b\n"},
		"escaped slash":       {in: "a/b\n", pattern: `a\/b`, replacement: `c\/d`, want: "c/d\n"},
		"quotes":              {in: "it's \"x\"\n", pattern: `it's "x"`, replacement: `'y' "z"`, want: "'y' \"z\"\n"},
		"escapes":             {in: "a,b\n", pattern: ",", replacement: `\n\t`, want: "a\n\tb\n"},
		"variables stay text": {in: "x\n", pattern: "x", replacement: "@ARGV $HOME $0x", want: "@ARGV $HOME xx\n"},
		"empty replacement":   {in: "abc\n", pattern: "b", replacement: "", want: "ac\n"},
		"unmatched group":     {in: "b\n", pattern: "(a)?b", replacement: "[$1]", want: "[]\n"},
		"invalid pattern":     {in: "keep\n", pattern: "(", replacement: "x", want: "keep\n", fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, ctx, dir := fileSearchServer(t)
			file := filepath.Join(dir, "sub dir", "it's a file.txt")
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(tc.in), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := s.GlobalReplace(ctx, connect.NewRequest(&agentspb.GlobalReplaceRequest{SandboxId: "sbx-search", Pattern: tc.pattern, Replacement: tc.replacement, Path: "sub dir"}))
			if err != nil {
				t.Fatal(err)
			}
			if failed := out.Msg.ExitCode != 0 || !strings.Contains(out.Msg.Output, "done"); failed != tc.fails {
				t.Fatalf("failed = %v, response %v", failed, out.Msg)
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != tc.want {
				t.Fatalf("file = %q %v, want %q", got, err, tc.want)
			}
		})
	}
}
