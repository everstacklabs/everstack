package v1

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	workflowsquery "github.com/everstacklabs/everstack/internal/query/handlers/workflows"
	"github.com/jmoiron/sqlx"
)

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
