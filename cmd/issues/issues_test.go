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
	items   []*issuesv1.Issue
	updates []*issuesv1.UpdateIssueStatusRequest
}

func (h *issuesHandler) UpdateIssueStatus(_ context.Context, req *connect.Request[issuesv1.UpdateIssueStatusRequest]) (*connect.Response[issuesv1.UpdateIssueStatusResponse], error) {
	h.mu.Lock()
	h.updates = append(h.updates, req.Msg)
	h.mu.Unlock()
	issue := testIssue()
	issue.Status = req.Msg.GetStatus()
	return connect.NewResponse(&issuesv1.UpdateIssueStatusResponse{Issue: issue}), nil
}

func (h *issuesHandler) ListIssues(_ context.Context, req *connect.Request[issuesv1.ListIssuesRequest]) (*connect.Response[issuesv1.ListIssuesResponse], error) {
	h.mu.Lock()
	h.request = req.Msg
	h.mu.Unlock()
	if h.empty || req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&issuesv1.ListIssuesResponse{}), nil
	}
	if h.items != nil {
		return connect.NewResponse(&issuesv1.ListIssuesResponse{Issues: h.items, Total: int32(len(h.items))}), nil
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

func TestIssueStatusCommandsSendServerStatusesAndPrintTableAndJSON(t *testing.T) {
	tests := []struct {
		command string
		status  issuesv1.IssueStatus
	}{
		{command: "resolve", status: issuesv1.IssueStatus_ISSUE_STATUS_RESOLVED},
		{command: "ignore", status: issuesv1.IssueStatus_ISSUE_STATUS_IGNORED},
		{command: "reopen", status: issuesv1.IssueStatus_ISSUE_STATUS_UNRESOLVED},
	}
	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			handler := &issuesHandler{}
			server := newIssuesServer(t, handler)
			out, err := executeIssues(t, server.URL, tt.command, "fingerprint-123456")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, "FINGERPRINT") || !strings.Contains(out, enumName(tt.status.String(), "ISSUE_STATUS_")) {
				t.Fatalf("table output = %s", out)
			}
			jsonOut, err := executeIssues(t, server.URL, "-o", "json", tt.command, "fingerprint-123456")
			if err != nil {
				t.Fatal(err)
			}
			var decoded issueView
			if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil || decoded.Status != enumName(tt.status.String(), "ISSUE_STATUS_") {
				t.Fatalf("JSON output = %s, err = %v", jsonOut, err)
			}
			handler.mu.Lock()
			updates := append([]*issuesv1.UpdateIssueStatusRequest(nil), handler.updates...)
			handler.mu.Unlock()
			if len(updates) != 2 || updates[0].GetFingerprint() != "fingerprint-123456" || updates[0].GetStatus() != tt.status {
				t.Fatalf("updates = %+v", updates)
			}
		})
	}
}

func TestIssueStatusResolvesUniqueFingerprintPrefix(t *testing.T) {
	handler := &issuesHandler{items: []*issuesv1.Issue{
		{Fingerprint: "a91f32c4d5e6f789", Title: "first"},
		{Fingerprint: "b82e21d3c4f5a678", Title: "second"},
	}}
	_, err := executeIssues(t, newIssuesServer(t, handler).URL, "resolve", "a91f32c4d5e6")
	if err != nil {
		t.Fatal(err)
	}
	if len(handler.updates) != 1 || handler.updates[0].GetFingerprint() != "a91f32c4d5e6f789" {
		t.Fatalf("updates=%+v", handler.updates)
	}
}

func TestIssueStatusRejectsAmbiguousOrMissingFingerprint(t *testing.T) {
	items := []*issuesv1.Issue{
		{Fingerprint: "a91f32c4d5e6f789", Title: "first"},
		{Fingerprint: "a91f32c4eeee1111", Title: "second"},
	}
	for _, tt := range []struct {
		name string
		ref  string
		want []string
	}{
		{name: "ambiguous", ref: "a91f32c4", want: []string{"ambiguous", "a91f32c4d5e6f789", "a91f32c4eeee1111"}},
		{name: "missing", ref: "deadbeef", want: []string{"not found"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			handler := &issuesHandler{items: items}
			_, err := executeIssues(t, newIssuesServer(t, handler).URL, "ignore", tt.ref)
			if err == nil {
				t.Fatal("expected resolution error")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("err=%v missing %q", err, want)
				}
			}
			if len(handler.updates) != 0 {
				t.Fatalf("unresolved fingerprint was sent: %+v", handler.updates)
			}
		})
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
