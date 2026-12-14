package traces

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	tracesv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1/tracesconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
	"gopkg.in/yaml.v3"
)

type tracesHandler struct {
	tracesconnect.UnimplementedTracesServiceHandler
	mu         sync.Mutex
	request    *tracesv1.ListTracesRequest
	empty      bool
	listTraces []*tracesv1.Trace
	tailTraces []*tracesv1.Trace
}

func (h *tracesHandler) ListTraces(ctx context.Context, req *connect.Request[tracesv1.ListTracesRequest], stream *connect.ServerStream[tracesv1.Trace]) error {
	h.mu.Lock()
	h.request = req.Msg
	h.mu.Unlock()
	if h.empty {
		return nil
	}
	if h.listTraces != nil && req.Msg.GetTo() != nil {
		for _, trace := range h.listTraces {
			if err := stream.Send(trace); err != nil {
				return err
			}
		}
		return nil
	}
	if h.tailTraces != nil && req.Msg.GetTo() == nil {
		for _, trace := range h.tailTraces {
			if err := stream.Send(trace); err != nil {
				return err
			}
		}
		<-ctx.Done()
		return nil
	}
	first := testTrace("trace-111111111111", "success")
	if req.Msg.GetTo() != nil {
		return stream.Send(first)
	}
	if err := stream.Send(first); err != nil {
		return err
	}
	if err := stream.Send(first); err != nil {
		return err
	}
	if err := stream.Send(testTrace("trace-222222222222", "error")); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (h *tracesHandler) GetTrace(context.Context, *connect.Request[tracesv1.GetTraceRequest]) (*connect.Response[tracesv1.GetTraceResponse], error) {
	return connect.NewResponse(&tracesv1.GetTraceResponse{Trace: testTrace("trace-111111111111", "error")}), nil
}

func (h *tracesHandler) GetTraceTree(context.Context, *connect.Request[tracesv1.GetTraceTreeRequest]) (*connect.Response[tracesv1.GetTraceTreeResponse], error) {
	return connect.NewResponse(&tracesv1.GetTraceTreeResponse{Root: &tracesv1.SpanTreeNode{
		Span:     &tracesv1.Span{TraceId: "trace-111111111111", SpanId: "root", SpanName: "agent.run", StatusCode: "ERROR", StatusMessage: "model failed", Duration: int64(2 * time.Second), Timestamp: timestamppb.Now()},
		Children: []*tracesv1.SpanTreeNode{{Span: &tracesv1.Span{SpanId: "child", ParentSpanId: "root", SpanName: "llm.call", StatusCode: "OK", Duration: int64(time.Second), Timestamp: timestamppb.Now()}}},
	}}), nil
}

func testTrace(id, status string) *tracesv1.Trace {
	return &tracesv1.Trace{
		TraceId: id, StartTime: timestamppb.Now(),
		TotalDuration: int64(1500 * time.Millisecond), RequestedModel: "gpt-5", Status: status,
		TotalCost: 0.0123, TokenBreakdown: &tracesv1.TokenBreakdown{TotalTokens: 42},
	}
}

func TestListForwardsFiltersAndPrintsJSON(t *testing.T) {
	handler := &tracesHandler{}
	server := newTracesServer(t, handler)
	out, _, err := executeTraces(t, server.URL, context.Background(), "-o", "json", "list", "--since", "2h", "--status", "error", "--model", "gpt-5", "--agent", "researcher", "--session", "session-1", "--min-duration", "2s", "--query", "failed", "--limit", "5")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatalf("decode output: %v\n%s", err, out)
	}
	if len(decoded["traces"].([]any)) != 1 {
		t.Fatalf("output = %s", out)
	}
	handler.mu.Lock()
	req := handler.request
	handler.mu.Unlock()
	if req.GetStatusCode() != "ERROR" || req.GetModel() != "gpt-5" || req.GetSessionId() != "session-1" || req.GetMinDurationNs() != int64(2*time.Second) || req.GetQuery() != "failed" {
		t.Fatalf("request filters = %+v", req)
	}
	if len(req.GetFilters()) != 1 || req.GetFilters()[0].GetField() != "agent" || req.GetFilters()[0].GetValue() != "researcher" {
		t.Fatalf("agent filters = %+v", req.GetFilters())
	}
}

func TestListCostCoverage(t *testing.T) {
	server := newTracesServer(t, &tracesHandler{listTraces: []*tracesv1.Trace{
		{TraceId: "unknown", UnpricedSpanCount: 1},
		{TraceId: "measured-zero", PricedSpanCount: 1},
		{TraceId: "mixed", TotalCost: 0.00000025, PricedSpanCount: 2, UnpricedSpanCount: 1},
		{TraceId: "legacy", TotalCost: 0.0123},
		{TraceId: "no-evidence"},
	}})
	table, _, err := executeTraces(t, server.URL, t.Context(), "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Unpriced", "$0.00000025 (partial)", "$0.012300", "Unavailable"} {
		if !strings.Contains(table, want) {
			t.Errorf("missing %q in table\n%s", want, table)
		}
	}
	if strings.Count(table, "$0.000000\n") != 1 {
		t.Errorf("only a measured zero can display as zero\n%s", table)
	}
	out, _, err := executeTraces(t, server.URL, t.Context(), "list", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct{ Traces []map[string]any }
	if err := json.Unmarshal([]byte(out), &decoded); err != nil || len(decoded.Traces) != 5 {
		t.Fatalf("decode output: %v\n%s", err, out)
	}
	rows := decoded.Traces
	if rows[0]["cost"] != nil || rows[0]["cost_status"] != "unpriced" ||
		rows[1]["cost"] != 0.0 || rows[1]["cost_status"] != "priced" ||
		rows[2]["cost"] != 0.00000025 || rows[2]["cost_status"] != "partial" ||
		rows[2]["priced_span_count"] != 2.0 || rows[2]["unpriced_span_count"] != 1.0 ||
		rows[3]["cost"] != 0.0123 || rows[4]["cost"] != nil || rows[4]["cost_status"] != "unavailable" {
		t.Fatalf("cost coverage lost: %s", out)
	}
	output, _, err := executeTraces(t, server.URL, t.Context(), "list", "-o", "yaml")
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Traces []traceView
	}
	if err := yaml.Unmarshal([]byte(output), &listed); err != nil || len(listed.Traces) != 5 {
		t.Fatalf("decode YAML output: %v\n%s", err, output)
	}
	if listed.Traces[0].Cost != nil || listed.Traces[1].Cost == nil || *listed.Traces[1].Cost != 0 ||
		listed.Traces[2].CostStatus != "partial" || listed.Traces[2].UnpricedSpanCount != 1 {
		t.Fatalf("YAML lost price coverage: %s", output)
	}
}

func TestTraceCostDisplayLimits(t *testing.T) {
	for _, amount := range []float64{math.NaN(), math.Inf(1), -0.01} {
		item := makeTraceView(&tracesv1.Trace{TotalCost: amount, PricedSpanCount: 1})
		if item.Cost != nil || item.costLabel() != "Unavailable" {
			t.Fatalf("invalid price %v displayed as %q", amount, item.costLabel())
		}
	}
	item := makeTraceView(&tracesv1.Trace{TotalCost: 1e-12, PricedSpanCount: 1})
	if item.costLabel() != "<$0.0000000001" || item.Cost == nil || *item.Cost != 1e-12 {
		t.Fatalf("lost fractional cost %+v", item)
	}
}

func TestListEmptyState(t *testing.T) {
	out, _, err := executeTraces(t, newTracesServer(t, &tracesHandler{empty: true}).URL, context.Background(), "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Run an agent") {
		t.Fatalf("empty output = %q", out)
	}
}

func TestGetPrintsTreeAndStructuredShape(t *testing.T) {
	server := newTracesServer(t, &tracesHandler{})
	table, _, err := executeTraces(t, server.URL, context.Background(), "get", "trace-111111111111")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(table, "agent.run") || !strings.Contains(table, "  llm.call") || !strings.Contains(table, "model failed") || !strings.Contains(table, "Est. cost $0.012300") {
		t.Fatalf("tree output = %s", table)
	}
	structured, _, err := executeTraces(t, server.URL, context.Background(), "-o", "json", "get", "trace-111111111111")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(structured), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["trace"] == nil || decoded["span_tree"] == nil {
		t.Fatalf("JSON shape = %s", structured)
	}
}

func TestTimeRangeParsesDurationAndRFC3339(t *testing.T) {
	now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	from, until, err := resolveTimeRange(now, "1h", "", "2026-11-12T11:30:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if !from.Equal(now.Add(-time.Hour)) || !until.Equal(time.Date(2026, 11, 12, 11, 30, 0, 0, time.UTC)) {
		t.Fatalf("range = %s to %s", from, until)
	}
}

func TestTailDeduplicatesAndStopsOnCancel(t *testing.T) {
	server := newTracesServer(t, &tracesHandler{})
	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		out string
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, _, err := executeTraces(t, server.URL, ctx, "tail")
		done <- result{out: out, err: err}
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatal(got.err)
		}
		if strings.Count(got.out, "trace-111111") != 1 || strings.Count(got.out, "trace-222222") != 1 || strings.Count(got.out, "Est. cost $0.012300") != 2 {
			t.Fatalf("tail output = %s", got.out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("tail did not stop after cancellation")
	}
}

func TestTailAppliesEveryClientFilterToStreamedTraces(t *testing.T) {
	matching := testTrace("trace-matching", "error")
	matching.SessionId = "session-1"
	matching.TraceInput = "contains needle"
	matching.Metadata = map[string]string{"agent.name": "researcher"}
	nonMatching := testTrace("trace-other-session", "error")
	nonMatching.SessionId = "session-2"
	nonMatching.TraceInput = "contains needle"
	nonMatching.Metadata = map[string]string{"agent.name": "researcher"}
	handler := &tracesHandler{tailTraces: []*tracesv1.Trace{matching, nonMatching}}
	server := newTracesServer(t, handler)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan string, 1)
	go func() {
		out, _, _ := executeTraces(t, server.URL, ctx, "tail", "--session", "session-1", "--query", "needle", "--min-duration", "1s", "--status", "error", "--model", "gpt-5", "--agent", "researcher")
		done <- out
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case out := <-done:
		if !strings.Contains(out, "trace-matchi") || strings.Contains(out, "trace-other-") {
			t.Fatalf("tail output=%q", out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("tail did not stop")
	}
}

func newTracesServer(t *testing.T, handler tracesconnect.TracesServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := tracesconnect.NewTracesServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeTraces(t *testing.T, apiURL string, ctx context.Context, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_OUTPUT", "")
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key", "traces"}, args...))
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.ExecuteContext(ctx)
	return stdout.String(), stderr.String(), err
}

func TestPrintSpanTreeSkipsSyntheticNodesWithoutIndentingChildren(t *testing.T) {
	for _, syntheticSpan := range []*tracesv1.Span{nil, {TraceId: "trace", StatusCode: "UNSET"}} {
		var out bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetOut(&out)
		root := &tracesv1.SpanTreeNode{Span: syntheticSpan, Children: []*tracesv1.SpanTreeNode{
			{Span: &tracesv1.Span{SpanId: "late", SpanName: "second", StatusCode: "OK", Duration: int64(time.Second), Timestamp: timestamppb.New(time.Unix(2, 0))}},
			{Span: &tracesv1.Span{SpanId: "early", SpanName: "first", StatusCode: "OK", Duration: int64(time.Second), Timestamp: timestamppb.New(time.Unix(1, 0))}, Children: []*tracesv1.SpanTreeNode{
				{Span: &tracesv1.Span{}, Children: []*tracesv1.SpanTreeNode{
					{Span: &tracesv1.Span{SpanId: "child", SpanName: "nested", StatusCode: "OK", Duration: int64(time.Second)}},
				}},
			}},
		}}
		printSpanTree(cmd, root, "", false)
		if want := "first  1s  OK\n  nested  1s  OK\nsecond  1s  OK\n"; out.String() != want {
			t.Fatalf("tree output = %q, want %q", out.String(), want)
		}
	}
}
