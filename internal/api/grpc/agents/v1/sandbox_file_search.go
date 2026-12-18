package v1

// Sandbox content-search + global-replace (#290) — ConnectRPC.
//
// Migrated from raw mux handlers. Auth + tenant/instance ownership are enforced
// by the AgentsService interceptor chain; these methods only carry the logic.

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// Request values reach these scripts only as positional parameters. They must
// never be formatted into the script text, where the shell would run them.
const (
	// ripgrep --json when available, grep fallback. Cap at 500 matches / 8MB.
	contentSearchScript = `if command -v rg >/dev/null 2>&1; then
  rg --json -n -m 500 -e "$1" -- "$2" 2>/dev/null | head -c 8388608
else
  grep -rn -m 500 -e "$1" -- "$2" 2>/dev/null | head -c 8388608
fi`

	replacePreviewScript = `grep -rn -e "$1" -- "$2" 2>/dev/null | head -200`

	replaceScript = `find "$3" -type f -print0 | xargs -0 -r perl -pi -e "$4" -- "$1" "$2" 2>/dev/null && echo "done"`

	// replaceProgram takes the pattern and the replacement as its first two
	// arguments. The pattern is compiled before any file is opened, because
	// perl -i has already emptied a file by the time a later error stops it.
	// A pattern held in a variable cannot contain (?{ code }). The
	// replacement supports $1, ${1}, $&, \1, \n, \r and \t, and nothing
	// else in it is evaluated.
	replaceProgram = `BEGIN { $p = shift; $p = qr/$p/; $r = shift; %c = (n => "\n", r => "\r", t => "\t"); }
s{$p}{
  my @g = ($&, map { ${$_} } 1 .. $#+);
  my $o = $r;
  $o =~ s/\\([1-9])|\\(.)|\$(\d+)|\$\{(\d+)\}|\$&/
    defined $2 ? (exists $c{$2} ? $c{$2} : $2) : do {
      my $n = defined $1 ? $1 : defined $3 ? $3 : defined $4 ? $4 : 0;
      defined $g[$n] ? $g[$n] : "" }/gesx;
  $o }ge`
)

// ContentSearch greps file contents inside a sandbox (ripgrep, grep fallback).
func (s *Server) ContentSearch(
	ctx context.Context,
	req *connect.Request[agentspb.ContentSearchRequest],
) (*connect.Response[agentspb.ContentSearchResponse], error) {
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errSandboxNotEnabled)
	}
	msg := req.Msg
	if msg.GetPattern() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("pattern is required"))
	}
	_, sessionID, err := s.resolveSandbox(ctx, msg.GetSandboxId())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}

	searchPath := msg.GetPath()
	if searchPath == "" {
		searchPath = "."
	}

	execCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result, err := s.sandboxMgr.Exec(execCtx, sessionID, sandbox.ExecRequest{
		Command:   []string{"/bin/sh", "-c", contentSearchScript, "sh", msg.GetPattern(), searchPath},
		Timeout:   25,
		SilentLog: true, // code-search plumbing; not user activity
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("search failed: %w", err))
	}

	matches := make([]*agentspb.SearchMatch, 0)
	for _, line := range strings.Split(strings.TrimSpace(result.Stdout), "\n") {
		if line == "" {
			continue
		}
		// rg --json: one JSON object per line.
		var rgMsg map[string]interface{}
		if json.Unmarshal([]byte(line), &rgMsg) == nil {
			if rgMsg["type"] == "match" {
				if data, ok := rgMsg["data"].(map[string]interface{}); ok {
					path := ""
					if p, ok := data["path"].(map[string]interface{}); ok {
						path, _ = p["text"].(string)
					}
					lineNum := 0
					if ln, ok := data["line_number"].(float64); ok {
						lineNum = int(ln)
					}
					matchText := ""
					if lt, ok := data["lines"].(map[string]interface{}); ok {
						matchText, _ = lt["text"].(string)
					}
					matches = append(matches, &agentspb.SearchMatch{
						Path: path, Line: int32(lineNum),
						MatchText: strings.TrimRight(matchText, "\n"),
					})
				}
			}
			continue
		}
		// grep fallback: path:line:text.
		parts := strings.SplitN(line, ":", 3)
		if len(parts) == 3 {
			lineNum, _ := strconv.Atoi(parts[1])
			matches = append(matches, &agentspb.SearchMatch{
				Path: parts[0], Line: int32(lineNum),
				MatchText: strings.TrimRight(parts[2], "\n"),
			})
		}
	}

	return connect.NewResponse(&agentspb.ContentSearchResponse{
		Matches: matches,
		Total:   int32(len(matches)),
		Pattern: msg.GetPattern(),
		Path:    searchPath,
	}), nil
}

// GlobalReplace performs find-and-replace across files in a sandbox.
func (s *Server) GlobalReplace(
	ctx context.Context,
	req *connect.Request[agentspb.GlobalReplaceRequest],
) (*connect.Response[agentspb.GlobalReplaceResponse], error) {
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errSandboxNotEnabled)
	}
	msg := req.Msg
	if msg.GetPattern() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("pattern is required"))
	}
	_, sessionID, err := s.resolveSandbox(ctx, msg.GetSandboxId())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}

	searchPath := msg.GetPath()
	if searchPath == "" {
		searchPath = "."
	}

	cmd := []string{"/bin/sh", "-c", replacePreviewScript, "sh", msg.GetPattern(), searchPath}
	if !msg.GetDryRun() {
		cmd = []string{"/bin/sh", "-c", replaceScript, "sh", msg.GetPattern(), msg.GetReplacement(), sandbox.FindRoot(searchPath), replaceProgram}
	}

	execCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	result, err := s.sandboxMgr.Exec(execCtx, sessionID, sandbox.ExecRequest{
		Command:   cmd,
		Timeout:   55,
		SilentLog: true, // search-and-replace plumbing; not user activity
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("replace failed: %w", err))
	}

	return connect.NewResponse(&agentspb.GlobalReplaceResponse{
		DryRun:      msg.GetDryRun(),
		Pattern:     msg.GetPattern(),
		Replacement: msg.GetReplacement(),
		Path:        searchPath,
		Output:      strings.TrimSpace(result.Stdout),
		ExitCode:    int32(result.ExitCode),
	}), nil
}
