package issues

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	issuesv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1/issuesconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type issuesHandler struct {
	issuesconnect.UnimplementedIssuesServiceHandler
	mu      sync.Mutex
	request *issuesv1.ListIssuesRequest
	empty   bool
}

func (h *issuesHandler) ListIssues(_ context.Context, req *connect.Request[issuesv1.ListIssuesRequest]) (*connect.Response[issuesv1.ListIssuesResponse], error) {
	h.mu.Lock()
	h.request = req.Msg
	h.mu.Unlock()
	if h.empty || req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&issuesv1.ListIssuesResponse{}), nil
	}
	return connect.NewResponse(&issuesv1.ListIssuesResponse{Issues: []*issuesv1.Issue{testIssue()}}), nil
}

func (h *issuesHandler) GetIssue(context.Context, *connect.Request[issuesv1.GetIssueRequest]) (*connect.Response[issuesv1.GetIssueResponse], error) {
	return connect.NewResponse(&issuesv1.GetIssueResponse{
		Issue: testIssue(), Users: 3,
		LatestEvent: &issuesv1.EventDetail{Message: "provider timed out"},
		Breadcrumbs: []*issuesv1.SpanCrumb{{Name: "llm.call", StatusCode: "Error", StatusMessage: "deadline exceeded", DurationMs: 1500}},
	}), nil
}

func testIssue() *issuesv1.Issue {
	return &issuesv1.Issue{
		Fingerprint: "fingerprint-123456", Title: "provider timeout", Category: issuesv1.IssueCategory_ISSUE_CATEGORY_TIMEOUT,
		Status: issuesv1.IssueStatus_ISSUE_STATUS_UNRESOLVED, Count: 7,
		FirstSeen: timestamppb.New(time.Date(2026, 11, 12, 8, 0, 0, 0, time.UTC)),
		LastSeen:  timestamppb.New(time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)),
	}
}

func TestIssuesListForwardsFiltersAndJSON(t *testing.T) {
	handler := &issuesHandler{}
	out, err := executeIssues(t, newIssuesServer(t, handler).URL, "-o", "json", "list", "--since", "2h", "--status", "unresolved", "--query", "timeout", "--limit", "25")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded["issues"].([]any)) != 1 {
		t.Fatalf("output = %s", out)
	}
	handler.mu.Lock()
	req := handler.request
	handler.mu.Unlock()
	if req.GetFrom() == nil || req.GetTo() == nil || req.GetStatusFilter() != issuesv1.IssueStatus_ISSUE_STATUS_UNRESOLVED || req.GetQuery() != "timeout" || req.GetLimit() != 25 {
		t.Fatalf("request = %+v", req)
	}
}

func TestIssuesListEmptyState(t *testing.T) {
	out, err := executeIssues(t, newIssuesServer(t, &issuesHandler{empty: true}).URL, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Widen the time range") {
		t.Fatalf("output = %q", out)
	}
}

func TestIssuesGetShowsErrorCountsAndSpanChain(t *testing.T) {
	server := newIssuesServer(t, &issuesHandler{})
	out, err := executeIssues(t, server.URL, "get", "fingerprint-123456")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"provider timeout", "Occurrences: 7", "Latest error: provider timed out", "Sample span chain", "deadline exceeded"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
	jsonOut, err := executeIssues(t, server.URL, "-o", "json", "get", "fingerprint-123456")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["issue"] == nil || decoded["breadcrumbs"] == nil {
		t.Fatalf("JSON shape = %s", jsonOut)
	}
}

func TestIssuesTimeRangeParsing(t *testing.T) {
	now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	from, until, err := resolveTimeRange(now, timeOptions{from: "2026-11-12T08:00:00Z", until: "1h"})
	if err != nil {
		t.Fatal(err)
	}
	if from.Hour() != 8 || !until.Equal(now.Add(-time.Hour)) {
		t.Fatalf("range = %s to %s", from, until)
	}
}

func newIssuesServer(t *testing.T, handler issuesconnect.IssuesServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := issuesconnect.NewIssuesServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeIssues(t *testing.T, apiURL string, args ...string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_OUTPUT", "")
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key", "issues"}, args...))
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stdout)
	err := root.ExecuteContext(context.Background())
	return stdout.String(), err
}
