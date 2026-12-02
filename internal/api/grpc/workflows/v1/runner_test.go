package v1

import (
	"context"
	"database/sql/driver"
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
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), "tenant-a",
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
		sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), "tenant-a",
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
