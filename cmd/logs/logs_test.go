package logs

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
	logsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/logs/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/logs/v1/logsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type logsHandler struct {
	logsconnect.UnimplementedLogsServiceHandler
	mu      sync.Mutex
	request *logsv1.ListLogsRequest
	empty   bool
}

func (h *logsHandler) ListLogs(ctx context.Context, req *connect.Request[logsv1.ListLogsRequest], stream *connect.ServerStream[logsv1.ListLogsResponse]) error {
	h.mu.Lock()
	h.request = req.Msg
	h.mu.Unlock()
	if h.empty {
		return nil
	}
	first := testLog("request-1", "success")
	if err := stream.Send(&logsv1.ListLogsResponse{Logs: []*logsv1.RequestLog{first}}); err != nil {
		return err
	}
	if req.Msg.GetTo() != "" {
		return nil
	}
	if err := stream.Send(&logsv1.ListLogsResponse{Logs: []*logsv1.RequestLog{first, testLog("request-2", "error")}}); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func testLog(id, status string) *logsv1.RequestLog {
	return &logsv1.RequestLog{CorrelationId: id, Timestamp: timestamppb.New(time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)), Severity: "info", CommandType: "chat.completions", LogEvent: "request " + status, Status: status}
}

func TestLogsHistoricalForwardsTimeAndLimit(t *testing.T) {
	handler := &logsHandler{}
	out, err := executeLogs(t, newLogsServer(t, handler).URL, context.Background(), "-o", "json", "logs", "--since", "2h", "--limit", "25")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded["logs"].([]any)) != 1 {
		t.Fatalf("output = %s", out)
	}
	handler.mu.Lock()
	req := handler.request
	handler.mu.Unlock()
	if req.GetFrom() == "" || req.GetTo() == "" || req.GetPageSize() != 25 {
		t.Fatalf("request = %+v", req)
	}
}

func TestLogsEmptyState(t *testing.T) {
	out, err := executeLogs(t, newLogsServer(t, &logsHandler{empty: true}).URL, context.Background(), "logs")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Send a gateway request") {
		t.Fatalf("output = %q", out)
	}
}

func TestLogsTimeParsing(t *testing.T) {
	now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	got, err := parseTimeValue(now, "90m")
	if err != nil || !got.Equal(now.Add(-90*time.Minute)) {
		t.Fatalf("duration = %s, %v", got, err)
	}
	got, err = parseTimeValue(now, "2026-11-12T09:00:00Z")
	if err != nil || got.Hour() != 9 {
		t.Fatalf("RFC3339 = %s, %v", got, err)
	}
}

func TestLogsFollowDeduplicatesAndCancels(t *testing.T) {
	server := newLogsServer(t, &logsHandler{})
	ctx, cancel := context.WithCancel(context.Background())
	root, stdout := configuredLogsRoot(t, server.URL, ctx, "logs", "--follow")
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(ctx) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(stdout.String(), "request success") != 1 || strings.Count(stdout.String(), "request error") != 1 {
			t.Fatalf("follow output = %s", stdout.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("follow did not stop after cancellation")
	}
}

func newLogsServer(t *testing.T, handler logsconnect.LogsServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := logsconnect.NewLogsServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func configuredLogsRoot(t *testing.T, apiURL string, ctx context.Context, args ...string) (*cobra.Command, *bytes.Buffer) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_OUTPUT", "")
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key"}, args...))
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stdout)
	root.SetContext(ctx)
	return root, &stdout
}

func executeLogs(t *testing.T, apiURL string, ctx context.Context, args ...string) (string, error) {
	root, stdout := configuredLogsRoot(t, apiURL, ctx, args...)
	err := root.ExecuteContext(ctx)
	return stdout.String(), err
}
