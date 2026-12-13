package v1

import (
	"context"
	"crypto/sha256"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	workflowsquery "github.com/everstacklabs/everstack/internal/query/handlers/workflows"
	"github.com/jmoiron/sqlx"
)

type containsSQLArg string

func (want containsSQLArg) Match(value driver.Value) bool {
	got, ok := value.(string)
	return ok && strings.Contains(got, string(want))
}

func newRunnerTestServer(t *testing.T) (*Server, sqlmock.Sqlmock) {
	t.Helper()
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	return &Server{db: sqlx.NewDb(raw, "sqlmock")}, mock
}

func workflowRows(enabled bool) *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"id", "tenant_id", "name", "description", "nodes", "edges", "viewport",
		"enabled", "version", "created_at", "updated_at",
	}).AddRow("workflow-1", "tenant-a", "Monitor", nil, []byte(`[]`), []byte(`[]`), []byte(`{}`), enabled, 1, "2026-12-02", "2026-12-02")
}

func TestLoadWorkflowForStartPublishedRefusalsAreTenantScoped(t *testing.T) {
	t.Run("disabled workflow", func(t *testing.T) {
		s, mock := newRunnerTestServer(t)
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM workflows WHERE id = $1 AND tenant_id = $2`)).
			WithArgs("workflow-1", "tenant-a").WillReturnRows(workflowRows(false))
		_, err := s.loadWorkflowForStart(context.Background(), RunWorkflowParams{
			WorkflowID: "workflow-1", TenantID: "tenant-a", UsePublished: true,
		})
		if err == nil || err.Error() != "workflow is not published or is disabled" {
			t.Fatalf("error = %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("foreign workflow", func(t *testing.T) {
		s, mock := newRunnerTestServer(t)
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM workflows WHERE id = $1 AND tenant_id = $2`)).
			WithArgs("workflow-1", "tenant-b").WillReturnRows(sqlmock.NewRows([]string{"id"}))
		_, err := s.loadWorkflowForStart(context.Background(), RunWorkflowParams{
			WorkflowID: "workflow-1", TenantID: "tenant-b", UsePublished: true,
		})
		if err == nil || err.Error() != "workflow not found" {
			t.Fatalf("error = %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("enabled workflow without version", func(t *testing.T) {
		s, mock := newRunnerTestServer(t)
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM workflows WHERE id = $1 AND tenant_id = $2`)).
			WithArgs("workflow-1", "tenant-a").WillReturnRows(workflowRows(true))
		mock.ExpectQuery(`(?s)SELECT version, name, description, nodes, edges, viewport.*FROM workflow_versions`).
			WithArgs("workflow-1", "tenant-a").WillReturnRows(sqlmock.NewRows([]string{"version"}))
		_, err := s.loadWorkflowForStart(context.Background(), RunWorkflowParams{
			WorkflowID: "workflow-1", TenantID: "tenant-a", UsePublished: true,
		})
		if err == nil || err.Error() != "workflow has no published version" {
			t.Fatalf("error = %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestReadModelToProtoFallsBackToCamelCaseEdgeHandles(t *testing.T) {
	workflow := readModelToProto(&workflowsquery.WorkflowReadModel{
		Edges: []byte(`[{"id":"edge","source":"a","target":"b","sourceHandle":"changed","targetHandle":"in"}]`),
	})
	if len(workflow.Edges) != 1 || workflow.Edges[0].GetSourceHandle() != "changed" || workflow.Edges[0].GetTargetHandle() != "in" {
		t.Fatalf("edges = %+v", workflow.Edges)
	}
}

func TestGetWorkflowRunFiltersByTenant(t *testing.T) {
	s, mock := newRunnerTestServer(t)
	query := `(?s)FROM workflow_executions WHERE id = \$1 AND tenant_id = \$2`
	mock.ExpectQuery(query).WithArgs("run-1", "tenant-b").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	if _, err := s.GetWorkflowRun(context.Background(), "tenant-b", "run-1"); err == nil || err.Error() != "workflow run not found" {
		t.Fatalf("foreign run error = %v", err)
	}

	started := time.Now().UTC()
	mock.ExpectQuery(query).WithArgs("run-1", "tenant-a").WillReturnRows(sqlmock.NewRows([]string{
		"id", "status", "output_content", "error_message", "duration_ms", "started_at", "completed_at", "node_timings", "events",
	}).AddRow("run-1", "completed", "done", nil, 12, started, started.Add(time.Second), []byte(`{"node":12}`), []byte(`[]`)))
	result, err := s.GetWorkflowRun(context.Background(), "tenant-a", "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "done" || result.NodeTimings["node"] != 12 || result.CompletedAt == nil {
		t.Fatalf("result = %+v", result)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestDetachedWorkflowRunDeadlineUsesEarlierCallerDeadline(t *testing.T) {
	callerCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	baseCtx := context.WithoutCancel(callerCtx)
	runCtx, runCancel := detachedWorkflowRunContext(callerCtx, baseCtx)
	defer runCancel()

	deadline, ok := runCtx.Deadline()
	if !ok {
		t.Fatal("detached workflow run has no deadline")
	}
	remaining := time.Until(deadline)
	if remaining <= 0 || remaining > 200*time.Millisecond {
		t.Fatalf("remaining deadline = %v, want caller deadline", remaining)
	}

	<-runCtx.Done()
	if runCtx.Err() != context.DeadlineExceeded {
		t.Fatalf("run context error = %v", runCtx.Err())
	}
}

func TestPendingWorkflowStateDoesNotFlushAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if shouldFlushPendingWorkflowState(ctx, nil) {
		t.Fatal("cancelled run would flush pending workflow state")
	}
	if shouldFlushPendingWorkflowState(context.Background(), context.DeadlineExceeded) {
		t.Fatal("failed run would flush pending workflow state")
	}
	if !shouldFlushPendingWorkflowState(context.Background(), nil) {
		t.Fatal("successful run would not flush pending workflow state")
	}
}

func TestStartWorkflowRunCallerDeadlineCancelsAndRecordsFailureWithoutStateFlush(t *testing.T) {
	restore := httpclient.SetPublicEndpointsForTest(false)
	t.Cleanup(restore)

	requestCancelled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		<-req.Context().Done()
		close(requestCancelled)
	}))
	t.Cleanup(server.Close)

	s, mock := newRunnerTestServer(t)
	nodes := `[
		{"id":"start","type":"start","label":"Start","config":{}},
		{"id":"state","type":"state","label":"Stage","config":{"operation":"set","key":"pending","value":"new"}},
		{"id":"wait","type":"httpRequest","label":"Wait","config":{"url":"` + server.URL + `","method":"GET"}},
		{"id":"response","type":"response","label":"Done","config":{}}
	]`
	edges := `[
		{"id":"e1","source":"start","target":"state","source_handle":"out","target_handle":"in"},
		{"id":"e2","source":"state","target":"wait","source_handle":"out","target_handle":"in"},
		{"id":"e3","source":"wait","target":"response","source_handle":"out","target_handle":"in"}
	]`
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM workflows WHERE id = $1 AND tenant_id = $2`)).
		WithArgs("workflow-1", "tenant-a").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "tenant_id", "name", "description", "nodes", "edges", "viewport",
			"enabled", "version", "created_at", "updated_at",
		}).AddRow("workflow-1", "tenant-a", "Monitor", nil, []byte(nodes), []byte(edges), []byte(`{}`), true, 1, time.Now(), time.Now()))
	mock.ExpectExec(`INSERT INTO workflow_executions`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT value FROM workflow_state`).
		WithArgs("tenant-a", "workflow-1", "pending").
		WillReturnRows(sqlmock.NewRows([]string{"value"}))
	mock.ExpectExec(`UPDATE workflow_executions`).WithArgs(
		"failed", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), containsSQLArg("context deadline exceeded"),
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), "tenant-a", sqlmock.AnyArg(),
	).WillReturnResult(sqlmock.NewResult(0, 1))

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if _, err := s.StartWorkflowRun(ctx, RunWorkflowParams{WorkflowID: "workflow-1", TenantID: "tenant-a"}); err != nil {
		t.Fatal(err)
	}

	select {
	case <-requestCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("workflow HTTP node was not cancelled at the caller deadline")
	}
	deadline := time.After(2 * time.Second)
	for {
		if err := mock.ExpectationsWereMet(); err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("workflow failure was not finalized: %v", mock.ExpectationsWereMet())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// A monitor made only of deterministic steps (no provider or agent node) must
// finish its run and commit its baseline. Before the fix the response node
// failed with "no response generated by workflow", the run was recorded as
// failed, and the staged state write was discarded, so no change was ever
// detected.
func TestStartWorkflowRunWithoutModelStepCompletesAndCommitsState(t *testing.T) {
	s, mock := newRunnerTestServer(t)
	mock.MatchExpectationsInOrder(false)
	nodes := `[
		{"id":"start","type":"start","label":"Start","config":{}},
		{"id":"diff","type":"state","label":"Diff","config":{"operation":"detect_change","key":"baseline","value":"v1"}},
		{"id":"response","type":"response","label":"Done","config":{}}
	]`
	edges := `[
		{"id":"e1","source":"start","target":"diff","source_handle":"out","target_handle":"in"},
		{"id":"e2","source":"diff","target":"response","source_handle":"changed","target_handle":"in"},
		{"id":"e3","source":"diff","target":"response","source_handle":"unchanged","target_handle":"in"}
	]`
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM workflows WHERE id = $1 AND tenant_id = $2`)).
		WithArgs("workflow-1", "tenant-a").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "tenant_id", "name", "description", "nodes", "edges", "viewport",
			"enabled", "version", "created_at", "updated_at",
		}).AddRow("workflow-1", "tenant-a", "Monitor", nil, []byte(nodes), []byte(edges), []byte(`{}`), true, 1, time.Now(), time.Now()))
	mock.ExpectExec(`INSERT INTO workflow_executions`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT value FROM workflow_state`).
		WithArgs("tenant-a", "workflow-1", "baseline").
		WillReturnRows(sqlmock.NewRows([]string{"value"}))
	mock.ExpectExec(`INSERT INTO workflow_state`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE workflow_executions`).WithArgs(
		"completed", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), "tenant-a", sqlmock.AnyArg(),
	).WillReturnResult(sqlmock.NewResult(0, 1))

	if _, err := s.StartWorkflowRun(context.Background(), RunWorkflowParams{WorkflowID: "workflow-1", TenantID: "tenant-a"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	for {
		if err := mock.ExpectationsWereMet(); err == nil {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("run did not complete and commit state: %v", mock.ExpectationsWereMet())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// The website-monitor recipe the agent is taught (internal/agents/skills/
// builtin.go) must resolve {{$node.fetch.body}} into the compared value.
// If the template did not resolve, every run would compare the same literal
// and either always or never alert. A baseline equal to the page must follow
// unchanged; a different baseline must follow changed and deliver the notify.
func TestShippedMonitorRecipeDetectsChangeThroughRunner(t *testing.T) {
	restore := httpclient.SetPublicEndpointsForTest(false)
	t.Cleanup(restore)

	for _, tc := range []struct {
		name         string
		baselineText string
		wantNotify   bool
	}{
		{name: "page matches baseline", baselineText: "alpha", wantNotify: false},
		{name: "page differs from baseline", baselineText: "beta", wantNotify: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notified := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method == http.MethodPost {
					body, _ := io.ReadAll(req.Body)
					notified <- string(body)
					w.WriteHeader(http.StatusOK)
					return
				}
				_, _ = w.Write([]byte("<html><body><p>alpha</p></body></html>"))
			}))
			t.Cleanup(server.Close)

			recipe := `{"nodes":[{"id":"start","type":"start","label":"Start","position":{"x":250,"y":0},"config":{}},{"id":"fetch","type":"httpRequest","label":"Fetch page","position":{"x":250,"y":150},"config":{"method":"GET","url":"https://example.com","responseVariable":"page_response"}},{"id":"detect","type":"state","label":"Detect change","position":{"x":250,"y":300},"config":{"operation":"detect_change","key":"page:https://example.com","value":"{{$node.fetch.body}}","normalize":"text"}},{"id":"notify","type":"notify","label":"Notify","position":{"x":100,"y":450},"config":{"target":"webhook","webhookUrl":"https://hooks.example.com/change","message":"Page changed: https://example.com"}},{"id":"response","type":"response","label":"Done","position":{"x":250,"y":600},"config":{"message":"Monitor run complete"}}],"edges":[{"id":"start-fetch","source":"start","target":"fetch","source_handle":"out","target_handle":"in"},{"id":"fetch-detect","source":"fetch","target":"detect","source_handle":"out","target_handle":"in"},{"id":"detect-notify","source":"detect","target":"notify","source_handle":"changed","target_handle":"in"},{"id":"detect-response","source":"detect","target":"response","source_handle":"unchanged","target_handle":"in"},{"id":"notify-response","source":"notify","target":"response","source_handle":"out","target_handle":"in"}]}`
			recipe = strings.ReplaceAll(recipe, `"url":"https://example.com"`, `"url":"`+server.URL+`/page"`)
			recipe = strings.ReplaceAll(recipe, "https://hooks.example.com/change", server.URL+"/hook")
			var parsed struct {
				Nodes json.RawMessage `json:"nodes"`
				Edges json.RawMessage `json:"edges"`
			}
			if err := json.Unmarshal([]byte(recipe), &parsed); err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256([]byte(tc.baselineText))
			stored, _ := json.Marshal(map[string]string{"value": tc.baselineText, "hash": hex.EncodeToString(digest[:])})

			s, mock := newRunnerTestServer(t)
			mock.MatchExpectationsInOrder(false)
			mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM workflows WHERE id = $1 AND tenant_id = $2`)).
				WithArgs("workflow-1", "tenant-a").
				WillReturnRows(sqlmock.NewRows([]string{
					"id", "tenant_id", "name", "description", "nodes", "edges", "viewport",
					"enabled", "version", "created_at", "updated_at",
				}).AddRow("workflow-1", "tenant-a", "Website change monitor", nil, []byte(parsed.Nodes), []byte(parsed.Edges), []byte(`{}`), true, 1, time.Now(), time.Now()))
			mock.ExpectExec(`INSERT INTO workflow_executions`).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery(`SELECT value FROM workflow_state`).
				WithArgs("tenant-a", "workflow-1", "page:https://example.com").
				WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(stored))
			mock.ExpectExec(`INSERT INTO workflow_state`).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec(`UPDATE workflow_executions`).WithArgs(
				"completed", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
				sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
				sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), "tenant-a", sqlmock.AnyArg(),
			).WillReturnResult(sqlmock.NewResult(0, 1))

			if _, err := s.StartWorkflowRun(context.Background(), RunWorkflowParams{WorkflowID: "workflow-1", TenantID: "tenant-a"}); err != nil {
				t.Fatal(err)
			}
			deadline := time.After(3 * time.Second)
			for mock.ExpectationsWereMet() != nil {
				select {
				case <-deadline:
					t.Fatalf("run did not complete: %v", mock.ExpectationsWereMet())
				case <-time.After(10 * time.Millisecond):
				}
			}
			select {
			case body := <-notified:
				if !tc.wantNotify {
					t.Fatalf("notify fired for an unchanged page: %s", body)
				}
				if !strings.Contains(body, "Page changed") {
					t.Fatalf("notify body = %s", body)
				}
			default:
				if tc.wantNotify {
					t.Fatal("changed page did not deliver the notify")
				}
			}
		})
	}
}
